package openfga

import (
	"approvalrouter/internal/cache"
	"approvalrouter/internal/catalogpg"
	"context"
	"crypto/sha256"
	"encoding/hex"
)

type graphKey struct {
	id, hash, store, model, tupleHash, modelHash string
	count                                        int
}

func keyForVersion(v catalogpg.Version) graphKey {
	return graphKey{v.ID, v.SnapshotSHA256, v.OpenFGAStoreID, v.OpenFGAModelID, v.ExpectedProjectionSHA256, v.ExpectedModelSHA256, v.ExpectedRelationshipCount}
}

type GraphCache struct {
	values *cache.Cache[graphKey, *PinnedGraph]
}

func NewGraphCache() *GraphCache { return &GraphCache{cache.New[graphKey, *PinnedGraph](4, 64<<20)} }
func (c *GraphCache) Pin(ctx context.Context, v catalogpg.Version) (*PinnedGraph, error) {
	hash := sha256.Sum256(v.SnapshotJSON)
	if hex.EncodeToString(hash[:]) != v.SnapshotSHA256 {
		return nil, ErrInvalidPinnedGraph
	}
	return c.values.Get(ctx, keyForVersion(v), func(ctx context.Context) (*PinnedGraph, int64, error) {
		p, err := NewPinnedGraph(v)
		// Account conservatively for parsed JSON, relationship indexes and strings.
		return p, int64(len(v.SnapshotJSON)) * 12, err
	})
}

// PinSnapshot trusts only the opaque catalog handle. On a warm graph it needs
// neither public JSON bytes nor a second hash. Cold graphs still pass through
// NewPinnedGraph's validation, model/projection checks and normal cache bounds.
func (c *GraphCache) PinSnapshot(ctx context.Context, snapshot catalogpg.Snapshot) (*PinnedGraph, error) {
	metadata := snapshot.Metadata()
	if metadata.ID == "" || snapshot.Size() == 0 {
		return nil, ErrInvalidPinnedGraph
	}
	return c.values.Get(ctx, keyForVersion(metadata), func(ctx context.Context) (*PinnedGraph, int64, error) {
		p, err := NewPinnedGraph(snapshot.Version())
		return p, int64(snapshot.Size()) * 12, err
	})
}
