package impact

import (
	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/publication"
	"approvalrouter/internal/rebac/openfga"
	"approvalrouter/internal/review"
	"approvalrouter/internal/route"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"testing"
	"time"
)

type failedRelations struct{ openfga.Relations }

func (f failedRelations) Candidates(context.Context, *openfga.PinnedGraph, string, string) ([]string, error) {
	return nil, errors.New("dependency unavailable")
}

type slowRelations struct{ openfga.Relations }

func (f slowRelations) Candidates(ctx context.Context, _ *openfga.PinnedGraph, _, _ string) ([]string, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(time.Second):
		return nil, errors.New("unexpected timeout")
	}
}
func TestPinnedResearchWithRealPostgresAndOpenFGA(t *testing.T) {
	dsn, url := os.Getenv("CATALOG_TEST_DSN"), os.Getenv("OPENFGA_TEST_URL")
	if dsn == "" || url == "" {
		t.Skip("set CATALOG_TEST_DSN and OPENFGA_TEST_URL")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	schema := "impact_test_" + hex.EncodeToString(b)
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := catalogpg.New(pool)
	if err = store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	absences := availability.NewPGStore(pool)
	if err = absences.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../examples/demo/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	checks, _ := os.ReadFile("../../examples/demo/checks.json")
	suite, err := review.ParseSuite(checks)
	if err != nil {
		t.Fatal(err)
	}
	fga := openfga.Client{BaseURL: url}
	prep := publication.Service{Catalog: store, OpenFGA: fga, Projector: publication.GraphProjector}
	if _, err = store.CreateDraft(ctx, "base", data); err != nil {
		t.Fatal(err)
	}
	if _, err = prep.PrepareDraft(ctx, "base", "base", 1); err != nil {
		t.Fatal(err)
	}
	evaluator, err := pbac.NewEvaluator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	reviews := review.Service{Catalog: store, Availability: absences, OpenFGA: fga, Calculator: route.Calculator{PBAC: evaluator, Relations: openfga.NewVersionedRelations(fga), Graphs: openfga.NewGraphCache()}, Suite: suite, BusinessZone: time.UTC, Now: func() time.Time { return now }}
	preview, err := reviews.Preview(ctx, "base")
	if err != nil {
		t.Fatal(err)
	}
	if err = reviews.Publish(ctx, preview.ID, preview.ResultSHA256); err != nil {
		t.Fatal(err)
	}
	var graph catalog.Graph
	_ = json.Unmarshal(data, &graph)
	graph.Policies[0].Tasks[0].Mode = "all"
	graph.People = append(graph.People, catalog.Named{ID: "y", Name: "Second substitute"})
	graph.Replacements = append(graph.Replacements, catalog.Replacement{ID: "r2", PersonID: "anna", ReplacementPersonID: "y", Kind: "delegate"})
	graph.Categories = append(graph.Categories, catalog.Category{ID: "new", Name: "New", AccessTypes: []catalog.Named{{ID: "read", Name: "Read"}}, Attributes: []catalog.AttributeDefinition{{ID: "criticality", Name: "Criticality", Kind: "boolean"}}})
	graph.Resources = append(graph.Resources, catalog.Resource{ID: "new-r", Name: "New", CategoryID: "new", Requestable: true})
	graph.Resources[0].Name = "Changed label"
	candidateData, _ := json.Marshal(graph)
	if _, err = store.CreateDraft(ctx, "candidate", candidateData); err != nil {
		t.Fatal(err)
	}
	if _, err = prep.PrepareDraft(ctx, "candidate", "candidate", 1); err != nil {
		t.Fatal(err)
	}
	research := Service{Review: reviews}
	report, err := research.Analyze(ctx, Input{CandidateVersionID: "candidate", RequesterID: "requester", VirtualAbsentUserIDs: []string{"anna"}})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Complete || report.Failed != 0 || report.Skipped != 0 || len(report.Plan.Pairs) != 4 || report.AvailabilityRevision != 0 {
		t.Fatal(report)
	}
	allFound, addedFound := false, false
	for _, row := range report.Rows {
		if row.Request.ResourceID == "new-r" {
			addedFound = true
			if row.Before.Status != "resource_removed" || !row.Difference.Structural {
				t.Fatal(row)
			}
		}
		if row.Virtual && row.Request.ResourceID == "pg143" {
			allFound = true
			before, after := row.Before.Result, row.After.Result
			if before.Context != after.Context { // only configuration version differs
				if before.Context.EvaluatedAt != after.Context.EvaluatedAt || before.Context.AvailabilityVersionID != after.Context.AvailabilityVersionID {
					t.Fatal("mixed pin", row)
				}
			}
			if len(before.Ready[0].Tasks) != 1 || len(after.Ready[0].Tasks) != 2 {
				t.Fatal(row)
			}
			tasks := after.Ready[0].Tasks
			if tasks[0].Mode != "all" || len(tasks[0].CandidateUserIDs) != 1 || tasks[0].CandidateUserIDs[0] != "boris" || tasks[1].Mode != "any_one" || tasks[1].ReplacementFor != "anna" || len(tasks[1].CandidateUserIDs) != 2 {
				t.Fatal(tasks)
			}
		}
	}
	if !allFound || !addedFound {
		t.Fatal("scenarios missing")
	}
	current, _ := absences.Pin(ctx)
	isAbsent, _ := current.IsAbsent("anna", availability.Date("2026-10-06"))
	if current.Revision() != 0 || isAbsent {
		t.Fatal("virtual state leaked")
	}
	read, err := research.Read(ctx, report.ID)
	if err != nil || len(read.StaleReasons) != 0 || read.ResultSHA256 != report.ResultSHA256 {
		t.Fatal(read, err)
	}
	var explainedID string
	for _, row := range report.Rows {
		if row.Virtual && row.Request.ResourceID == "pg143" {
			explainedID = row.ID
			break
		}
	}
	explanation, err := research.Explain(ctx, report.ID, explainedID)
	if err != nil || explanation.After.Trace == nil || explanation.Before.Trace == nil || explanation.ResultSHA256 != report.ResultSHA256 {
		t.Fatal(explanation, err)
	}
	beforeSkipped, afterObligation := false, false
	for _, event := range explanation.Before.Trace.Events {
		beforeSkipped = beforeSkipped || event.Kind == "any_replacements_skipped"
	}
	for _, event := range explanation.After.Trace.Events {
		afterObligation = afterObligation || event.Kind == "all_replacement_obligation"
	}
	if !beforeSkipped || !afterObligation {
		t.Fatal(explanation)
	}
	bounded, err := research.Analyze(ctx, Input{CandidateVersionID: "candidate", RequesterID: "requester", MaxScenarios: 1})
	if err != nil || bounded.Complete || bounded.Skipped == 0 || bounded.IncompleteReason != "scenario_limit" {
		t.Fatal(bounded, err)
	}
	failed := research
	failed.Review.Calculator.Relations = failedRelations{reviews.Calculator.Relations}
	failure, err := failed.Analyze(ctx, Input{CandidateVersionID: "candidate", RequesterID: "requester"})
	if err != nil || failure.Complete || failure.Failed != 1 || failure.IncompleteReason != "technical_failure" {
		t.Fatal(failure, err)
	}
	if failure.Rows[0].Before.Status != "technical_failure" || failure.Rows[0].Before.Result != nil {
		t.Fatal("technical error became route", failure)
	}
	deadlineResearch := research
	deadlineResearch.Timeout = 100 * time.Millisecond
	deadlineResearch.Review.Calculator.Relations = slowRelations{reviews.Calculator.Relations}
	timeoutReport, err := deadlineResearch.Analyze(ctx, Input{CandidateVersionID: "candidate", RequesterID: "requester"})
	if err != nil || timeoutReport.Complete || timeoutReport.Failed != 1 || timeoutReport.Rows[0].Before.Status != "technical_failure" {
		t.Fatal("deadline reported as complete/business failure", timeoutReport, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = research.Analyze(cancelled, Input{CandidateVersionID: "candidate", RequesterID: "requester"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err = store.UpdateDraft(ctx, "candidate", 1, candidateData); err != nil {
		t.Fatal(err)
	}
	read, err = research.Read(ctx, report.ID)
	if err != nil || !contains(read.StaleReasons, "draft_changed") {
		t.Fatal(read, err)
	}
	if _, err = research.Explain(ctx, report.ID, explainedID); !errors.Is(err, ErrStaleReport) {
		t.Fatal("explaining stale report", err)
	}
	if _, err = absences.Confirm(ctx, availability.Period{ID: "real", PersonID: "anna", StartsOn: "2026-10-06", EndsOn: "2026-10-06"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(24 * time.Hour)
	read, err = research.Read(ctx, report.ID)
	if err != nil || !contains(read.StaleReasons, "availability_changed") || !contains(read.StaleReasons, "business_date_changed") {
		t.Fatal(read, err)
	}
	if err = store.Migrate(ctx); err != nil {
		t.Fatal("repeat migration", err)
	}
	active, err := store.Pin(ctx)
	if err != nil || active.ID != "base" {
		t.Fatal("analysis/migration changed active", active, err)
	}
	for i := 0; i < 21; i++ {
		if _, err = store.SaveImpact(ctx, fmt.Sprintf("retention-%02d", i), []byte(`{"saved":true}`)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err = store.ReadImpact(ctx, "retention-00"); !errors.Is(err, catalogpg.ErrUnknownImpact) {
		t.Fatal("unbounded retention", err)
	}
	// A configured wider administrative admission must not loosen storage bounds.
	startWrites, writes := make(chan struct{}), make(chan error, 24)
	for i := 0; i < 24; i++ {
		go func(i int) {
			<-startWrites
			_, err := store.SaveImpact(ctx, fmt.Sprintf("parallel-%02d", i), []byte(`{"saved":true}`))
			writes <- err
		}(i)
	}
	close(startWrites)
	for i := 0; i < 24; i++ {
		if err := <-writes; err != nil {
			t.Fatal(err)
		}
	}
	var reportCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM policy_impact_reports`).Scan(&reportCount); err != nil || reportCount != 20 {
		t.Fatalf("parallel retention: %d reports, %v", reportCount, err)
	}
	if savedPreview, err := reviews.ReadPreview(ctx, preview.ID); err != nil || savedPreview.ResultSHA256 != preview.ResultSHA256 {
		t.Fatal("research retention altered mandatory review", err)
	}
	if _, err = prep.Prepare(ctx, "next-active", candidateData); err != nil {
		t.Fatal(err)
	}
	nextPreview, err := reviews.Preview(ctx, "next-active")
	if err != nil {
		t.Fatal(err)
	}
	if err = reviews.Publish(ctx, nextPreview.ID, nextPreview.ResultSHA256); err != nil {
		t.Fatal(err)
	}
	// bounded report may have expired after retention; save one fresh package
	// using its original fixed base, then check the changed active pointer.
	bounded.ID = "base-stale-proof"
	bounded.ResultSHA256 = ""
	bounded.StaleReasons = nil
	encoded, _ := json.Marshal(bounded)
	if _, err = store.SaveImpact(ctx, bounded.ID, encoded); err != nil {
		t.Fatal(err)
	}
	baseChanged, err := research.Read(ctx, bounded.ID)
	if err != nil || !contains(baseChanged.StaleReasons, "active_version_changed") {
		t.Fatal(baseChanged, err)
	}
}
func contains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
