package catalogpg

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"approvalrouter/internal/catalog"
	"github.com/jackc/pgx/v5/pgxpool"
)

func draftGraph(t *testing.T, resourceName string) []byte {
	t.Helper()
	encoded, err := json.Marshal(catalog.Graph{FormatVersion: catalog.GraphFormatVersion,
		Categories: []catalog.Category{{ID: "database", Name: "База данных",
			AccessTypes: []catalog.Named{{ID: "read", Name: "Чтение"}}}},
		Resources: []catalog.Resource{{ID: "pg143", Name: resourceName, CategoryID: "database", Requestable: true}},
		People:    []catalog.Named{{ID: "anna", Name: "Анна"}},
		Roles:     []catalog.Named{{ID: "owner", Name: "Владелец"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func TestDraftRevisionAndValidationWithPostgres(t *testing.T) {
	dsn := os.Getenv("CATALOG_TEST_DSN")
	if dsn == "" {
		t.Skip("set CATALOG_TEST_DSN to run PostgreSQL draft test")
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
			t.Errorf("drop test schema: %v", err)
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
	store := New(pool)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateDraft(ctx, "draft", []byte(`{"format_version":1,"resources":[{"id":"broken"}]}`)); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("broken graph accepted: %v", err)
	}
	initial, err := store.CreateDraft(ctx, "draft", draftGraph(t, "PostgreSQL 143"))
	if err != nil || initial.Revision != 1 {
		t.Fatalf("create draft = %+v, %v", initial, err)
	}
	if _, err := store.CreateDraft(ctx, "draft", draftGraph(t, "PostgreSQL 143")); !errors.Is(err, ErrDuplicateDraft) {
		t.Fatalf("duplicate draft: %v", err)
	}
	updated, err := store.UpdateDraft(ctx, "draft", 1, draftGraph(t, "PostgreSQL production"))
	if err != nil || updated.Revision != 2 {
		t.Fatalf("update draft = %+v, %v", updated, err)
	}
	if _, err := store.UpdateDraft(ctx, "draft", 1, draftGraph(t, "stale change")); !errors.Is(err, ErrDraftChanged) {
		t.Fatalf("stale editor overwrote draft: %v", err)
	}
	read, err := store.ReadDraft(ctx, "draft")
	if err != nil || read.Revision != 2 || string(read.GraphJSON) != string(updated.GraphJSON) {
		t.Fatalf("read draft = %+v, %v", read, err)
	}
	if _, err := store.Pin(ctx); !errors.Is(err, ErrNoActiveVersion) {
		t.Fatalf("editing draft changed published version: %v", err)
	}
	if _, err := store.UpdateDraft(ctx, "missing", 1, draftGraph(t, "x")); !errors.Is(err, ErrUnknownDraft) {
		t.Fatalf("unknown draft update: %v", err)
	}
}
