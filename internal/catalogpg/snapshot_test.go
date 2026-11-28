package catalogpg

import (
	"context"
	"errors"
	"testing"

	"approvalrouter/internal/cache"
)

func TestSnapshotDoesNotExposeMutableStorage(t *testing.T) {
	v := Version{ID: "original", SnapshotJSON: []byte(`{"x":1}`), OpenFGAStoreID: "original-store"}
	s := Snapshot{version: &v}
	copy := s.Version()
	copy.ID = "changed"
	copy.OpenFGAStoreID = "changed-store"
	copy.SnapshotJSON[0] = 'x'
	if s.Metadata().SnapshotJSON != nil || s.Metadata().ID != "original" || s.Metadata().OpenFGAStoreID != "original-store" || string(s.Version().SnapshotJSON) != `{"x":1}` {
		t.Fatal("immutable handle corrupted")
	}
	if (Snapshot{}).Size() != 0 || (Snapshot{}).Metadata().ID != "" {
		t.Fatal("zero snapshot is not empty")
	}
}

func TestColdSnapshotRejectsCorruptDatabaseBytes(t *testing.T) {
	s := sourceTestStore(t)
	ctx := context.Background()
	frozen := freezeSource(t, s, "v1")
	if err := s.Freeze(ctx, frozen); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkPrepared(ctx, "v1", "store", "model", testVerifier{hash: frozen.ExpectedProjectionSHA256, model: frozen.ExpectedModelSHA256}); err != nil {
		t.Fatal(err)
	}
	if err := s.Activate(ctx, "", "v1"); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.PinSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate storage corruption only in the private schema owned by this test.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, sql := range []string{`ALTER TABLE catalog_versions DISABLE TRIGGER immutable_catalog_snapshot`, `UPDATE catalog_versions SET snapshot_json='{}'::bytea WHERE id='v1'`, `ALTER TABLE catalog_versions ENABLE TRIGGER immutable_catalog_snapshot`} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	s.snapshots = cache.New[versionKey, Snapshot](4, 32<<20)
	if _, err := s.PinSnapshot(ctx); !errors.Is(err, ErrInvalidSnapshot) {
		t.Fatal("cold bytes trusted without checking", err)
	}
	if string(snapshot.Version().SnapshotJSON) == "{}" {
		t.Fatal("old immutable handle changed")
	}
}
