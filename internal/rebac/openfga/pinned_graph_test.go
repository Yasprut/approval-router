package openfga

import (
	"errors"
	"testing"

	"approvalrouter/internal/catalogpg"
)

func TestPinnedGraphRejectsMismatchedOrMissingVersionData(t *testing.T) {
	valid := candidatePinnedGraph(t, "anna")
	if valid.VersionID() != "v1" || !valid.Catalog().HasResource("pg143") {
		t.Fatal("pinned graph lost its version or resource")
	}
	for _, version := range []catalogpg.Version{
		{ID: "v1", SnapshotJSON: []byte(`{"format_version":1}`), SnapshotSHA256: "wrong", OpenFGAStoreID: "store", OpenFGAModelID: "model"},
		{ID: "v1", SnapshotJSON: []byte(`{"format_version":1}`), OpenFGAStoreID: "", OpenFGAModelID: "model"},
	} {
		if _, err := NewPinnedGraph(version); !errors.Is(err, ErrInvalidPinnedGraph) {
			t.Fatalf("bad version accepted: %+v, %v", version, err)
		}
	}
}
