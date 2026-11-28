package review

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/publication"
	"approvalrouter/internal/rebac/openfga"
	"approvalrouter/internal/route"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestParseSuiteRejectsAmbiguousAndIncompleteChecks(t *testing.T) {
	for _, data := range []string{
		`{"checks":[]}`,
		`{"checks":[{"id":"a","id":"b","request":{"requester_id":"r","resource_id":"x","access_type_id":"read"},"expect":"ready"}]}`,
		`{"checks":[{"id":"a","request":{"requester_id":"r","resource_id":"x","access_type_id":"read"},"expect":"unresolved"}]}`,
		`{"checks":[{"id":"a","request":{"requester_id":"r","resource_id":"x","access_type_id":"read"},"expect":"ready","unknown":true}]}`,
	} {
		if _, err := ParseSuite([]byte(data)); !errors.Is(err, ErrInvalidSuite) {
			t.Errorf("suite %s: %v", data, err)
		}
	}
}

func TestReviewedPublicationWithPostgresAndOpenFGA(t *testing.T) {
	dsn, baseURL := os.Getenv("CATALOG_TEST_DSN"), os.Getenv("OPENFGA_TEST_URL")
	if dsn == "" || baseURL == "" {
		t.Skip("set CATALOG_TEST_DSN and OPENFGA_TEST_URL")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	schema := "test_review_" + hex.EncodeToString(random)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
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
	catalogStore := catalogpg.New(pool)
	if err := catalogStore.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	absences := availability.NewPGStore(pool)
	if err := absences.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	graph, err := os.ReadFile("../../examples/demo/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	checks, err := os.ReadFile("../../examples/demo/checks.json")
	if err != nil {
		t.Fatal(err)
	}
	suite, err := ParseSuite(checks)
	if err != nil {
		t.Fatal(err)
	}
	fga := openfga.Client{BaseURL: baseURL}
	prepare := publication.Service{Catalog: catalogStore, OpenFGA: fga, Projector: publication.GraphProjector}
	if _, err := prepare.Prepare(ctx, "candidate", graph); err != nil {
		t.Fatal(err)
	}
	evaluator, err := pbac.NewEvaluator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	current := time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)
	relations := openfga.NewVersionedRelations(fga)
	graphs := openfga.NewGraphCache()
	warmCalls := 0
	warmVersion := func(ctx context.Context, version catalogpg.Version) error {
		warmCalls++
		p, err := graphs.Pin(ctx, version)
		if err != nil {
			return err
		}
		if err := evaluator.WarmGraph(ctx, p.Catalog()); err != nil {
			return err
		}
		_, err = relations.Warm(ctx, p)
		return err
	}
	service := Service{WarmVersion: warmVersion, Catalog: catalogStore, Availability: absences,
		Calculator: route.Calculator{PBAC: evaluator, Relations: relations, Graphs: graphs}, OpenFGA: fga,
		Suite: suite, BusinessZone: time.UTC, Now: func() time.Time { return current }}

	// An old persisted package remains byte-for-byte approved data: do not add
	// computed differences when reading, or rewrite its digest after an upgrade.
	legacyJSON := []byte(`[{"id":"legacy","expected":"ready","passed":true,"changed":false,"candidate":{"Context":{},"SelectedLayoutID":"it","Ready":[],"Reasons":null}}]`)
	legacyDigest := sha256.Sum256(legacyJSON)
	preparedLegacy, err := catalogStore.Prepared(ctx, "candidate")
	if err != nil {
		t.Fatal(err)
	}
	suiteDigest, _ := suite.Hash()
	if err := catalogStore.SaveReview(ctx, catalogpg.Review{ID: "legacy-review", CandidateVersionID: "candidate", CandidateSnapshotSHA256: preparedLegacy.SnapshotSHA256, SuiteSHA256: suiteDigest, AvailabilityDate: "2026-10-04", EvaluatedAt: current, ResultJSON: legacyJSON, ResultSHA256: hex.EncodeToString(legacyDigest[:]), Passed: true}); err != nil {
		t.Fatal(err)
	}
	readLegacy, err := service.ReadPreview(ctx, "legacy-review")
	if err != nil || readLegacy.ResultSHA256 != hex.EncodeToString(legacyDigest[:]) || readLegacy.Cases[0].Difference != nil || readLegacy.Cases[0].FormatVersion != 0 {
		t.Fatal("legacy result reinterpreted", readLegacy, err)
	}
	recordLegacy, err := catalogStore.ReadReview(ctx, "legacy-review")
	if err != nil || !bytes.Equal(recordLegacy.ResultJSON, legacyJSON) {
		t.Fatal("legacy bytes rewritten", err)
	}
	warmFailure := errors.New("warm-up failed")
	service.WarmVersion = func(context.Context, catalogpg.Version) error { return warmFailure }
	if _, err := service.Preview(ctx, "candidate"); !errors.Is(err, warmFailure) {
		t.Fatal("warm failure ignored", err)
	}
	service.WarmVersion = warmVersion
	preview, err := service.Preview(ctx, "candidate")
	if err != nil || !preview.Passed || len(preview.Cases) != 3 {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	if err := service.Publish(ctx, preview.ID, hex.EncodeToString(make([]byte, 32))); !errors.Is(err, catalogpg.ErrReviewChanged) {
		t.Fatalf("wrong approval hash: %v", err)
	}
	if _, err := catalogStore.Pin(ctx); !errors.Is(err, catalogpg.ErrNoActiveVersion) {
		t.Fatalf("rejected approval changed active version: %v", err)
	}
	start, _ := availability.ParseDate("2026-10-04")
	end, _ := availability.ParseDate("2026-10-05")
	if _, err := absences.Confirm(ctx, availability.Period{ID: "leave", PersonID: "anna", StartsOn: start, EndsOn: end}); err != nil {
		t.Fatal(err)
	}
	if err := service.Publish(ctx, preview.ID, preview.ResultSHA256); !errors.Is(err, catalogpg.ErrReviewChanged) {
		t.Fatalf("stale availability review: %v", err)
	}
	preview, err = service.Preview(ctx, "candidate")
	if err != nil || !preview.Passed || preview.AvailabilityRevision != 1 {
		t.Fatalf("refreshed preview = %+v, %v", preview, err)
	}

	// Real ANY calculation with Anna absent must contain only Boris; the
	// exact route also independently asserts all subsequent mandatory stages.
	exact := RouteExpectation{FormatVersion: 1, Mode: "exact", LayoutID: "it", Stages: [][]TaskExpectation{
		{{PolicyTaskID: "it-owner", ResourceID: "pg143", Mode: "any_one", Candidates: []string{"boris"}}},
		{{PolicyTaskID: "it-system", ResourceID: "billing", Mode: "any_one", Candidates: []string{"billing-owner"}}},
		{{PolicyTaskID: "it-security", ResourceID: "pg143", Mode: "any_one", Candidates: []string{"security"}}},
	}}
	if !exact.matches(preview.Cases[0].Candidate) {
		t.Fatal("real ANY violates independently authored route", preview.Cases[0].Candidate)
	}

	var allGraph catalog.Graph
	if err := json.Unmarshal(graph, &allGraph); err != nil {
		t.Fatal(err)
	}
	allGraph.Policies[0].Tasks[0].Mode = "all"
	allGraph.People = append(allGraph.People, catalog.Named{ID: "y", Name: "Second deputy"})
	allGraph.Replacements = append(allGraph.Replacements, catalog.Replacement{ID: "r2", PersonID: "anna", ReplacementPersonID: "y", Kind: "delegate"})
	allJSON, _ := json.Marshal(allGraph)
	allVersion, err := prepare.Prepare(ctx, "exact-all", allJSON)
	if err != nil {
		t.Fatal(err)
	}
	pinnedAbsences, err := absences.Pin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	allResult, err := service.Calculator.CalculatePinned(ctx, allVersion, pinnedAbsences, suite.Checks[0].Request, current, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	exact.Stages[0] = []TaskExpectation{{PolicyTaskID: "it-owner", ResourceID: "pg143", Mode: "all", Candidates: []string{"boris"}}, {PolicyTaskID: "it-owner", ResourceID: "pg143", Mode: "any_one", ReplacementFor: "anna", Candidates: []string{"x", "y"}}}
	if !exact.matches(allResult) {
		t.Fatal("real ALL violates replacement obligation", allResult)
	}
	service.Suite.Checks[0].Expect = "unresolved"
	service.Suite.Checks[0].ReasonCode = "NO_MATCHING_POLICY"
	if err := service.Publish(ctx, preview.ID, preview.ResultSHA256); !errors.Is(err, catalogpg.ErrReviewChanged) {
		t.Fatalf("changed mandatory checks: %v", err)
	}
	failedPreview, err := service.Preview(ctx, "candidate")
	if err != nil || failedPreview.Passed || failedPreview.Cases[0].Passed {
		t.Fatalf("failed check preview = %+v, %v", failedPreview, err)
	}
	if err := service.Publish(ctx, failedPreview.ID, failedPreview.ResultSHA256); !errors.Is(err, catalogpg.ErrReviewNotPassed) {
		t.Fatalf("failed check publication: %v", err)
	}
	service.Suite, err = ParseSuite(checks)
	if err != nil {
		t.Fatal(err)
	}
	service.WarmVersion = func(context.Context, catalogpg.Version) error { return warmFailure }
	if err := service.Publish(ctx, preview.ID, preview.ResultSHA256); !errors.Is(err, warmFailure) {
		t.Fatal("publish ignored warm failure", err)
	}
	candidate, err := catalogStore.Prepared(ctx, "candidate")
	if err != nil {
		t.Fatal(err)
	}
	extra := openfga.Tuple{User: "user:outside", Relation: "assignee", Object: "role_binding:" + openfga.RoleBindingID("pg143", "owner")}
	write := func(action string) {
		body, _ := json.Marshal(map[string]any{"authorization_model_id": candidate.OpenFGAModelID, action: map[string]any{"tuple_keys": []openfga.Tuple{extra}}})
		response, err := http.Post(baseURL+"/stores/"+candidate.OpenFGAStoreID+"/write", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode >= 300 {
			t.Fatalf("write: %d", response.StatusCode)
		}
	}
	// A warm proof must never bypass the fresh publication gate. Mutate after
	// the first gate to prove that the check after warming is also effective.
	service.WarmVersion = func(context.Context, catalogpg.Version) error { write("writes"); return nil }
	publishErr := service.Publish(ctx, preview.ID, preview.ResultSHA256)
	write("deletes")
	if !errors.Is(publishErr, ErrProjectionChanged) {
		t.Fatal("post-warm mutation missed", publishErr)
	}
	if _, err := catalogStore.Pin(ctx); !errors.Is(err, catalogpg.ErrNoActiveVersion) {
		t.Fatal("failed publication changed active version", err)
	}
	service.WarmVersion = warmVersion
	if err := service.Publish(ctx, preview.ID, preview.ResultSHA256); err != nil {
		t.Fatal(err)
	}
	if warmCalls < 2 {
		t.Fatal("warm hook not called for preview and publication")
	}
	active, err := catalogStore.Pin(ctx)
	if err != nil || active.ID != "candidate" {
		t.Fatalf("active = %+v, %v", active, err)
	}
	if err := service.Publish(ctx, preview.ID, preview.ResultSHA256); !errors.Is(err, catalogpg.ErrReviewPublished) {
		t.Fatalf("second publication: %v", err)
	}
}
