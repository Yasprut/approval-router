// router-load is an opt-in harness for a disposable Compose network, never a
// production client. It does not retry or use the application's consumer queue.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"sync/atomic"
	"time"
	_ "time/tzdata"

	routev1 "approvalrouter/api/route/v1"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/impact"
	"approvalrouter/internal/publication"
	"approvalrouter/internal/review"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"
)

type options struct {
	impactExplain                                                   bool
	mode, admin, addr, catalog, suite, version, output, proxyTarget string
	impactRuns                                                      int
	rate, cap, people, cancelEvery                                  int
	duration, timeout                                               time.Duration
	dependencyDelay                                                 time.Duration
	dense, changes, labelChange                                     bool
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	var o options
	flag.StringVar(&o.mode, "mode", "run", "seed, prepare, impact, run, or proxy")
	flag.StringVar(&o.admin, "admin", "http://router:8081", "isolated administrative origin")
	flag.StringVar(&o.addr, "addr", "router:50051", "isolated gRPC address")
	flag.StringVar(&o.catalog, "catalog", "examples/enterprise/catalog.json", "catalog for seed")
	flag.StringVar(&o.suite, "suite", "examples/enterprise/checks.json", "mandatory request scenarios")
	flag.StringVar(&o.version, "version", "load-enterprise", "version ID for seed or next publication")
	flag.StringVar(&o.output, "output", "/out/result.json", "JSON report path")
	flag.StringVar(&o.proxyTarget, "proxy-target", "http://openfga:8080", "isolated dependency proxy")
	flag.IntVar(&o.impactRuns, "impact-runs", 1, "bounded sequential research runs (1..32)")
	flag.IntVar(&o.rate, "rate", 10, "scheduled calls per second")
	flag.IntVar(&o.cap, "inflight", 32, "generator concurrent-call cap")
	flag.IntVar(&o.people, "people", 0, "synthetic total people in seed")
	flag.IntVar(&o.cancelEvery, "cancel-every", 0, "cancel each Nth call after 2ms")
	flag.DurationVar(&o.duration, "duration", 30*time.Second, "bounded open-loop duration")
	flag.DurationVar(&o.timeout, "timeout", 10*time.Second, "per-call client deadline")
	flag.DurationVar(&o.dependencyDelay, "dependency-delay", 0, "delay every dependency call in middle third of run (max 20s)")
	flag.BoolVar(&o.dense, "dense", false, "assign extra people to an unrequested root role")
	flag.BoolVar(&o.changes, "changes", false, "probe absence variants; confirm, cancel, preview and publish during run")
	flag.BoolVar(&o.labelChange, "publication-label-change", false, "publish changed policy titles with -changes to detect mixed versions")
	flag.BoolVar(&o.impactExplain, "impact-explain", false, "explain one selected scenario after every research run")
	flag.Parse()
	if o.labelChange && (o.mode != "run" || !o.changes) {
		return fmt.Errorf("publication-label-change requires run -changes")
	}
	if os.Getenv("SMOKE_ISOLATED") != "1" {
		return fmt.Errorf("SMOKE_ISOLATED=1 required: use a fresh isolated Compose project")
	}
	switch o.mode {
	case "prepare":
		metadata, err := prepare(o)
		if err != nil {
			return err
		}
		return save(o.output, metadata)
	case "impact":
		return runImpact(o)
	case "seed":
		return seed(o)
	case "run":
		return load(o)
	case "proxy":
		return proxy(o)
	default:
		return fmt.Errorf("unknown mode %q", o.mode)
	}
}
func post(admin, path string, input, output any) error {
	b, err := json.Marshal(input)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "POST", admin+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, (9<<20)+1))
	if err != nil {
		return err
	}
	if response.StatusCode/100 != 2 {
		return fmt.Errorf("%s: HTTP %d: %s", path, response.StatusCode, data)
	}
	if output != nil {
		return json.Unmarshal(data, output)
	}
	return nil
}
func prepare(o options) (map[string]any, error) {
	b, err := os.ReadFile(o.catalog)
	if err != nil {
		return nil, err
	}
	var g catalog.Graph
	if err = json.Unmarshal(b, &g); err != nil {
		return nil, err
	}
	if o.labelChange {
		for i := range g.Policies {
			g.Policies[i].Name = publicationLabelPrefix + g.Policies[i].Name
		}
	}
	original := len(g.People)
	if o.dense && o.people > original {
		g.Groups = append(g.Groups, catalog.Named{ID: "load-root-team", Name: "Synthetic root team"})
		g.Assignments = append(g.Assignments, catalog.Assignment{ID: "load-root-assignment", ResourceID: g.Resources[0].ID, RoleID: g.Roles[0].ID, SubjectKind: "group", SubjectID: "load-root-team"})
	}
	for i := original; i < o.people; i++ {
		id := fmt.Sprintf("load-person-%d", i)
		g.People = append(g.People, catalog.Named{ID: id, Name: id})
		if o.dense {
			g.Memberships = append(g.Memberships, catalog.Membership{ID: "member-" + id, GroupID: "load-root-team", PersonID: id})
		}
	}
	b, err = json.Marshal(g)
	if err != nil {
		return nil, err
	}
	p, err := publication.GraphProjector(b)
	if err != nil {
		return nil, err
	}
	if err = post(o.admin, "/admin/drafts", map[string]any{"id": o.version + "-draft", "graph": json.RawMessage(b)}, nil); err != nil {
		return nil, err
	}
	start := time.Now()
	if err = post(o.admin, "/admin/prepare", map[string]any{"version_id": o.version, "draft_id": o.version + "-draft", "expected_revision": 1}, nil); err != nil {
		return nil, err
	}
	return map[string]any{"version": o.version, "people": len(g.People), "resources": len(g.Resources), "policies": len(g.Policies), "tuples": len(p.Tuples), "tuple_pages": (len(p.Tuples) + 99) / 100, "snapshot_bytes": len(b), "prepare_seconds": time.Since(start).Seconds()}, nil
}
func publish(o options) (review.Preview, error) {
	var p review.Preview
	if err := post(o.admin, "/admin/previews", map[string]string{"candidate_version_id": o.version}, &p); err != nil {
		return p, err
	}
	if !p.Passed {
		return p, fmt.Errorf("mandatory checks failed")
	}
	return p, post(o.admin, "/admin/publish", map[string]string{"review_id": p.ID, "approved_result_sha256": p.ResultSHA256}, nil)
}
func seed(o options) error {
	metadata, err := prepare(o)
	if err != nil {
		return err
	}
	start := time.Now()
	p, err := publish(o)
	if err != nil {
		return err
	}
	metadata["preview_publish_seconds"] = time.Since(start).Seconds()
	metadata["checks"] = len(p.Cases)
	return save(o.output, metadata)
}
func save(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0644)
}
func connection(o options) (*grpc.ClientConn, error) {
	return grpc.NewClient(o.addr, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDisableRetry())
}
func request(c review.Check) *routev1.AccessRequest {
	r := c.Request
	out := &routev1.AccessRequest{RequesterId: r.RequesterID, ResourceId: r.ResourceID, AccessTypeId: r.AccessTypeID}
	if r.DurationDays != nil || r.Purpose != "" {
		out.Details = &routev1.RequestDetails{DurationDays: r.DurationDays}
		if r.Purpose != "" {
			out.Details.Purpose = proto.String(r.Purpose)
		}
	}
	return out
}
func bodyHash(r *routev1.RouteCalculation) string {
	clone := proto.Clone(r).(*routev1.RouteCalculation)
	clone.Context = nil
	b, _ := proto.MarshalOptions{Deterministic: true}.Marshal(clone)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

const publicationLabelPrefix = "[load publication] "

type reference struct{ hash, renamedHash string }

func renamedHash(r *routev1.RouteCalculation) string {
	clone := proto.Clone(r).(*routev1.RouteCalculation)
	if ready := clone.GetReady(); ready != nil {
		for _, stage := range ready.Stages {
			for _, task := range stage.Tasks {
				task.Name = publicationLabelPrefix + task.Name
			}
		}
	}
	return bodyHash(clone)
}
func baseline(o options, client routev1.RouteServiceClient, suite review.Suite) ([]reference, string, string, error) {
	hashes := make([]reference, len(suite.Checks))
	version, revision := "", ""
	for i, c := range suite.Checks {
		ctx, cancel := context.WithTimeout(context.Background(), o.timeout)
		r, err := client.CalculateRoute(ctx, request(c))
		cancel()
		if err != nil {
			return nil, "", "", fmt.Errorf("baseline %s: %w", c.ID, err)
		}
		if err = routev1.ValidateRouteCalculation(r); err != nil {
			return nil, "", "", err
		}
		if (r.GetReady() != nil) != (c.Expect == "ready") {
			return nil, "", "", fmt.Errorf("baseline %s: unexpected outcome", c.ID)
		}
		if c.Expect == "unresolved" {
			found := false
			for _, reason := range r.GetUnresolved().Reasons {
				if reason.Code == c.ReasonCode {
					found = true
				}
			}
			if !found {
				return nil, "", "", fmt.Errorf("baseline %s: expected reason missing", c.ID)
			}
		}
		hashes[i] = reference{hash: bodyHash(r), renamedHash: renamedHash(r)}
		version = r.Context.ConfigurationVersionId
		revision = r.Context.AvailabilityVersionId
	}
	return hashes, version, revision, nil
}
func absence(o options, id, date string) (string, error) {
	var result struct {
		Revision uint64 `json:"availability_revision"`
	}
	err := post(o.admin, "/admin/absences/confirm", map[string]string{"id": id, "person_id": "anna", "starts_on": date, "ends_on": date}, &result)
	return strconv.FormatUint(result.Revision, 10), err
}
func cancelAbsence(o options, id, date string) (string, error) {
	var result struct {
		Revision uint64 `json:"availability_revision"`
	}
	err := post(o.admin, "/admin/absences/"+id+"/cancel", map[string]string{"returned_on": date}, &result)
	return strconv.FormatUint(result.Revision, 10), err
}

// A controllable dependency exists only in the isolated test network. Delay is
// cancellable; no delayed request goroutine survives its caller indefinitely.
func proxy(o options) error {
	target, err := url.Parse(o.proxyTarget)
	if err != nil {
		return err
	}
	p := httputil.NewSingleHostReverseProxy(target)
	var delay atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/control", func(w http.ResponseWriter, r *http.Request) {
		ms, err := strconv.Atoi(r.URL.Query().Get("delay_ms"))
		if err != nil || ms < 0 || ms > 20000 {
			http.Error(w, "invalid delay", 400)
			return
		}
		delay.Store(int64(ms))
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		timer := time.NewTimer(time.Duration(delay.Load()) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
			return
		case <-timer.C:
		}
		p.ServeHTTP(w, r)
	})
	return (&http.Server{Addr: ":8090", Handler: mux, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}).ListenAndServe()
}

