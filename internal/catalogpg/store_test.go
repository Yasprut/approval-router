package catalogpg

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type testVerifier struct {
	hash  string
	count int
	model string
	err   error
}

func (v testVerifier) Verify(context.Context, string, string) (string, int, string, error) {
	return v.hash, v.count, v.model, v.err
}

func TestPublicationWithPostgres(t *testing.T) {
	dsn := os.Getenv("CATALOG_TEST_DSN")
	if dsn == "" {
		t.Skip("set CATALOG_TEST_DSN to run the PostgreSQL integration test")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	identifier := make([]byte, 8)
	if _, err := rand.Read(identifier); err != nil {
		t.Fatal(err)
	}
	schemaName := "test_" + hex.EncodeToString(identifier)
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
	store := New(pool)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("repeat migration: %v", err)
	}
	// A pre-model-digest database is upgraded without pretending its older
	// prepared versions have verified authorization models.
	if _, err := pool.Exec(ctx, `ALTER TABLE catalog_versions DROP CONSTRAINT expected_model_sha256_valid;
		ALTER TABLE catalog_versions DROP COLUMN expected_model_sha256;
		DELETE FROM catalog_schema_migrations WHERE name = '0004_model_digest.sql'`); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("upgrade model digest: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO catalog_versions
		(id, snapshot_json, snapshot_sha256, expected_projection_sha256,
		 expected_relationship_count, state, openfga_store_id, openfga_model_id)
		VALUES ('legacy-model', '{}'::bytea, repeat('0', 64), repeat('0', 64), 0,
			'prepared', 'store-legacy', 'model-legacy')`); err != nil {
		t.Fatal(err)
	}
	if err := store.Activate(ctx, "", "legacy-model"); !errors.Is(err, ErrVersionNotPrepared) {
		t.Fatalf("legacy model without digest activated: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM catalog_versions WHERE id = 'legacy-model'`); err != nil {
		t.Fatal(err)
	}
	// Recreate the old constraint to exercise an upgrade of an existing catalog.
	// It accepted NULL IDs on prepared rows because CHECK treats UNKNOWN as valid.
	if _, err := pool.Exec(ctx, `ALTER TABLE catalog_versions DROP CONSTRAINT prepared_has_projection;
		ALTER TABLE catalog_versions ADD CONSTRAINT prepared_has_projection CHECK (
			(state = 'frozen' AND openfga_store_id IS NULL AND openfga_model_id IS NULL)
			OR (state = 'prepared' AND openfga_store_id <> '' AND openfga_model_id <> '')
		);
		DELETE FROM catalog_schema_migrations WHERE name = '0002_prepared_projection.sql'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO catalog_versions
		(id, snapshot_json, snapshot_sha256, expected_projection_sha256,
		 expected_relationship_count, state)
		VALUES ('legacy-bad', '{}'::bytea, repeat('0', 64), repeat('0', 64), 0, 'prepared');
		UPDATE active_catalog_version SET version_id = 'legacy-bad' WHERE singleton = true`); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); !errors.Is(err, ErrLegacyPrepared) || !strings.Contains(err.Error(), "active=true") {
		t.Fatalf("legacy prepared row was not diagnosed: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE active_catalog_version SET version_id = NULL WHERE singleton = true;
		DELETE FROM catalog_versions WHERE id = 'legacy-bad'`); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("upgrade legacy constraint: %v", err)
	}
	for _, ids := range [][2]any{{nil, nil}, {"store-1", nil}, {nil, "model-1"}, {"", "model-1"}} {
		_, err := pool.Exec(ctx, `INSERT INTO catalog_versions
			(id, snapshot_json, snapshot_sha256, expected_projection_sha256,
			 expected_relationship_count, state, openfga_store_id, openfga_model_id)
			VALUES ($1, '{}'::bytea, repeat('0', 64), repeat('0', 64), 0, 'prepared', $2, $3)`,
			fmt.Sprintf("bad-%v-%v", ids[0], ids[1]), ids[0], ids[1])
		var databaseError *pgconn.PgError
		if !errors.As(err, &databaseError) || databaseError.Code != "23514" || databaseError.ConstraintName != "prepared_has_projection" {
			t.Fatalf("expected projection constraint violation for %v; got %v", ids, err)
		}
	}
	if _, err := store.Pin(ctx); !errors.Is(err, ErrNoActiveVersion) {
		t.Fatalf("pin before first publication: %v", err)
	}

	projectionHash := digest("relationship-tuple-set-v1")
	first := FrozenSnapshot{ID: "v1", JSON: []byte(` { "resources": ["pg143"] } `),
		ExpectedProjectionSHA256: projectionHash, ExpectedModelSHA256: digest("model-v1"), ExpectedRelationshipCount: 2}
	if err := store.Freeze(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := store.Freeze(ctx, first); !errors.Is(err, ErrDuplicateVersion) {
		t.Fatalf("duplicate version: %v", err)
	}
	if err := store.Activate(ctx, "", "v1"); !errors.Is(err, ErrVersionNotPrepared) {
		t.Fatalf("unprepared activation: %v", err)
	}
	if err := store.MarkPrepared(ctx, "v1", "store-1", "model-1", testVerifier{hash: projectionHash, count: 1, model: digest("model-v1")}); !errors.Is(err, ErrProjectionMismatch) {
		t.Fatalf("partial projection: %v", err)
	}
	if err := store.MarkPrepared(ctx, "v1", "store-1", "model-1", testVerifier{hash: projectionHash, count: 2, model: digest("other-model")}); !errors.Is(err, ErrProjectionMismatch) {
		t.Fatalf("wrong model: %v", err)
	}
	if _, err := store.Pin(ctx); !errors.Is(err, ErrNoActiveVersion) {
		t.Fatalf("failed preparation changed active pointer: %v", err)
	}
	if err := store.MarkPrepared(ctx, "v1", "store-1", "model-1", testVerifier{hash: projectionHash, count: 2, model: digest("model-v1")}); err != nil {
		t.Fatal(err)
	}
	if err := store.Activate(ctx, "", "v1"); err != nil {
		t.Fatal(err)
	}
	pinnedFirst, err := store.Pin(ctx)
	if err != nil || pinnedFirst.ID != "v1" || pinnedFirst.OpenFGAStoreID != "store-1" {
		t.Fatalf("pin first version = %+v, %v", pinnedFirst, err)
	}
	if string(pinnedFirst.SnapshotJSON) != `{"resources":["pg143"]}` {
		t.Fatalf("snapshot was not stored as compact immutable JSON: %s", pinnedFirst.SnapshotJSON)
	}

	for _, id := range []string{"v2", "v3"} {
		if err := store.Freeze(ctx, FrozenSnapshot{ID: id, JSON: []byte(fmt.Sprintf(`{"id":%q}`, id)),
			ExpectedProjectionSHA256: digest(id), ExpectedModelSHA256: digest("model-" + id), ExpectedRelationshipCount: 1}); err != nil {
			t.Fatal(err)
		}
		if err := store.MarkPrepared(ctx, id, "store-"+id, "model-"+id, testVerifier{hash: digest(id), count: 1, model: digest("model-" + id)}); err != nil {
			t.Fatal(err)
		}
	}
	var wait sync.WaitGroup
	errorsSeen := make(chan error, 2)
	for _, id := range []string{"v2", "v3"} {
		wait.Add(1)
		go func(id string) {
			defer wait.Done()
			errorsSeen <- store.Activate(ctx, "v1", id)
		}(id)
	}
	wait.Wait()
	close(errorsSeen)
	successes, stale := 0, 0
	for err := range errorsSeen {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrActiveChanged):
			stale++
		default:
			t.Fatalf("unexpected concurrent activation error: %v", err)
		}
	}
	if successes != 1 || stale != 1 {
		t.Fatalf("concurrent activation: successes=%d stale=%d", successes, stale)
	}
	activeAfterSwitch, err := store.Pin(ctx)
	if err != nil || (activeAfterSwitch.ID != "v2" && activeAfterSwitch.ID != "v3") {
		t.Fatalf("active after switch = %+v, %v", activeAfterSwitch, err)
	}
	if pinnedFirst.ID != "v1" || pinnedFirst.OpenFGAStoreID != "store-1" {
		t.Fatal("previously pinned version changed")
	}

	pool.Close()
	reopened, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	activeAfterRestart, err := New(reopened).Pin(ctx)
	if err != nil || activeAfterRestart.ID != activeAfterSwitch.ID {
		t.Fatalf("active version after reconnect = %+v, %v", activeAfterRestart, err)
	}
}

func TestFreezeRejectsInvalidSnapshot(t *testing.T) {
	if err := (&Store{}).Freeze(context.Background(), FrozenSnapshot{ID: "v", JSON: []byte(`{"a":1,"a":2}`), ExpectedProjectionSHA256: digest("empty"), ExpectedModelSHA256: digest("model")}); !errors.Is(err, ErrInvalidSnapshot) {
		t.Fatalf("duplicate snapshot key accepted: %v", err)
	}
	if validSHA256("short") {
		t.Fatal("short hash accepted")
	}
	if validSHA256("x" + digest("sample")[1:]) {
		t.Fatal("non-hex hash accepted")
	}
}

func digest(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:])
}
