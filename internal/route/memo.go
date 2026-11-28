package route

import (
	"context"
	"slices"

	"approvalrouter/internal/rebac/openfga"
)

// One memo belongs to one calculation and one pinned version. Only complete
// successful results are retained; availability and evidence are not cached.
type memoRelations struct {
	base         Relations
	pinned       *openfga.PinnedGraph
	candidates   map[[2]string][]string
	uses         map[string][]string
	replacements map[[2]string][]string
}

func newMemoRelations(base Relations, pinned *openfga.PinnedGraph) *memoRelations {
	return &memoRelations{base: base, pinned: pinned, candidates: map[[2]string][]string{}, uses: map[string][]string{}, replacements: map[[2]string][]string{}}
}
func (m *memoRelations) Candidates(ctx context.Context, p *openfga.PinnedGraph, resource, role string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p != m.pinned {
		return nil, openfga.ErrInvalidPinnedGraph
	}
	key := [2]string{resource, role}
	if value, ok := m.candidates[key]; ok {
		return slices.Clone(value), nil
	}
	value, err := m.base.Candidates(ctx, p, resource, role)
	if err != nil {
		return nil, err
	}
	m.candidates[key] = slices.Clone(value)
	return value, nil
}
func (m *memoRelations) UsingResources(ctx context.Context, p *openfga.PinnedGraph, resource string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p != m.pinned {
		return nil, openfga.ErrInvalidPinnedGraph
	}
	if value, ok := m.uses[resource]; ok {
		return slices.Clone(value), nil
	}
	value, err := m.base.UsingResources(ctx, p, resource)
	if err != nil {
		return nil, err
	}
	m.uses[resource] = slices.Clone(value)
	return value, nil
}
func (m *memoRelations) Replacements(ctx context.Context, p *openfga.PinnedGraph, person, kind string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p != m.pinned {
		return nil, openfga.ErrInvalidPinnedGraph
	}
	key := [2]string{person, kind}
	if value, ok := m.replacements[key]; ok {
		return slices.Clone(value), nil
	}
	value, err := m.base.Replacements(ctx, p, person, kind)
	if err != nil {
		return nil, err
	}
	m.replacements[key] = slices.Clone(value)
	return value, nil
}