func runImpact(o options) error {
	if o.impactRuns < 1 || o.impactRuns > 32 {
		return fmt.Errorf("impact-runs must be 1..32")
	}
	var summaries []map[string]any
	for i := 0; i < o.impactRuns; i++ {
		started := time.Now()
		beforeMetrics := fetchMetrics(o, 0)
		var report impact.Report
		if err := post(o.admin, "/admin/impacts", impact.Input{CandidateVersionID: o.version, RequesterID: "requester"}, &report); err != nil {
			return err
		}
		explainSeconds := float64(0)
		if o.impactExplain && len(report.Rows) > 0 {
			selected := report.Rows[0]
			for _, row := range report.Rows {
				if row.Request.ResourceID == "pg-orders-prod" && row.Request.DurationDays == nil && row.Request.Purpose == "" {
					selected = row
					break
				}
			}
			explainStart := time.Now()
			var explained impact.Explanation
			if err := post(o.admin, "/admin/impacts/"+report.ID+"/cases/"+selected.ID+"/explain", struct{}{}, &explained); err != nil {
				return err
			}
			explainSeconds = time.Since(explainStart).Seconds()
		}
		afterMetrics := fetchMetrics(o, time.Since(started).Seconds())
		encoded, _ := json.Marshal(report)
		summaries = append(summaries, map[string]any{"seconds": time.Since(started).Seconds(), "explain_seconds": explainSeconds, "metrics_before": beforeMetrics, "metrics_after": afterMetrics, "id": report.ID, "complete": report.Complete, "completed": report.Completed, "failed": report.Failed, "skipped": report.Skipped, "pairs": len(report.Plan.Pairs), "total_scenarios": report.Plan.TotalScenarios, "bytes": len(encoded), "incomplete_reason": report.IncompleteReason})
		if i == 0 {
			if err := save(o.output+".report.json", report); err != nil {
				return err
			}
		}
	}
	return save(o.output, summaries)
}
