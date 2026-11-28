package openfga

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
)

var ErrInvalidPinnedGraph = errors.New("invalid pinned catalog graph")

// PinnedGraph keeps catalog bytes and their OpenFGA store/model together for
// one calculation. Build it once from Store.Pin or Store.Prepared, never from
// independently read active pointers.
type PinnedGraph struct {
	versionID            string
	storeID              string
	modelID              string
	catalog              *catalog.Catalog
	key                  graphKey
	tupleHash, modelHash string
	tupleCount           int
}

func NewPinnedGraph(version catalogpg.Version) (*PinnedGraph, error) {
	if version.ID == "" || version.OpenFGAStoreID == "" || version.OpenFGAModelID == "" || len(version.SnapshotJSON) == 0 {
		return nil, ErrInvalidPinnedGraph
	}
	hash := sha256.Sum256(version.SnapshotJSON)
	if hex.EncodeToString(hash[:]) != version.SnapshotSHA256 {
		return nil, fmt.Errorf("version %q snapshot hash mismatch: %w", version.ID, ErrInvalidPinnedGraph)
	}
	graph, err := catalog.ParseGraph(version.SnapshotJSON)
	if err != nil {
		return nil, fmt.Errorf("%w: version %q catalog graph: %v", ErrInvalidPinnedGraph, version.ID, err)
	}
	projection, err := BuildGraphProjection(version.ID, graph)
	if err != nil {
		return nil, err
	}
	tupleHash, count, err := DigestTuples(projection.Tuples)
	if err != nil {
		return nil, err
	}
	modelHash, err := DigestModel(projection.Model)
	if err != nil {
		return nil, err
	}
	// Test/legacy inputs can omit persisted fingerprints. Modern prepared
	// snapshots must agree with the supported projection before cache admission.
	if (version.ExpectedProjectionSHA256 != "" && version.ExpectedProjectionSHA256 != tupleHash) ||
		(version.ExpectedModelSHA256 != "" && version.ExpectedModelSHA256 != modelHash) ||
		(version.ExpectedProjectionSHA256 != "" && version.ExpectedRelationshipCount != count) {
		return nil, ErrInvalidPinnedGraph
	}
	return &PinnedGraph{
		versionID: version.ID, storeID: version.OpenFGAStoreID,
		modelID: version.OpenFGAModelID, catalog: graph, key: keyForVersion(version), tupleHash: tupleHash, modelHash: modelHash, tupleCount: count,
	}, nil
}

func (pinned *PinnedGraph) VersionID() string {
	return pinned.versionID
}

func (pinned *PinnedGraph) Catalog() *catalog.Catalog {
	return pinned.catalog
}
