package adminhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/publication"
	"approvalrouter/internal/rebac/openfga"
	"approvalrouter/internal/review"
	"approvalrouter/internal/route"
	"github.com/jackc/pgx/v5/pgxpool"
)

type cabinetClient struct {
	client *http.Client
	csrf   string
}

func TestCabinetConcurrentEditorsAndAtomicPublicationWithDependencies(t *testing.T) {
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
	token, err := randomToken()
	if err != nil {
		t.Fatal(err)
	}
	schema := "test_cabinet_" + token[:16]
	if _, err = adminPool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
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
	if err = catalogs.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	absences := availability.NewPGStore(pool)
	if err = absences.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	checks, err := os.ReadFile("../../examples/enterprise/checks.json")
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
	fga := openfga.Client{BaseURL: fgaURL}
	access, err := NewAccess(testAccounts(t))
	if err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)
	reviews := review.Service{Catalog: catalogs, Availability: absences, Calculator: route.Calculator{PBAC: evaluator, Relations: openfga.NewVersionedRelations(fga), Graphs: openfga.NewGraphCache()}, OpenFGA: fga, Suite: suite, BusinessZone: time.UTC, Now: func() time.Time { return fixed }}
	server := httptest.NewServer(Server{Catalog: catalogs, Availability: absences, Preparation: publication.Service{Catalog: catalogs, OpenFGA: fga, Projector: publication.GraphProjector}, Review: reviews, Access: access}.Handler())
	defer server.Close()
	clients := map[string]*cabinetClient{}
	call := func(user, method, path string, input any, want int) map[string]any {
		t.Helper()
		encoded, _ := json.Marshal(input)
		c := clients[user]
		if c == nil {
			jar, _ := cookiejar.New(nil)
			c = &cabinetClient{client: &http.Client{Jar: jar, Timeout: 90 * time.Second}}
			clients[user] = c
		}
		req, err := http.NewRequest(method, server.URL+path, bytes.NewReader(encoded))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", c.csrf)
		res, err := c.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var value map[string]any
		if err = json.NewDecoder(res.Body).Decode(&value); err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Fatalf("%s %s %s: got %d want %d: %v", user, method, path, res.StatusCode, want, value)
		}
		return value
	}
	for _, user := range []string{"admin", "editor1", "editor2"} {
		login := call(user, "POST", "/admin/session/login", map[string]string{"id": user, "password": "test-password"}, 200)
		clients[user].csrf = login["csrf_token"].(string)
	}
	data, err := os.ReadFile("../../examples/enterprise/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var graph catalog.Graph
	if err = json.Unmarshal(data, &graph); err != nil {
		t.Fatal(err)
	}
	create := func(user, id, base string, g catalog.Graph) {
		t.Helper()
		call(user, "POST", "/admin/drafts", map[string]any{"id": id, "base_version_id": base, "graph": g}, 201)
	}
	submit := func(user, id, title string) string {
		t.Helper()
		p := call(user, "POST", "/admin/pull-requests", map[string]any{"draft_id": id, "expected_revision": 1, "title": title, "description": "Независимое изменение"}, 201)
		return p["id"].(string)
	}
	get := func(id string) map[string]any {
		t.Helper()
		return call("admin", "GET", "/admin/pull-requests/"+id, nil, 200)
	}
	prepare := func(id string) (map[string]any, map[string]any) {
		t.Helper()
		p := get(id)["pull_request"].(map[string]any)
		result := call("admin", "POST", "/admin/pull-requests/"+id+"/prepare", map[string]any{"expected_revision": p["revision"]}, 201)
		return result["pull_request"].(map[string]any), result["preview"].(map[string]any)
	}
	accept := func(p, preview map[string]any, want int) {
		t.Helper()
		call("admin", "POST", "/admin/pull-requests/"+p["id"].(string)+"/accept", map[string]any{"expected_revision": p["revision"], "review_id": preview["id"], "approved_result_sha256": preview["result_sha256"]}, want)
	}
	create("admin", "initial", "", graph)
	initial := submit("admin", "initial", "Исходная конфигурация")
	p, preview := prepare(initial)
	if preview["passed"] != true || len(preview["cases"].([]any)) != 22 {
		t.Fatalf("mandatory: %v", preview)
	}
	accept(p, preview, 200)
	active, err := catalogs.Pin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	baseID := active.ID
	oldBytes := string(active.SnapshotJSON)
	// Two personal branches, both authored before either PR is accepted.
	g1 := graph
	g1.People = append([]catalog.Named{}, graph.People...)
	g1.People[0].Name = "Первое независимое изменение"
	g2 := graph
	g2.Resources = append([]catalog.Resource{}, graph.Resources...)
	g2.Resources[0].Name = "Второе независимое изменение"
	create("editor1", "editor-one", baseID, g1)
	create("editor2", "editor-two", baseID, g2)
	call("editor2", "GET", "/admin/drafts/editor-one", nil, 403)
	call("editor2", "PUT", "/admin/drafts/editor-one", map[string]any{"expected_revision": 1, "graph": g2}, 403)
	list := call("editor1", "GET", "/admin/drafts", nil, 200)
	if len(list["drafts"].([]any)) != 1 {
		t.Fatal(list)
	}
	first, second := submit("editor1", "editor-one", "Первый PR"), submit("editor2", "editor-two", "Второй PR")
	call("editor1", "POST", "/admin/pull-requests/"+first+"/prepare", map[string]any{"expected_revision": 1}, 403)
	call("admin", "POST", "/admin/publish", map[string]any{}, 403)
	p1, v1 := prepare(first)
	p2, v2 := prepare(second)
	call("editor2", "POST", "/admin/pull-requests/"+second+"/accept", map[string]any{}, 403)
	accept(p1, v1, 200)
	accept(p1, v1, 200) // Lost response retry is idempotent.
	accept(p2, v2, 409)
	latest, err := catalogs.Pin(ctx)
	if err != nil || latest.ID != p1["candidate_version_id"] {
		t.Fatal(latest.ID, err)
	}
	detail := get(second)
	if detail["base_stale"] != true || len(detail["conflicts"].([]any)) != 0 {
		t.Fatal(detail)
	}
	call("editor2", "POST", "/admin/pull-requests/"+second+"/rebase", map[string]any{"expected_revision": p2["revision"], "expected_active_id": latest.ID, "resolutions": map[string]string{}}, 200)
	p2, v2 = prepare(second)
	if v2["passed"] != true {
		t.Fatal(v2)
	}
	// Failure while recording acceptance rolls back the PR, review and pointer.
	_, err = pool.Exec(ctx, `CREATE FUNCTION reject_publish_event() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.kind='published' THEN RAISE EXCEPTION 'injected publication event failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER reject_publish_event BEFORE INSERT ON pull_request_events FOR EACH ROW EXECUTE FUNCTION reject_publish_event()`)
	if err != nil {
		t.Fatal(err)
	}
	accept(p2, v2, 500)
	unchanged, _ := catalogs.Pin(ctx)
	if unchanged.ID != latest.ID || get(second)["pull_request"].(map[string]any)["status"] != "open" {
		t.Fatal("partial publication")
	}
	stored, err := catalogs.ReadReview(ctx, v2["id"].(string))
	if err != nil || stored.PublishedAt != nil {
		t.Fatal("review committed alone", err)
	}
	if _, err = pool.Exec(ctx, `DROP TRIGGER reject_publish_event ON pull_request_events`); err != nil {
		t.Fatal(err)
	}
	accept(p2, v2, 200)
	final, err := catalogs.Pin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var merged catalog.Graph
	json.Unmarshal(final.SnapshotJSON, &merged)
	if merged.People[0].Name != g1.People[0].Name || merged.Resources[0].Name != g2.Resources[0].Name {
		t.Fatal("independent PR lost")
	}
	if string(active.SnapshotJSON) != oldBytes {
		t.Fatal("old pinned version changed")
	}
	// Same field edited twice: explicit selection is required.
	c1 := merged
	c1.Resources = append([]catalog.Resource{}, merged.Resources...)
	c1.Resources[0].Name = "Conflict A"
	c2 := merged
	c2.Resources = append([]catalog.Resource{}, merged.Resources...)
	c2.Resources[0].Name = "Conflict B"
	create("editor1", "conflict-one", final.ID, c1)
	create("editor2", "conflict-two", final.ID, c2)
	one, two := submit("editor1", "conflict-one", "Конфликт A"), submit("editor2", "conflict-two", "Конфликт B")
	a, b := prepare(one)
	accept(a, b, 200)
	conflict := get(two)
	conflicts := conflict["conflicts"].([]any)
	if len(conflicts) != 1 {
		t.Fatalf("conflicts %v", conflicts)
	}
	path := conflicts[0].(map[string]any)["path"].(string)
	current := conflict["active_version_id"].(string)
	pr := conflict["pull_request"].(map[string]any)
	call("editor2", "POST", "/admin/pull-requests/"+two+"/rebase", map[string]any{"expected_revision": pr["revision"], "expected_active_id": current, "resolutions": map[string]string{}}, 409)
	call("editor2", "POST", "/admin/pull-requests/"+two+"/rebase", map[string]any{"expected_revision": pr["revision"], "expected_active_id": current, "resolutions": map[string]string{path: "proposed"}}, 200)
	a, b = prepare(two)
	call("admin", "POST", "/admin/pull-requests/"+two+"/accept", map[string]any{"expected_revision": a["revision"], "review_id": b["id"], "approved_result_sha256": fmt.Sprintf("%064d", 0)}, 409)
	accept(a, b, 200)
	// Failed mandatory checks leave an open proposal and preserve active.
	active, err = catalogs.Pin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var broken catalog.Graph
	json.Unmarshal(active.SnapshotJSON, &broken)
	broken.Policies = []catalog.Policy{}
	create("editor1", "mandatory-failure", active.ID, broken)
	failure := submit("editor1", "mandatory-failure", "Без политик")
	a, b = prepare(failure)
	if b["passed"] != false {
		t.Fatal("expected failed suite")
	}
	accept(a, b, 409)
	after, _ := catalogs.Pin(ctx)
	if after.ID != active.ID {
		t.Fatal("failed suite activated")
	}
	call("editor2", "PUT", "/admin/pull-requests/"+failure, map[string]any{"expected_revision": a["revision"], "title": " чужая правка", "description": "", "graph": broken}, 403)
	call("admin", "POST", "/admin/pull-requests/"+failure+"/comments", map[string]string{"message": "Нужны обязательные правила"}, 201)
	call("admin", "POST", "/admin/pull-requests/"+failure+"/reject", map[string]any{"expected_revision": a["revision"], "message": "Обязательные заявки не проходят"}, 200)
	if get(failure)["pull_request"].(map[string]any)["status"] != "rejected" {
		t.Fatal("not rejected")
	}
}
