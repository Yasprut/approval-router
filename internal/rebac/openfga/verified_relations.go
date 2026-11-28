package openfga

import (
	"context"
	"fmt"
	"slices"

	"approvalrouter/internal/cache"
)

// Relations is the complete relationship interface consumed by the route
// calculator. PinRelations binds the configured verification mode to one graph.
type Relations interface {
	Candidates(context.Context, *PinnedGraph, string, string) ([]string, error)
	UsingResources(context.Context, *PinnedGraph, string) ([]string, error)
	Replacements(context.Context, *PinnedGraph, string, string) ([]string, error)
}

type relationKey struct {
	version    graphKey
	kind, a, b string
}
type VerifiedRelations struct {
	client   Client
	values   *cache.Cache[relationKey, []string]
	versions *cache.Cache[graphKey, bool]
}

// NewVersionedRelations trusts successfully verified immutable stores until
// their version is evicted. Publication must still perform a fresh verification.
// Neither availability nor calculated routes are retained here.
func NewVersionedRelations(client Client) *VerifiedRelations {
	r := NewVerifiedRelations(client)
	r.versions = cache.New[graphKey, bool](4, 64<<10)
	return r
}

func NewVerifiedRelations(client Client) *VerifiedRelations {
	return &VerifiedRelations{client: client, values: cache.New[relationKey, []string](4096, 16<<20)}
}

type pinnedRelations struct {
	source *VerifiedRelations
	pinned *PinnedGraph
}

// PinRelations verifies the entire projection on each calculation in strict
// mode, or on a cold version in immutable versioned mode. Neither mode uses TTL.
func (r *VerifiedRelations) PinRelations(ctx context.Context, p *PinnedGraph) (Relations, error) {
	if p == nil {
		return nil, ErrInvalidPinnedGraph
	}
	if err := r.verify(ctx, p); err != nil {
		return nil, err
	}
	return &pinnedRelations{r, p}, nil
}
func (r *VerifiedRelations) verify(ctx context.Context, p *PinnedGraph) error {
	if r.versions != nil {
		_, err := r.versions.Get(ctx, p.key, func(ctx context.Context) (bool, int64, error) {
			return true, 1024, r.verifyFresh(ctx, p)
		})
		return err
	}
	return r.verifyFresh(ctx, p)
}

func (r *VerifiedRelations) verifyFresh(ctx context.Context, p *PinnedGraph) error {
	tupleHash, count, modelHash, err := r.client.verify(ctx, p.storeID, p.modelID, p.tupleCount)
	if err != nil {
		return err
	}
	if tupleHash != p.tupleHash || count != p.tupleCount || modelHash != p.modelHash {
		return fmt.Errorf("version %q OpenFGA projection changed: %w", p.versionID, ErrProjectionMismatch)
	}
	return nil
}

// Direct callers also pass through the configured verification guard. The calculator uses
// PinRelations once and shares that guard across all tasks in its calculation.
func (r *VerifiedRelations) Candidates(ctx context.Context, p *PinnedGraph, resourceID, roleID string) ([]string, error) {
	v, err := r.PinRelations(ctx, p)
	if err != nil {
		return nil, err
	}
	return v.Candidates(ctx, p, resourceID, roleID)
}
func (r *VerifiedRelations) UsingResources(ctx context.Context, p *PinnedGraph, providerID string) ([]string, error) {
	v, err := r.PinRelations(ctx, p)
	if err != nil {
		return nil, err
	}
	return v.UsingResources(ctx, p, providerID)
}
func (r *VerifiedRelations) Replacements(ctx context.Context, p *PinnedGraph, personID, kind string) ([]string, error) {
	v, err := r.PinRelations(ctx, p)
	if err != nil {
		return nil, err
	}
	return v.Replacements(ctx, p, personID, kind)
}
func (r *pinnedRelations) get(ctx context.Context, p *PinnedGraph, kind, a, b string, load func(context.Context) ([]string, error)) ([]string, error) {
	if p != r.pinned {
		return nil, ErrInvalidPinnedGraph
	}
	key := relationKey{p.key, kind, a, b}
	value, err := r.source.values.Get(ctx, key, func(ctx context.Context) ([]string, int64, error) {
		value, err := load(ctx)
		if err != nil {
			return nil, 0, err
		}
		// Strict mode rechecks after the cold engine query. Immutable mode reuses
		// its version proof; publication performs independent fresh checks.
		if err := r.source.verify(ctx, p); err != nil {
			return nil, 0, err
		}
		weight := int64(512 + len(a) + len(b) + len(p.key.id) + len(p.key.store) + len(p.key.model))
		for _, id := range value {
			weight += int64(len(id) + 32)
		}
		return slices.Clone(value), weight, nil
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(value), nil
}
func (r *pinnedRelations) Candidates(ctx context.Context, p *PinnedGraph, resourceID, roleID string) ([]string, error) {
	return r.get(ctx, p, "candidates", resourceID, roleID, func(ctx context.Context) ([]string, error) {
		return r.source.client.verifiedCandidates(ctx, p, resourceID, roleID)
	})
}
func (r *pinnedRelations) UsingResources(ctx context.Context, p *PinnedGraph, providerID string) ([]string, error) {
	return r.get(ctx, p, "uses", providerID, "", func(ctx context.Context) ([]string, error) { return r.source.client.UsingResources(ctx, p, providerID) })
}
func (r *pinnedRelations) Replacements(ctx context.Context, p *PinnedGraph, personID, kind string) ([]string, error) {
	return r.get(ctx, p, "replacements", personID, kind, func(ctx context.Context) ([]string, error) {
		return r.source.client.Replacements(ctx, p, personID, kind)
	})
}
