package catalogpg

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func sourceTestStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("CATALOG_TEST_DSN")
	if dsn == "" {
		t.Skip("set CATALOG_TEST_DSN for source transaction tests")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	identifier := make([]byte, 8)
	if _, err := rand.Read(identifier); err != nil {
		t.Fatal(err)
	}
	schema := "test_source_" + hex.EncodeToString(identifier)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	s := New(pool)
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE availability_revision(singleton boolean PRIMARY KEY, revision bigint NOT NULL);INSERT INTO availability_revision VALUES(true,0)`); err != nil {
		t.Fatal(err)
	}
	return s
}

func freezeSource(t *testing.T, s *Store, id string) FrozenSnapshot {
	t.Helper()
	draft, err := s.CreateDraft(context.Background(), id, []byte(`{"format_version":1}`))
	if err != nil {
		t.Fatal(err)
	}
	return FrozenSnapshot{ID: id, JSON: draft.GraphJSON, ExpectedProjectionSHA256: digest("tuples"), ExpectedModelSHA256: digest("model"), Source: &PreparedSource{DraftID: id, DraftRevision: 1}}
}

func TestFreezeSourceIsAtomicAndSurvivesPreparationFailure(t *testing.T) {
	s := sourceTestStore(t)
	ctx := context.Background()
	snapshot := freezeSource(t, s, "v1")
	// Failure at the source insert must roll back the snapshot as well.
	_, err := s.pool.Exec(ctx, `CREATE FUNCTION reject_source() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'injected source failure';END$$;
		CREATE TRIGGER reject_source BEFORE INSERT ON prepared_draft_sources FOR EACH ROW EXECUTE FUNCTION reject_source()`)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Freeze(ctx, snapshot); err == nil {
		t.Fatal("injected failure ignored")
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM catalog_versions WHERE id='v1'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial snapshot remained: %d %v", count, err)
	}
	if _, err := s.pool.Exec(ctx, `DROP TRIGGER reject_source ON prepared_draft_sources`); err != nil {
		t.Fatal(err)
	}
	if err := s.Freeze(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkPrepared(ctx, "v1", "store", "model", testVerifier{err: errors.New("OpenFGA down")}); err == nil {
		t.Fatal("failed projection prepared")
	}
	source, err := s.ReadPreparedSource(ctx, "v1")
	if err != nil || source == nil || source.DraftRevision != 1 {
		t.Fatalf("source lost after failure: %+v %v", source, err)
	}
	if _, err := s.Prepared(ctx, "v1"); !errors.Is(err, ErrVersionNotPrepared) {
		t.Fatal("incomplete preparation became readable")
	}
	if _, err := s.UpdateDraft(ctx, "v1", 1, []byte(`{"format_version":1,"people":[{"id":"p","name":"Person"}]}`)); err != nil {
		t.Fatal(err)
	}
	snapshot.ID = "v2"
	if err := s.Freeze(ctx, snapshot); !errors.Is(err, ErrDraftChanged) {
		t.Fatalf("stale freeze accepted: %v", err)
	}
}

func sourceReview(t *testing.T, s *Store, snapshot FrozenSnapshot) Review {
	t.Helper()
	ctx := context.Background()
	if err := s.Freeze(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkPrepared(ctx, snapshot.ID, "store", "model", testVerifier{hash: snapshot.ExpectedProjectionSHA256, model: snapshot.ExpectedModelSHA256, count: 0}); err != nil {
		t.Fatal(err)
	}
	v, err := s.Prepared(ctx, snapshot.ID)
	if err != nil {
		t.Fatal(err)
	}
	r := Review{ID: "review-" + snapshot.ID, CandidateVersionID: snapshot.ID, CandidateSnapshotSHA256: v.SnapshotSHA256, SuiteSHA256: digest("suite"), AvailabilityDate: "2026-10-05", EvaluatedAt: time.Now(), ResultJSON: []byte(`[]`), ResultSHA256: digest("[]"), Passed: true}
	if err := s.SaveReview(ctx, r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestReviewedActivationLocksSourceUntilCommit(t *testing.T) {
	s := sourceTestStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r := sourceReview(t, s, freezeSource(t, s, "v1"))
	random := make([]byte, 4)
	rand.Read(random)
	key := int64(binary.BigEndian.Uint32(random) & 0x7fffffff)
	blocker, err := s.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Release()
	if _, err := blocker.Exec(ctx, `SELECT pg_advisory_lock($1)`, key); err != nil {
		t.Fatal(err)
	}
	defer blocker.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, key)
	// Pause activation after source validation, immediately before pointer write.
	_, err = s.pool.Exec(ctx, fmt.Sprintf(`CREATE FUNCTION pause_activation() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN PERFORM pg_advisory_xact_lock(%d);RETURN NEW;END$$;
		CREATE TRIGGER pause_activation BEFORE UPDATE ON active_catalog_version FOR EACH ROW EXECUTE FUNCTION pause_activation()`, key))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.ActivateReviewed(ctx, r.ID, r.ResultSHA256, r.SuiteSHA256, r.AvailabilityDate) }()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE locktype='advisory' AND objid=$1::oid AND NOT granted)`, key).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("activation did not reach pointer update")
		}
	}
	editCtx, editCancel := context.WithTimeout(ctx, 40*time.Millisecond)
	_, editErr := s.UpdateDraft(editCtx, "v1", 1, []byte(`{"format_version":1,"people":[{"id":"p","name":"Person"}]}`))
	editCancel()
	if !errors.Is(editErr, context.DeadlineExceeded) {
		t.Fatalf("draft edited between source check and commit: %v", editErr)
	}
	if _, err := blocker.Exec(ctx, `SELECT pg_advisory_unlock($1)`, key); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateDraft(ctx, "v1", 1, []byte(`{"format_version":1,"people":[{"id":"p","name":"Person"}]}`)); err != nil {
		t.Fatalf("post-commit edit blocked: %v", err)
	}
}

