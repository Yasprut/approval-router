package adminhttp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	routev1 "approvalrouter/api/route/v1"
	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/publication"
	"approvalrouter/internal/rebac/openfga"
	"approvalrouter/internal/review"
	"approvalrouter/internal/route"
	"approvalrouter/internal/transport/grpcroute"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestOperatorAPIWithIsolatedPostgresAndOpenFGA(t *testing.T) {
	dsn, fgaURL := os.Getenv("CATALOG_TEST_DSN"), os.Getenv("OPENFGA_TEST_URL")
	if dsn == "" || fgaURL == "" {
		t.Skip("set CATALOG_TEST_DSN and OPENFGA_TEST_URL")
	}
	ctx := context.Background()
	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	schema := "test_admin_" + hex.EncodeToString(random)
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer adminPool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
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
	catalogs := catalogpg.New(pool)
	if err := catalogs.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	absences := availability.NewPGStore(pool)
	if err := absences.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	checks, err := os.ReadFile("../../examples/demo/checks.json")
	if err != nil {
		t.Fatal(err)
	}
	suite, err := review.ParseSuite(checks)
	if err != nil {
		t.Fatal(err)
	}
	evaluator, err := pbac.NewEvaluator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fga := openfga.Client{BaseURL: fgaURL, HTTP: &http.Client{Timeout: 5 * time.Second}}
	fixed := time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)
	reviews := review.Service{Catalog: catalogs, Availability: absences, Calculator: route.Calculator{PBAC: evaluator, Relations: fga}, OpenFGA: fga, Suite: suite, BusinessZone: time.UTC, Now: func() time.Time { return fixed }}
	handler := Server{Catalog: catalogs, Availability: absences, Preparation: publication.Service{Catalog: catalogs, OpenFGA: fga, Projector: publication.GraphProjector}, Review: reviews}.handler()
	server := httptest.NewServer(handler)
	defer server.Close()
	call := func(method, path string, input any, want int) map[string]any {
		t.Helper()
		var body []byte
		if input != nil {
			body, err = json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
		}
		request, err := http.NewRequest(method, server.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var output map[string]any
		if err := json.NewDecoder(response.Body).Decode(&output); err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != want {
			t.Fatalf("%s %s: status %d, want %d: %v", method, path, response.StatusCode, want, output)
		}
		return output
	}
	empty := map[string]any{"format_version": 1, "policy_semantics_version": 1, "categories": []any{}, "resources": []any{}, "people": []any{}, "groups": []any{}, "roles": []any{}, "memberships": []any{}, "assignments": []any{}, "uses": []any{}}
	call("POST", "/admin/drafts", map[string]any{"id": "empty", "graph": empty}, 201)
	if call("GET", "/admin/active/graph", nil, 200)["active"] != nil {
		t.Fatal("empty start has active catalog")
	}
	graph, err := os.ReadFile("../../examples/demo/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var graphValue any
	if err := json.Unmarshal(graph, &graphValue); err != nil {
		t.Fatal(err)
	}
	call("POST", "/admin/drafts", map[string]any{"id": "draft", "graph": graphValue}, 201)
	listed := call("GET", "/admin/drafts", nil, 200)["drafts"].([]any)
	if len(listed) != 2 {
		t.Fatalf("draft list: %v", listed)
	}
	broken := map[string]any{"format_version": 1, "categories": []any{}, "resources": []any{map[string]any{"id": "broken", "name": "Broken", "category_id": "missing"}}}
	call("PUT", "/admin/drafts/draft", map[string]any{"expected_revision": 1, "graph": broken}, 400)
	if call("GET", "/admin/drafts/draft", nil, 200)["revision"].(float64) != 1 {
		t.Fatal("invalid save changed revision")
	}
	prepared := call("POST", "/admin/prepare", map[string]any{"version_id": "v1", "draft_id": "draft", "expected_revision": 1}, 201)
	if prepared["draft_revision"].(float64) != 1 {
		t.Fatal("missing prepared source revision")
	}
	test := call("POST", "/admin/versions/v1/calculate", map[string]any{"requester_id": "requester", "resource_id": "pg143", "access_type_id": "modify"}, 200)
	result := test["result"].(map[string]any)
	if result["SelectedLayoutID"] != "it" || result["Ready"] == nil {
		t.Fatalf("prepared calculation: %v", result)
	}
	diagnostics := test["diagnostics"].(map[string]any)
	if diagnostics["selected_layout_id"] != result["SelectedLayoutID"] || diagnostics["policy_checks"] == nil || diagnostics["layout_checks"] == nil {
		t.Fatalf("missing diagnostics for the prepared calculation: %v", diagnostics)
	}
	if call("GET", "/admin/active", nil, 200)["active"] != nil {
		t.Fatal("arbitrary test activated version")
	}
	preview := call("POST", "/admin/previews", map[string]any{"candidate_version_id": "v1"}, 201)
	if preview["passed"] != true {
		t.Fatalf("mandatory checks failed: %v", preview)
	}
	reviewID := preview["id"].(string)
	fresh := call("GET", "/admin/previews/"+reviewID+"/freshness", nil, 200)
	if len(fresh["stale_reasons"].([]any)) != 0 {
		t.Fatal(fresh)
	}
	bundle := call("GET", "/admin/previews/"+reviewID+"/bundle", nil, 200)
	if bundle["purpose"] != "human_review_only" || bundle["mandatory_result_bytes_base64"] == nil {
		t.Fatal(bundle)
	}
	virtual := call("POST", "/admin/versions/v1/calculate", map[string]any{"requester_id": "requester", "resource_id": "pg143", "access_type_id": "modify", "virtual_absent_user_ids": []string{"anna"}}, 200)
	if virtual["virtual_absent_user_ids"].([]any)[0] != "anna" {
		t.Fatal(virtual)
	}
	call("POST", "/admin/versions/v1/calculate", map[string]any{"requester_id": "requester", "resource_id": "pg143", "access_type_id": "modify", "virtual_absent_user_ids": []string{"missing"}}, 400)
	if call("GET", "/admin/absences", nil, 200)["availability_revision"].(float64) != 0 {
		t.Fatal("virtual absence wrote availability")
	}

	reopened := call("GET", "/admin/previews/"+reviewID, nil, 200)
	if reopened["result_sha256"] != preview["result_sha256"] || reopened["draft_revision"].(float64) != 1 {
		t.Fatal("persisted preview mismatch")
	}
	source := call("GET", "/admin/versions/v1", nil, 200)["source"].(map[string]any)
	if source["draft_id"] != "draft" {
		t.Fatal("version source not persisted")
	}
	modified := bytes.Replace(graph, []byte("База данных"), []byte("База данных обновлённая"), 1)
	var changed any
	if err := json.Unmarshal(modified, &changed); err != nil {
		t.Fatal(err)
	}
	call("PUT", "/admin/drafts/draft", map[string]any{"expected_revision": 1, "graph": changed}, 200)
	call("PUT", "/admin/drafts/draft", map[string]any{"expected_revision": 1, "graph": changed}, 409)
	stale := call("GET", "/admin/previews/"+reviewID+"/freshness", nil, 200)
	if len(stale["stale_reasons"].([]any)) != 1 || stale["stale_reasons"].([]any)[0] != "draft_changed" {
		t.Fatal(stale)
	}
	call("POST", "/admin/publish", map[string]any{"review_id": reviewID, "approved_result_sha256": preview["result_sha256"]}, 409)
	if call("GET", "/admin/active", nil, 200)["active"] != nil {
		t.Fatal("stale preview activated version")
	}
	call("POST", "/admin/prepare", map[string]any{"version_id": "v2", "draft_id": "draft", "expected_revision": 2}, 201)
	refreshed := call("POST", "/admin/previews", map[string]any{"candidate_version_id": "v2"}, 201)
	call("POST", "/admin/publish", map[string]any{"review_id": refreshed["id"], "approved_result_sha256": refreshed["result_sha256"]}, 200)
	if call("GET", "/admin/active", nil, 200)["active"].(map[string]any)["version_id"] != "v2" {
		t.Fatal("published version not active")
	}
	worker := grpcroute.Server{Calculator: route.Service{Catalog: catalogs, Availability: absences,
		Calculator: route.Calculator{PBAC: evaluator, Relations: fga}, BusinessZone: time.UTC,
		Now: func() time.Time { return fixed }}}
	workRequest := &routev1.AccessRequest{RequesterId: "requester", ResourceId: "pg143", AccessTypeId: "modify"}
	workVersion := func(want string) {
		t.Helper()
		response, err := worker.CalculateRoute(ctx, workRequest)
		if err != nil || response.GetReady() == nil || response.GetContext().GetConfigurationVersionId() != want {
			t.Fatalf("working gRPC version = %+v, %v; want %s", response, err, want)
		}
	}
	workVersion("v2")
	newGraph := bytes.Replace(modified, []byte("База данных обновлённая"), []byte("База данных новая"), 1)
	var newer any
	if err := json.Unmarshal(newGraph, &newer); err != nil {
		t.Fatal(err)
	}
	call("PUT", "/admin/drafts/draft", map[string]any{"expected_revision": 2, "graph": newer}, 200)
	call("POST", "/admin/prepare", map[string]any{"version_id": "v3", "draft_id": "draft", "expected_revision": 3}, 201)
	call("POST", "/admin/versions/v3/calculate", map[string]any{"requester_id": "requester", "resource_id": "pg143", "access_type_id": "modify"}, 200)
	workVersion("v2") // Saving, preparing and testing do not affect the working endpoint.
	third := call("POST", "/admin/previews", map[string]any{"candidate_version_id": "v3"}, 201)
	call("POST", "/admin/publish", map[string]any{"review_id": third["id"], "approved_result_sha256": third["result_sha256"]}, 200)
	workVersion("v3")
	absence := map[string]any{"id": "leave", "person_id": "anna", "starts_on": "2026-10-04", "ends_on": "2026-10-06"}
	call("POST", "/admin/absence-drafts", absence, 201)
	if call("GET", "/admin/absences", nil, 200)["availability_revision"].(float64) != 0 {
		t.Fatal("draft changed availability")
	}
	saved := call("GET", "/admin/absence-drafts/leave", nil, 200)
	if saved["revision"].(float64) != 1 {
		t.Fatal("absence draft not persisted")
	}
	call("PUT", "/admin/absence-drafts/leave", map[string]any{"expected_revision": 1, "person_id": "anna", "starts_on": "2026-10-04", "ends_on": "2026-10-07"}, 200)
	call("POST", "/admin/absence-drafts/leave/confirm", map[string]any{"expected_revision": 1}, 409)
	call("POST", "/admin/absence-drafts/leave/confirm", map[string]any{"expected_revision": 2}, 200)
	if call("GET", "/admin/absences", nil, 200)["availability_revision"].(float64) != 1 {
		t.Fatal("confirmation did not advance availability")
	}
	period := call("GET", "/admin/absences/leave", nil, 200)
	if period["ends_on"] != "2026-10-07" {
		t.Fatal("confirmed wrong period")
	}
	call("POST", "/admin/absences/leave/cancel", map[string]any{"returned_on": "2026-10-05"}, 200)
	if call("GET", "/admin/absences", nil, 200)["availability_revision"].(float64) != 2 {
		t.Fatal("return did not advance availability")
	}
	// A failed relation dependency is a technical error, never a ready route.
	failed := reviews
	failed.OpenFGA = openfga.Client{BaseURL: "http://127.0.0.1:1", HTTP: &http.Client{Timeout: time.Second}}
	if _, err := failed.Preview(ctx, "v3"); err == nil {
		t.Fatal("unavailable dependency accepted mandatory preview")
	}
}
