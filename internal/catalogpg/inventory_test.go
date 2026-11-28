package catalogpg

import (
	"context"
	"fmt"
	"testing"
)

func TestInventoryRetainsSourcesFailuresAndPaginates(t *testing.T) {
	s := sourceTestStore(t)
	ctx := context.Background()
	for i := 0; i < 102; i++ {
		snapshot := freezeSource(t, s, fmt.Sprintf("v-%03d", i))
		if err := s.Freeze(ctx, snapshot); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO preparation_failures(version_id,message) VALUES ('v-000','injected outage'),('not-frozen','failure before freeze')`); err != nil {
		t.Fatal(err)
	}
	before, err := s.ReadDraft(ctx, "v-000")
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.Inventory(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if first.Versions != 102 || first.Prepared != 0 || first.Failures != 2 || first.SnapshotBytes <= 0 || len(first.Items) != 100 || first.NextAfter != "v-099" {
		t.Fatalf("wrong totals/page: %+v", first)
	}
	item := first.Items[0]
	if item.ID != "v-000" || item.DraftID != "v-000" || item.DraftRevision != 1 || item.LastFailure != "injected outage" || item.State != "frozen" || item.StoreID != "" {
		t.Fatalf("wrong source/failure: %+v", item)
	}
	second, err := s.Inventory(ctx, first.NextAfter)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 2 || second.Items[0].ID != "v-100" || second.NextAfter != "" {
		t.Fatalf("wrong next page: %+v", second)
	}
	after, err := s.ReadDraft(ctx, "v-000")
	if err != nil || after.Revision != before.Revision || string(after.GraphJSON) != string(before.GraphJSON) {
		t.Fatal("inventory mutated draft", err)
	}
	var active *string
	if err := s.pool.QueryRow(ctx, `SELECT version_id FROM active_catalog_version`).Scan(&active); err != nil || active != nil {
		t.Fatal("inventory changed active", err)
	}
}