func TestUnknownOrMissingOriginCannotBePublished(t *testing.T) {
	s := sourceTestStore(t)
	ctx := context.Background()
	r := sourceReview(t, s, freezeSource(t, s, "v1"))
	if _, err := s.pool.Exec(ctx, `DELETE FROM prepared_draft_sources WHERE version_id='v1'`); err != nil {
		t.Fatal(err)
	}
	if err := s.ActivateReviewed(ctx, r.ID, r.ResultSHA256, r.SuiteSHA256, r.AvailabilityDate); !errors.Is(err, ErrUnknownOrigin) {
		t.Fatalf("missing draft source accepted: %v", err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE catalog_versions SET source_kind='legacy' WHERE id='v1'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Activate(ctx, "", "v1"); !errors.Is(err, ErrUnknownOrigin) {
		t.Fatalf("unknown origin accepted: %v", err)
	}
}

func TestOriginMigrationPreservesActiveVersionAndKnownSources(t *testing.T) {
	s := sourceTestStore(t)
	ctx := context.Background()
	snapshot := FrozenSnapshot{ID: "old-snapshot", JSON: []byte(`{"format_version":1}`), ExpectedProjectionSHA256: digest("tuples"), ExpectedModelSHA256: digest("model")}
	if err := s.Freeze(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkPrepared(ctx, snapshot.ID, "store", "model", testVerifier{hash: digest("tuples"), model: digest("model")}); err != nil {
		t.Fatal(err)
	}
	if err := s.Activate(ctx, "", snapshot.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Freeze(ctx, freezeSource(t, s, "known-draft")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `ALTER TABLE catalog_versions DROP COLUMN source_kind;DELETE FROM catalog_schema_migrations WHERE name='0007_snapshot_origin.sql'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := s.Pin(ctx)
	if err != nil || v.ID != snapshot.ID {
		t.Fatalf("migration changed active version: %+v %v", v, err)
	}
	var origin string
	if err := s.pool.QueryRow(ctx, `SELECT source_kind FROM catalog_versions WHERE id='known-draft'`).Scan(&origin); err != nil || origin != "draft" {
		t.Fatalf("known source not migrated: %s %v", origin, err)
	}
	if err := s.Activate(ctx, snapshot.ID, snapshot.ID); !errors.Is(err, ErrUnknownOrigin) {
		t.Fatalf("legacy snapshot republished: %v", err)
	}
}
