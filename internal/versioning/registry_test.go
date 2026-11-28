package versioning

import (
	"errors"
	"testing"
)

func TestPublicationKeepsPinnedVersionIntact(t *testing.T) {
	registry := NewRegistry()
	first := Version{ID: "v1", CatalogSnapshotID: "catalog-1", RelationshipSnapshotID: "relations-1"}
	second := Version{ID: "v2", CatalogSnapshotID: "catalog-2", RelationshipSnapshotID: "relations-2"}

	if err := registry.AddPrepared(first); err != nil {
		t.Fatal(err)
	}
	if err := registry.Activate("", first.ID); err != nil {
		t.Fatal(err)
	}
	pinned, ok := registry.Pin()
	if !ok || pinned != first {
		t.Fatalf("pinned version = %+v, exists = %t", pinned, ok)
	}

	if err := registry.AddPrepared(second); err != nil {
		t.Fatal(err)
	}
	if current, _ := registry.Pin(); current != first {
		t.Fatalf("preparing v2 changed the active version: %+v", current)
	}
	if err := registry.Activate(first.ID, second.ID); err != nil {
		t.Fatal(err)
	}
	if current, _ := registry.Pin(); current != second {
		t.Fatalf("active version = %+v, want %+v", current, second)
	}
	if pinned != first {
		t.Fatalf("previously pinned version changed: %+v", pinned)
	}
}

func TestPublicationRejectsStaleOrIncompleteVersion(t *testing.T) {
	registry := NewRegistry()
	if err := registry.AddPrepared(Version{ID: "incomplete"}); !errors.Is(err, ErrInvalidVersion) {
		t.Fatalf("incomplete version error = %v", err)
	}
	first := Version{ID: "v1", CatalogSnapshotID: "catalog-1", RelationshipSnapshotID: "relations-1"}
	second := Version{ID: "v2", CatalogSnapshotID: "catalog-2", RelationshipSnapshotID: "relations-2"}
	for _, version := range []Version{first, second} {
		if err := registry.AddPrepared(version); err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.Activate("", first.ID); err != nil {
		t.Fatal(err)
	}
	if err := registry.Activate("", second.ID); !errors.Is(err, ErrActiveChanged) {
		t.Fatalf("stale publication error = %v", err)
	}
	if err := registry.Activate(first.ID, "missing"); !errors.Is(err, ErrUnknownVersion) {
		t.Fatalf("unknown version error = %v", err)
	}
	if err := registry.AddPrepared(first); !errors.Is(err, ErrDuplicateID) {
		t.Fatalf("duplicate ID error = %v", err)
	}
	if current, _ := registry.Pin(); current != first {
		t.Fatalf("failed publication changed active version: %+v", current)
	}
}
