package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/publication"
	"approvalrouter/internal/rebac/openfga"
	"approvalrouter/internal/review"
	"approvalrouter/internal/route"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func integrationFixture(t *testing.T) (*Service, func(string, string, any, string, string) (int, map[string]any, http.Header)) {
	t.Helper()
	dsn := os.Getenv("CATALOG_TEST_DSN")
	url := os.Getenv("OPENFGA_TEST_URL")
	if dsn == "" || url == "" {
		t.Skip("set CATALOG_TEST_DSN and OPENFGA_TEST_URL for persisted integration tests")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := newID("integration_test_")
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.MaxConns = 12
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close(); _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); admin.Close() })
	store := catalogpg.New(pool)
	if err = store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	absences := availability.NewPGStore(pool)
	if err = absences.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	fga := openfga.Client{BaseURL: url, HTTP: &http.Client{Timeout: 5 * time.Second}}
	evaluator, err := pbac.NewEvaluator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	source := testSource()
	hash := sha256.Sum256([]byte("test-token"))
	source.TokenSHA256 = hex.EncodeToString(hash[:])
	foreign := source
	foreign.ID = "foreign"
	hash = sha256.Sum256([]byte("foreign-token"))
	foreign.TokenSHA256 = hex.EncodeToString(hash[:])
	svc := &Service{Config: Config{CatalogOnly: true, Sources: []Source{source, foreign}}, Store: Store{Pool: pool, Catalog: store}, Preparation: publication.Service{Catalog: store, OpenFGA: fga, Projector: publication.GraphProjector}, Review: review.Service{Catalog: store, Availability: absences, OpenFGA: fga, BusinessZone: time.UTC, Calculator: route.Calculator{PBAC: evaluator, Relations: openfga.NewVersionedRelations(fga), Graphs: openfga.NewGraphCache()}}, Wake: make(chan struct{}, 1)}
	server := httptest.NewServer(HTTP{Service: svc}.Handler())
	t.Cleanup(server.Close)
	request := func(method, path string, payload any, key, etag string) (int, map[string]any, http.Header) {
		t.Helper()
		var body io.Reader
		if payload != nil {
			body = bytes.NewReader(raw(payload))
		}
		req, err := http.NewRequest(method, server.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		if etag != "" {
			req.Header.Set("If-Match", etag)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var value map[string]any
		if err = json.NewDecoder(resp.Body).Decode(&value); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, value, resp.Header
	}
	return svc, request
}
func mustStep(t *testing.T, s *Service) {
	t.Helper()
	worked, err := s.step(context.Background())
	if err != nil || !worked {
		t.Fatalf("worker step: %t %v", worked, err)
	}
}
func opID(t *testing.T, code int, value map[string]any) string {
	t.Helper()
	if code != 202 {
		t.Fatalf("expected acceptance, got %d %#v", code, value)
	}
	id, _ := value["operation_id"].(string)
	if id == "" {
		t.Fatal("missing operation id")
	}
	return id
}

func TestPersistedHTTPWorkflowFromEmptyGraph(t *testing.T) {
	svc, request := integrationFixture(t)
	ctx := context.Background()
	code, view, _ := request("GET", "/api/v1/resources", nil, "", "")
	if code != 200 || len(view["items"].([]any)) != 0 {
		t.Fatal(view)
	}
	code, receipt, _ := request("POST", "/api/v1/batches", initialBatch(), "first", "")
	id := opID(t, code, receipt)
	state, _ := svc.Store.State(ctx)
	if state.VersionID != "" || len(state.Graph.Resources) != 0 {
		t.Fatal("receipt changed the graph")
	}
	// Simulate process death after moving a durable operation to processing.
	pending, err := svc.Store.Next(ctx)
	if err != nil || pending.Status != "processing" {
		t.Fatal(err)
	}
	resumed := *svc
	mustStep(t, &resumed)
	op, err := svc.Store.Operation(ctx, "cmdb", id)
	if err != nil || op.Status != "applied" {
		t.Fatalf("operation: %+v %v", op, err)
	}
	state, err = svc.Store.State(ctx)
	if err != nil || len(state.Graph.Resources) != 2 || len(state.Entities) != 3 {
		t.Fatalf("state: %+v %v", state, err)
	}
	child, _ := state.external("cmdb", "resource", "db-742")
	if child.Revision != 1 {
		t.Fatal("publication trigger did not set first revision", child)
	}
	code, replayed, _ := request("POST", "/api/v1/batches", initialBatch(), "first", "")
	if code != 200 || replayed["operation_id"] != id {
		t.Fatalf("replay: %d %+v", code, replayed)
	}
	different := initialBatch()
	different.ClientRequestID = "changed"
	code, conflict, _ := request("POST", "/api/v1/batches", different, "first", "")
	if code != 409 || conflict["code"] != "IDEMPOTENCY_CONFLICT" {
		t.Fatal(conflict)
	}
	code, doc, headers := request("GET", "/api/v1/resources/"+child.ID, nil, "", "")
	if code != 200 || headers.Get("ETag") != "\"1\"" || doc["external_id"] != "db-742" {
		t.Fatal(code, doc, headers)
	}
	// Two accepted writers at one revision: one is applied, the other fails.
	code, a, _ := request("PATCH", "/api/v1/resources/"+child.ID, map[string]any{"name": "First"}, "first-update", "\"1\"")
	aID := opID(t, code, a)
	code, b, _ := request("PATCH", "/api/v1/resources/"+child.ID, map[string]any{"name": "Second"}, "second-update", "\"1\"")
	bID := opID(t, code, b)
	mustStep(t, svc)
	mustStep(t, svc)
	first, _ := svc.Store.Operation(ctx, "cmdb", aID)
	second, _ := svc.Store.Operation(ctx, "cmdb", bID)
	if first.Status != "applied" || second.Status != "failed" || second.Error.Code != "REVISION_CONFLICT" {
		t.Fatalf("race: %+v %+v", first, second)
	}
	if published, err := svc.Store.Catalog.PublishedVersion(ctx, op.Result.CatalogVersion); err != nil || !published {
		t.Fatal("past API publication lost its published status", err)
	}
	if shared, err := svc.Store.Catalog.SharedVersion(ctx, op.Result.CatalogVersion); err != nil || !shared {
		t.Fatal("past API publication became private", err)
	}
	state, _ = svc.Store.State(ctx)
	child, _ = state.entity("resource", child.ID)
	if child.Revision != 2 {
		t.Fatal(child)
	}
	rootForRelation, _ := state.external("cmdb", "resource", "root")
	relation := map[string]any{"external_id": "root-uses-child", "type": "uses", "from": Reference{ID: rootForRelation.ID}, "to": Reference{ID: child.ID}}
	code, relationReceipt, _ := request("POST", "/api/v1/relations", relation, "create-relation", "")
	relationOpID := opID(t, code, relationReceipt)
	mustStep(t, svc)
	relationOp, _ := svc.Store.Operation(ctx, "cmdb", relationOpID)
	if relationOp.Status != "applied" {
		t.Fatal(relationOp)
	}
	relationID := relationOp.Result.Entities[0].ID
	code, _, _ = request("GET", "/api/v1/relations/"+relationID, nil, "", "")
	if code != 200 {
		t.Fatal(code)
	}
	code, relationDelete, _ := request("DELETE", "/api/v1/relations/"+relationID, nil, "delete-relation", "\"1\"")
	relationDeleteID := opID(t, code, relationDelete)
	mustStep(t, svc)
	relationOp, _ = svc.Store.Operation(ctx, "cmdb", relationDeleteID)
	if relationOp.Status != "applied" {
		t.Fatal(relationOp)
	}
	code, _, _ = request("GET", "/api/v1/operations/not-mine", nil, "", "")
	if code != 404 {
		t.Fatal(code)
	}
	if _, err = svc.Store.Operation(ctx, "foreign", id); err == nil {
		t.Fatal("operation exposed to another source")
	}
	root, _ := state.external("cmdb", "resource", "root")
	code, dependency, _ := request("DELETE", "/api/v1/resources/"+root.ID, nil, "delete-root", "\"1\"")
	if code != 409 || dependency["code"] != "DEPENDENCIES_EXIST" {
		t.Fatal(code, dependency)
	}
	// An atomic package can delete child and parent, regardless of input order.
	deletion := Batch{ClientRequestID: "delete-both", Items: []Item{{ItemID: "root", Kind: "resource", Action: "delete", ID: root.ID, ExpectedRevision: 1}, {ItemID: "child", Kind: "resource", Action: "delete", ID: child.ID, ExpectedRevision: 2}}}
	code, d, _ := request("POST", "/api/v1/batches", deletion, "delete-both", "")
	dID := opID(t, code, d)
	mustStep(t, svc)
	deleted, _ := svc.Store.Operation(ctx, "cmdb", dID)
	if deleted.Status != "applied" {
		t.Fatal(deleted)
	}
	code, _, _ = request("GET", "/api/v1/resources/"+child.ID, nil, "", "")
	if code != 410 {
		t.Fatal(code)
	}
	state, _ = svc.Store.State(ctx)
	if len(state.Graph.Resources) != 0 {
		t.Fatal("deletion was not published")
	}
}

func TestQueuedChangeRechecksRevokedRights(t *testing.T) {
	svc, request := integrationFixture(t)
	ctx := context.Background()
	code, v, _ := request("POST", "/api/v1/batches", initialBatch(), "initial", "")
	_ = opID(t, code, v)
	mustStep(t, svc)
	before, _ := svc.Store.State(ctx)
	child, _ := before.external("cmdb", "resource", "db-742")
	code, v, _ = request("PATCH", "/api/v1/resources/"+child.ID, map[string]string{"name": "Should not apply"}, "queued", "\"1\"")
	id := opID(t, code, v)
	config := map[string]any{"enabled": true, "chiefs": []string{"admin"}, "areas": []any{}, "grants": []any{}, "owners": map[string]any{}, "category_access": []any{}}
	if _, err := svc.Store.Pool.Exec(ctx, `UPDATE cabinet_responsibility SET revision=revision+1,config_json=$1 WHERE singleton=true`, raw(config)); err != nil {
		t.Fatal(err)
	}
	mustStep(t, svc)
	op, _ := svc.Store.Operation(ctx, "cmdb", id)
	if op.Status != "failed" || op.Error.Code != "FORBIDDEN" {
		t.Fatal(op)
	}
	after, _ := svc.Store.State(ctx)
	if before.VersionID != after.VersionID {
		t.Fatal("revoked rights did not stop publication")
	}
}

func TestConcurrentAcceptanceAndWorkerElection(t *testing.T) {
	svc, _ := integrationFixture(t)
	ctx := context.Background()
	source := svc.Config.Sources[0]
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			op, _, err := svc.Store.Accept(ctx, source, "POST /api/v1/batches", "same", initialBatch())
			if err != nil {
				errs <- err
			} else {
				ids <- op.ID
			}
		}()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	unique := map[string]bool{}
	for id := range ids {
		unique[id] = true
	}
	if len(unique) != 1 {
		t.Fatal(unique)
	}
	conn, ok, err := svc.Store.WorkerLock(ctx)
	if err != nil || !ok {
		t.Fatal(err)
	}
	other, ok, err := svc.Store.WorkerLock(ctx)
	if err != nil || ok || other != nil {
		t.Fatal("two workers elected", err)
	}
	releaseWorker(conn)
	mustStep(t, svc)
	state, _ := svc.Store.State(ctx)
	if len(state.Entities) != 3 {
		t.Fatal("duplicate registry records")
	}
}

