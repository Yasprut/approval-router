package catalogpg

import (
	"bytes"
	"context"
	"testing"
)

func TestPinCacheSnapshotProtectionAndSwitch(t *testing.T) {
	s := sourceTestStore(t)
	ctx := context.Background()
	prepare := func(id string) {
		snapshot := freezeSource(t, s, id)
		if err := s.Freeze(ctx, snapshot); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkPrepared(ctx, id, "store-"+id, "model-"+id, testVerifier{hash: snapshot.ExpectedProjectionSHA256, model: snapshot.ExpectedModelSHA256}); err != nil {
			t.Fatal(err)
		}
	}
	prepare("v1")
	prepare("v2")
	if err := s.Activate(ctx, "", "v1"); err != nil {
		t.Fatal(err)
	}
	old, err := s.Pin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	old.SnapshotJSON[0] = 'x'
	warm, err := s.Pin(ctx)
	if err != nil || warm.SnapshotJSON[0] != '{' {
		t.Fatal("caller mutated cache", err)
	}
	for _, sql := range []string{`UPDATE catalog_versions SET snapshot_json='{}'::bytea WHERE id='v1'`, `UPDATE catalog_versions SET openfga_store_id='other' WHERE id='v1'`, `UPDATE catalog_versions SET expected_relationship_count=1 WHERE id='v1'`} {
		if _, err := s.pool.Exec(ctx, sql); err == nil {
			t.Fatal("immutable data changed", sql)
		}
	}
	if err := s.Activate(ctx, "v1", "v2"); err != nil {
		t.Fatal(err)
	}
	next, err := s.Pin(ctx)
	if err != nil || next.ID != "v2" || next.OpenFGAStoreID != "store-v2" || !bytes.Equal(next.SnapshotJSON, warm.SnapshotJSON) {
		t.Fatal(next, err)
	}
	if warm.ID != "v1" || warm.OpenFGAStoreID != "store-v1" {
		t.Fatal("old pin changed")
	}
}
