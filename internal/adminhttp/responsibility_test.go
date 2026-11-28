package adminhttp

import (
	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/publication"
	"approvalrouter/internal/rebac/openfga"
	"approvalrouter/internal/responsibility"
	"approvalrouter/internal/review"
	"approvalrouter/internal/route"
	"bytes"
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestAreaVisibilityWritesReviewsAndRevocationWithDependencies(t *testing.T) {
	dsn, fgaURL := os.Getenv("CATALOG_TEST_DSN"), os.Getenv("OPENFGA_TEST_URL")
	if dsn == "" || fgaURL == "" {
		t.Skip("set real dependencies")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	token, _ := randomToken()
	schema := "test_area_" + token[:12]
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	cfg, _ := pgxpool.ParseConfig(dsn)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := catalogpg.New(pool)
	if err = store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	abs := availability.NewPGStore(pool)
	if err = abs.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	evaluator, _ := pbac.NewEvaluator(ctx)
	checks, _ := os.ReadFile("../../examples/enterprise/checks.json")
	suite, _ := review.ParseSuite(checks)
	fga := openfga.Client{BaseURL: fgaURL}
	prepare := publication.Service{Catalog: store, OpenFGA: fga, Projector: publication.GraphProjector}
	reviews := review.Service{Catalog: store, Availability: abs, Calculator: route.Calculator{PBAC: evaluator, Relations: openfga.NewVersionedRelations(fga), Graphs: openfga.NewGraphCache()}, OpenFGA: fga, Suite: suite, BusinessZone: time.UTC}
	accounts := testAccounts(t)
	a := accounts[2]
	a.ID = "area-admin"
	a.Name = "Area"
	accounts = append(accounts, a)
	access, _ := NewAccess(accounts)
	server := httptest.NewServer(Server{Catalog: store, Access: access, Availability: abs, Preparation: prepare, Review: reviews}.Handler())
	defer server.Close()
	clients := map[string]*cabinetClient{}
	call := func(user, method, path string, body any, want int) map[string]any {
		t.Helper()
		c := clients[user]
		if c == nil {
			jar, _ := cookiejar.New(nil)
			c = &cabinetClient{client: &http.Client{Jar: jar, Timeout: time.Minute}}
			clients[user] = c
		}
		data, _ := json.Marshal(body)
		r, _ := http.NewRequest(method, server.URL+path, bytes.NewReader(data))
		r.Header.Set("X-CSRF-Token", c.csrf)
		resp, err := c.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode != want {
			t.Fatalf("%s %s %s: %d want %d: %v", user, method, path, resp.StatusCode, want, out)
		}
		return out
	}
	for _, id := range []string{"admin", "area-admin", "editor1", "editor2"} {
		out := call(id, "POST", "/admin/session/login", map[string]string{"id": id, "password": "test-password"}, 200)
		clients[id].csrf = out["csrf_token"].(string)
	}
	data, _ := os.ReadFile("../../examples/enterprise/catalog.json")
	graph, _ := responsibility.Parse(data)
	call("admin", "POST", "/admin/drafts", map[string]any{"id": "initial", "graph": graph}, 201)
	version, err := prepare.PrepareDraft(ctx, "initial-version", "initial", 1)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := reviews.Preview(ctx, version.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !preview.Passed {
		t.Fatal("fixture checks failed")
	}
	if err = reviews.Publish(ctx, preview.ID, preview.ResultSHA256); err != nil {
		t.Fatal(err)
	}
	var redisRoot, otherRoot string
	for _, r := range responsibility.Rows(graph, "resources") {
		if responsibility.ID(r, "id") == "redis" {
			redisRoot = "redis"
		}
		if responsibility.ID(r, "id") == "warehouses" {
			otherRoot = "warehouses"
		}
	}
	if redisRoot == "" {
		t.Fatal("missing redis fixture")
	}
	if otherRoot == "" {
		for _, r := range responsibility.Rows(graph, "resources") {
			id := responsibility.ID(r, "id")
			if id != "redis" && responsibility.ID(r, "parent_id") == "org-atlas" {
				otherRoot = id
				break
			}
		}
	}
	if otherRoot == "" {
		t.Fatal("missing second root")
	}
	config := responsibility.Config{Enabled: true, Chiefs: []string{"admin"}, Areas: []responsibility.Area{{ID: "redis", Name: "Redis", RootID: redisRoot}, {ID: "other", Name: "Other", RootID: otherRoot}}, Grants: []responsibility.Grant{{AccountID: "editor1", AreaID: "redis", View: true, Edit: true}, {AccountID: "area-admin", AreaID: "redis", View: true, Edit: true, Review: true, Publish: true, Delegate: true}, {AccountID: "editor2", AreaID: "other", View: true, Edit: true}}, Owners: map[string]map[string]string{}, CategoryAccess: []responsibility.CategoryAccess{}}
	out := call("admin", "PUT", "/admin/responsibility", map[string]any{"expected_revision": 1, "config": config}, 200)
	rev := int64(out["revision"].(float64))
	active := call("editor1", "GET", "/admin/active/graph", nil, 200)["active"].(map[string]any)
	visible := active["graph"].(map[string]any)
	for _, r := range responsibility.Rows(visible, "resources") {
		if responsibility.ID(r, "id") == otherRoot {
			t.Fatal("foreign branch exposed")
		}
	}
	call("editor1", "POST", "/admin/drafts", map[string]any{"id": "local", "base_version_id": version.ID, "graph": visible}, 201)
	var target string
	for _, r := range responsibility.Rows(visible, "resources") {
		if responsibility.ID(r, "parent_id") == "redis" {
			r["name"] = "Local edit"
			target = responsibility.ID(r, "id")
			break
		}
	}
	if target == "" {
		t.Fatal("no redis child")
	}
	call("editor1", "PUT", "/admin/drafts/local", map[string]any{"expected_revision": 1, "graph": visible}, 200)
	stored, _ := store.ReadDraft(ctx, "local")
	full, _ := responsibility.Parse(stored.GraphJSON)
	if len(responsibility.Rows(full, "resources")) != len(responsibility.Rows(graph, "resources")) {
		t.Fatal("hidden graph deleted")
	}
	attacked := responsibility.Graph{}
	json.Unmarshal(responsibility.Encode(visible), &attacked)
	attacked["resources"] = append(attacked["resources"].([]any), map[string]any{"id": otherRoot, "name": "Attack", "category_id": "database", "requestable": false})
	call("editor1", "PUT", "/admin/drafts/local", map[string]any{"expected_revision": 2, "graph": attacked}, 403)
	p := call("editor1", "POST", "/admin/pull-requests", map[string]any{"draft_id": "local", "expected_revision": 2, "title": "Local", "description": "Scoped"}, 201)
	id := p["id"].(string)
	call("editor2", "GET", "/admin/pull-requests/"+id, nil, 403)
	prepared := call("area-admin", "POST", "/admin/pull-requests/"+id+"/prepare", map[string]any{"expected_revision": p["revision"]}, 201)
	actualCases := prepared["preview"].(map[string]any)["cases"].([]any)
	allowedCases := map[string]bool{}
	for _, check := range suite.Checks {
		if config.Can("area-admin", config.ResourceArea(graph, check.Request.ResourceID), "view") {
			allowedCases[check.ID] = true
		}
	}
	if len(actualCases) != len(allowedCases) {
		t.Fatalf("visible mandatory cases: %d want %d", len(actualCases), len(allowedCases))
	}
	for _, raw := range actualCases {
		if !allowedCases[raw.(map[string]any)["id"].(string)] {
			t.Fatal("foreign mandatory case exposed")
		}
	}
	p = prepared["pull_request"].(map[string]any)
	prRevision := int64(p["revision"].(float64))
	candidate := p["candidate_version_id"].(string)
	summary := prepared["preview"].(map[string]any)["check_summary"].(map[string]any)
	if int(summary["global"].(map[string]any)["total"].(float64)) != len(suite.Checks) {
		t.Fatal("global checks hidden by projection")
	}
	requester := responsibility.ID(responsibility.Rows(visible, "people")[0], "id")
	report := call("area-admin", "POST", "/admin/impacts", map[string]any{"candidate_version_id": candidate, "requester_id": requester, "max_scenarios": 16, "focus_resource_ids": []string{target}}, 201)
	for _, raw := range report["rows"].([]any) {
		row := raw.(map[string]any)
		if row["request"].(map[string]any)["resource_id"] != target {
			t.Fatal("foreign impact row exposed")
		}
	}
	call("area-admin", "GET", "/admin/impacts/"+report["id"].(string), nil, 200)
	call("editor2", "GET", "/admin/impacts/"+report["id"].(string), nil, 403)
	call("area-admin", "POST", "/admin/impacts", map[string]any{"candidate_version_id": candidate, "requester_id": requester, "max_scenarios": 16, "focus_resource_ids": []string{otherRoot}}, 403)
	call("area-admin", "POST", "/admin/pull-requests/"+id+"/approve-area", map[string]any{"expected_revision": prRevision, "authority_revision": rev, "candidate_id": candidate, "area_id": "redis"}, 200)
	record, _ := store.ReadPullRequest(ctx, id)
	approvals, _ := store.AreaApprovals(ctx, record, rev)
	if len(approvals) != 1 {
		t.Fatal("approval not saved")
	}
	config.Grants[1].Review = false
	config.Grants[1].Publish = false
	call("admin", "PUT", "/admin/responsibility", map[string]any{"expected_revision": rev, "config": config}, 200)
	call("area-admin", "POST", "/admin/pull-requests/"+id+"/accept", map[string]any{"expected_revision": prRevision, "review_id": p["review_id"], "approved_result_sha256": prepared["preview"].(map[string]any)["result_sha256"]}, 403)
	still, _ := store.Pin(ctx)
	if still.ID != version.ID {
		t.Fatal("revoked reviewer published")
	}
	config.Grants[1].Review = true
	config.Grants[1].Publish = true
	authorityReply := call("admin", "PUT", "/admin/responsibility", map[string]any{"expected_revision": rev + 1, "config": config}, 200)
	latest := int64(authorityReply["revision"].(float64))
	call("area-admin", "POST", "/admin/pull-requests/"+id+"/approve-area", map[string]any{"expected_revision": prRevision, "authority_revision": rev, "candidate_id": candidate, "area_id": "redis"}, 409)
	call("editor1", "POST", "/admin/pull-requests/"+id+"/approve-area", map[string]any{"expected_revision": prRevision, "authority_revision": latest, "candidate_id": candidate, "area_id": "redis"}, 403)
	call("area-admin", "POST", "/admin/pull-requests/"+id+"/approve-area", map[string]any{"expected_revision": prRevision, "authority_revision": latest, "candidate_id": candidate, "area_id": "redis"}, 200)
	call("area-admin", "POST", "/admin/pull-requests/"+id+"/accept", map[string]any{"expected_revision": prRevision, "review_id": p["review_id"], "approved_result_sha256": prepared["preview"].(map[string]any)["result_sha256"], "acknowledge_common_changes": true}, 200)
	published, _ := store.Pin(ctx)
	if published.ID != candidate {
		t.Fatal("approved candidate not activated")
	}
	foreign := call("editor2", "GET", "/admin/active/graph", nil, 200)["active"].(map[string]any)["graph"]
	call("editor2", "POST", "/admin/drafts", map[string]any{"id": "private-other", "base_version_id": candidate, "graph": foreign}, 201)
	call("editor2", "POST", "/admin/prepare", map[string]any{"version_id": "private-other-version", "draft_id": "private-other", "expected_revision": 1}, 201)
	call("area-admin", "GET", "/admin/versions/private-other-version", nil, 403)
}

func TestScopedExportCannotExposeRawMandatoryResults(t *testing.T) {
	c := responsibility.Config{Enabled: true, Chiefs: []string{"chief"}, Areas: []responsibility.Area{{ID: "it", Name: "IT", RootID: "it"}, {ID: "fin", Name: "Finance", RootID: "fin"}}, Grants: []responsibility.Grant{{AccountID: "editor", AreaID: "it", View: true}}}
	g, _ := responsibility.Parse([]byte(`{"format_version":1,"resources":[{"id":"it","name":"IT","category_id":"db"},{"id":"fin","name":"SECRET FINANCE","category_id":"db"}],"categories":[{"id":"db","name":"DB","access_types":[],"attributes":[]}],"policies":[],"layouts":[],"people":[],"groups":[],"roles":[],"assignments":[],"uses":[],"memberships":[]}`))
	p := c.Project("editor", g)
	v := map[string]any{"mandatory_result_bytes_base64": "SECRET RAW", "cases": []any{map[string]any{"request": map[string]any{"resource_id": "fin"}, "id": "SECRET CASE"}}, "common_warnings": []any{map[string]any{"entity_id": "fin", "message": "SECRET WARNING"}}, "graph": map[string]any(g)}
	out := filterScopedValue(v, "", c, "editor", g, p)
	data, _ := json.Marshal(out)
	if bytes.Contains(data, []byte("SECRET")) {
		t.Fatal(string(data))
	}
}