func TestCabinetPublicationChangesIntegrationRevision(t *testing.T) {
	svc, request := integrationFixture(t)
	ctx := context.Background()
	code, v, _ := request("POST", "/api/v1/batches", initialBatch(), "initial", "")
	_ = opID(t, code, v)
	mustStep(t, svc)
	before, _ := svc.Store.State(ctx)
	child, _ := before.external("cmdb", "resource", "db-742")
	changed := before.Graph
	for i := range changed.Resources {
		if changed.Resources[i].ID == child.ID {
			changed.Resources[i].Name = "Human edit"
		}
	}
	candidate, err := svc.Preparation.Prepare(ctx, newID("human_"), raw(changed))
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Store.Catalog.Activate(ctx, before.VersionID, candidate.ID); err != nil {
		t.Fatal(err)
	}
	state, _ := svc.Store.State(ctx)
	newChild, _ := state.entity("resource", child.ID)
	if newChild.Revision != 2 {
		t.Fatal("human publication did not advance ETag", newChild)
	}
	code, failure, _ := request("PATCH", "/api/v1/resources/"+child.ID, map[string]string{"name": "Stale edit"}, "stale", "\"1\"")
	if code != 412 || failure["code"] != "REVISION_CONFLICT" {
		t.Fatal(code, failure)
	}
}

