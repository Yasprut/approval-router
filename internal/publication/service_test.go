package publication

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"

	domaincatalog "approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/rebac/openfga"
	"github.com/jackc/pgx/v5/pgxpool"
)

const testModel = `{"schema_version":"1.1","type_definitions":[{"type":"user"},{"type":"resource","relations":{"owner":{"this":{}}},"metadata":{"relations":{"owner":{"directly_related_user_types":[{"type":"user"}]}}}}]}`

func TestPublishRequiresValidator(t *testing.T) {
	if err := (Service{}).Publish(context.Background(), "", "v1"); !errors.Is(err, ErrValidatorRequired) {
		t.Fatalf("publish without route validator: %v", err)
	}
}

func TestGraphProjectorRejectsBrokenCatalog(t *testing.T) {
	if _, err := GraphProjector([]byte(`{"format_version":1,"resources":[{"id":"missing","category_id":"unknown"}]}`)); err == nil {
		t.Fatal("broken graph projected")
	}
}

func TestPublicationWithPostgresAndOpenFGA(t *testing.T) {
	dsn := os.Getenv("CATALOG_TEST_DSN")
	baseURL := os.Getenv("OPENFGA_TEST_URL")
	if dsn == "" || baseURL == "" {
		t.Skip("set CATALOG_TEST_DSN and OPENFGA_TEST_URL for the publication integration test")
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
	schemaName := "test_" + hex.EncodeToString(random)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+schemaName+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}
	}()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schemaName
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	catalog := catalogpg.New(pool)
	if err := catalog.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	client := openfga.Client{BaseURL: baseURL}
	service := Service{
		Catalog: catalog, OpenFGA: client,
		Projector: func(snapshot []byte) (openfga.Projection, error) {
			// This technical fixture is deliberately smaller than the future domain catalog.
			var source struct {
				Tuples []openfga.Tuple `json:"tuples"`
			}
			if err := json.Unmarshal(snapshot, &source); err != nil {
				return openfga.Projection{}, err
			}
			return openfga.Projection{Name: "publication-integration-test", Model: json.RawMessage(testModel), Tuples: source.Tuples}, nil
		},
	}
	firstJSON := []byte(`{"tuples":[{"user":"user:alice","relation":"owner","object":"resource:one"}],"resources":["one"]}`)
	first, err := service.Prepare(ctx, "v1", firstJSON)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != "v1" || first.OpenFGAStoreID == "" || first.ExpectedRelationshipCount != 1 {
		t.Fatalf("first draft: %+v", first)
	}
	if _, err := catalog.Pin(ctx); !errors.Is(err, catalogpg.ErrNoActiveVersion) {
		t.Fatalf("prepare changed active version: %v", err)
	}
	service.Validator = func(context.Context, catalogpg.Version) error { return errors.New("expected route changed") }
	if err := service.Publish(ctx, "", "v1"); err == nil {
		t.Fatal("rejected route check allowed publication")
	}
	if _, err := catalog.Pin(ctx); !errors.Is(err, catalogpg.ErrNoActiveVersion) {
		t.Fatalf("rejected check changed active version: %v", err)
	}
	service.Validator = func(ctx context.Context, candidate catalogpg.Version) error {
		actual, err := client.ReadAll(ctx, candidate.OpenFGAStoreID)
		if err != nil {
			return err
		}
		if len(actual) != candidate.ExpectedRelationshipCount {
			return fmt.Errorf("candidate has %d tuples", len(actual))
		}
		return nil
	}
	if err := service.Publish(ctx, "", "v1"); err != nil {
		t.Fatal(err)
	}
	pinnedFirst, err := catalog.Pin(ctx)
	if err != nil || pinnedFirst.ID != "v1" {
		t.Fatalf("pinned first: %+v, %v", pinnedFirst, err)
	}
	secondJSON := []byte(`{"tuples":[{"user":"user:bob","relation":"owner","object":"resource:one"}],"resources":["one"]}`)
	second, err := service.Prepare(ctx, "v2", secondJSON)
	if err != nil {
		t.Fatal(err)
	}
	stillFirst, err := catalog.Pin(ctx)
	if err != nil || stillFirst.ID != "v1" {
		t.Fatalf("draft affected active version: %+v, %v", stillFirst, err)
	}
	if err := service.Publish(ctx, "v1", "v2"); err != nil {
		t.Fatal(err)
	}
	pinnedSecond, err := catalog.Pin(ctx)
	if err != nil || pinnedSecond.ID != "v2" || pinnedSecond.OpenFGAStoreID != second.OpenFGAStoreID {
		t.Fatalf("pinned second: %+v, %v", pinnedSecond, err)
	}
	if pinnedFirst.OpenFGAStoreID == pinnedSecond.OpenFGAStoreID {
		t.Fatal("two versions share one OpenFGA store")
	}
	oldTuples, err := client.ReadAll(ctx, pinnedFirst.OpenFGAStoreID)
	if err != nil || len(oldTuples) != 1 || oldTuples[0].User != "user:alice" {
		t.Fatalf("old snapshot unavailable: %+v, %v", oldTuples, err)
	}
	newTuples, err := client.ReadAll(ctx, pinnedSecond.OpenFGAStoreID)
	if err != nil || len(newTuples) != 1 || newTuples[0].User != "user:bob" {
		t.Fatalf("new snapshot unavailable: %+v, %v", newTuples, err)
	}

	// The typed path starts from a saved, reviewed graph draft rather than
	// hand-written tuples. Preparing it leaves the active pointer on v2.
	graphJSON, err := json.Marshal(domaincatalog.Graph{FormatVersion: domaincatalog.GraphFormatVersion,
		Categories:  []domaincatalog.Category{{ID: "database", Name: "База данных"}},
		Resources:   []domaincatalog.Resource{{ID: "pg143", Name: "PostgreSQL 143", CategoryID: "database"}},
		People:      []domaincatalog.Named{{ID: "anna", Name: "Анна"}},
		Roles:       []domaincatalog.Named{{ID: "owner", Name: "Владелец"}},
		Assignments: []domaincatalog.Assignment{{ID: "a1", ResourceID: "pg143", RoleID: "owner", SubjectKind: "person", SubjectID: "anna"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := catalog.CreateDraft(ctx, "operator-draft", graphJSON)
	if err != nil {
		t.Fatal(err)
	}
	typedService := Service{Catalog: catalog, OpenFGA: client, Projector: GraphProjector}
	if _, err := typedService.PrepareDraft(ctx, "v3", draft.ID, 2); !errors.Is(err, catalogpg.ErrDraftChanged) {
		t.Fatalf("stale draft revision prepared: %v", err)
	}
	third, err := typedService.PrepareDraft(ctx, "v3", draft.ID, draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	pinnedGraph, err := openfga.NewPinnedGraph(third)
	if err != nil {
		t.Fatal(err)
	}
	candidates, err := client.Candidates(ctx, pinnedGraph, "pg143", "owner")
	if err != nil || len(candidates) != 1 || candidates[0] != "anna" {
		t.Fatalf("typed draft candidates = %v, %v", candidates, err)
	}
	stillSecond, err := catalog.Pin(ctx)
	if err != nil || stillSecond.ID != "v2" {
		t.Fatalf("prepared draft changed active version: %+v, %v", stillSecond, err)
	}
	// Policy data and the relationship projection are prepared from the same
	// frozen draft. PBAC reads the returned version, not a mutable OPA data path.
	policyJSON, err := os.ReadFile("../pbac/testdata/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	policyDraft, err := catalog.CreateDraft(ctx, "policy-draft", policyJSON)
	if err != nil {
		t.Fatal(err)
	}
	policyVersion, err := typedService.PrepareDraft(ctx, "v4", policyDraft.ID, policyDraft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	evaluator, err := pbac.NewEvaluator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	decision, err := evaluator.Evaluate(ctx, policyVersion, pbac.Request{ResourceID: "pg143", Access: "modify_data", Purpose: "normal"})
	if err != nil || decision.VersionID != "v4" || decision.SelectedLayoutID != "it_modify" || len(decision.Requirements) != 3 {
		t.Fatalf("prepared policy decision = %+v, %v", decision, err)
	}
}