func TestMandatorySuiteStillGatesAutomaticPublication(t *testing.T) {
	svc, request := integrationFixture(t)
	ctx := context.Background()
	svc.Config.CatalogOnly = false
	graphBytes, err := os.ReadFile("../../examples/demo/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	checkBytes, err := os.ReadFile("../../examples/demo/checks.json")
	if err != nil {
		t.Fatal(err)
	}
	svc.Review.Suite, err = review.ParseSuite(checkBytes)
	if err != nil {
		t.Fatal(err)
	}
	base, err := svc.Preparation.Prepare(ctx, newID("baseline_"), graphBytes)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Store.Catalog.Activate(ctx, "", base.ID); err != nil {
		t.Fatal(err)
	}
	// Unrelated category: the original mandatory suite must pass unchanged.
	create := map[string]any{"external_id": "additional", "name": "Additional", "access_types": []Named{{ID: "read", Name: "Read"}}, "attribute_definitions": []AttributeDefinition{}}
	code, receipt, _ := request("POST", "/api/v1/categories", create, "additional", "")
	id := opID(t, code, receipt)
	mustStep(t, svc)
	op, _ := svc.Store.Operation(ctx, "cmdb", id)
	if op.Status != "applied" || op.Result.CheckMode != "mandatory_suite" {
		t.Fatalf("mandatory success: %+v", op)
	}
	// Bind an existing fixture resource as an administrator would during onboarding.
	target := svc.Review.Suite.Checks[0].Request.ResourceID
	_, err = svc.Store.Pool.Exec(ctx, `INSERT INTO integration_entities(kind,id,source_id,external_id,revision) VALUES('resource',$1,'cmdb','bound-resource',1)`, target)
	if err != nil {
		t.Fatal(err)
	}
	svc.Config.Sources[0].AllowedRootIDs = []string{target}
	before, _ := svc.Store.State(ctx)
	code, receipt, _ = request("PATCH", "/api/v1/resources/"+target, map[string]bool{"requestable": false}, "break-mandatory", "\"1\"")
	id = opID(t, code, receipt)
	mustStep(t, svc)
	op, _ = svc.Store.Operation(ctx, "cmdb", id)
	if op.Status != "failed" || op.Error.Code != "MANDATORY_CHECKS_FAILED" {
		t.Fatalf("mandatory failure: %+v", op)
	}
	after, _ := svc.Store.State(ctx)
	if after.VersionID != before.VersionID {
		t.Fatal("failed suite changed active version")
	}
	// Explicit catalog-only mode is also unable to bypass an existing routed graph.
	svc.Config.CatalogOnly = true
	code, receipt, _ = request("PATCH", "/api/v1/resources/"+target, map[string]string{"name": "Try bypass"}, "try-bypass", "\"1\"")
	id = opID(t, code, receipt)
	mustStep(t, svc)
	op, _ = svc.Store.Operation(ctx, "cmdb", id)
	if op.Status != "failed" || op.Error.Code != "ROUTING_CONFIGURATION_PRESENT" {
		t.Fatal(op)
	}
}

func TestAtomicCommitRollsBackRegistryAndStatus(t *testing.T) {
	svc, _ := integrationFixture(t)
	ctx := context.Background()
	source := svc.Config.Sources[0]
	op, _, err := svc.Store.Accept(ctx, source, "POST /api/v1/batches", "rollback", initialBatch())
	if err != nil {
		t.Fatal(err)
	}
	op, err = svc.Store.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state, _ := svc.Store.State(ctx)
	plan, err := Build(state, source, op.Request)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := svc.Preparation.Prepare(ctx, newID("rollback_"), raw(plan.Graph))
	if err != nil {
		t.Fatal(err)
	}
	save := svc.Store.SaveApplied(ctx, op, state, plan, Result{CatalogVersion: candidate.ID, CheckMode: "catalog_only", Entities: plan.Results})
	err = svc.Store.Catalog.ActivateIntegrationCatalogOnly(ctx, "", candidate.ID, func(tx pgx.Tx) error {
		if err := save(tx); err != nil {
			return err
		}
		return fmt.Errorf("injected commit failure")
	})
	if err == nil {
		t.Fatal("expected rollback")
	}
	after, _ := svc.Store.State(ctx)
	if after.VersionID != "" || len(after.Entities) != 0 {
		t.Fatal("partial registry or active graph committed")
	}
	stored, _ := svc.Store.Operation(ctx, "cmdb", op.ID)
	if stored.Status != "processing" {
		t.Fatal("status committed without graph")
	}
}
