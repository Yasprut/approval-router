package openfga

import (
	"context"
	"errors"
	"slices"

	"approvalrouter/internal/catalog"
)

// WarmReport describes bounded, best-effort coverage, not a promise that every
// future lookup fits in memory. Large catalogs can still have cold lookups.
type WarmReport struct {
	Queries         int
	CandidateChecks int
	Truncated       bool
}

// Warm primes actual OpenFGA answers for policy roles and reachable replacement
// chains. Unassigned people and non-requestable roots are not scanned. Conditions
// dependent on a future request are deliberately not guessed here.
func (r *VerifiedRelations) Warm(ctx context.Context, p *PinnedGraph) (WarmReport, error) {
	var report WarmReport
	guard, err := r.PinRelations(ctx, p)
	if err != nil {
		return report, err
	}
	seen := make(map[relationKey]bool)
	people := make(map[string]bool)
	var queue []string
	kinds := make(map[string]bool)
	addPeople := func(ids []string) {
		for _, id := range ids {
			if !people[id] {
				people[id] = true
				queue = append(queue, id)
			}
		}
	}
	reserve := func(kind, a, b string, checks int) bool {
		key := relationKey{p.key, kind, a, b}
		if seen[key] {
			return false
		}
		// Half the answer entries leave room for the currently active version.
		// A check budget also bounds large assigned groups and replacement graphs.
		if report.Queries >= 2048 || report.CandidateChecks+checks > 20000 {
			report.Truncated = true
			return false
		}
		seen[key] = true
		report.Queries++
		report.CandidateChecks += checks
		return true
	}
	for _, resourceID := range p.catalog.RequestableResourceIDs() {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		view, err := p.catalog.PolicyView(resourceID)
		if err != nil {
			return report, err
		}
		for _, policy := range view.Policies {
			for _, task := range policy.Tasks {
				if template, ok := p.catalog.ReplacementTemplate(task.ReplacementTemplateID); ok {
					for _, kind := range template.Kinds {
						kinds[kind] = true
					}
				}
				targets := []string{resourceID}
				if task.Source == "reverse_uses" {
					targets, err = p.catalog.UsingResources(resourceID)
					// An intentionally unresolved route remains a valid preview case.
					if errors.Is(err, catalog.ErrUsingResourceOrderUndefined) {
						continue
					}
					if err != nil {
						return report, err
					}
					if reserve("uses", resourceID, "", len(targets)) {
						if _, err := guard.UsingResources(ctx, p, resourceID); err != nil {
							return report, err
						}
					}
				}
				for _, target := range targets {
					if !reserve("candidates", target, task.RoleID, len(expectedCandidates(p, target, task.RoleID))) {
						continue
					}
					ids, err := guard.Candidates(ctx, p, target, task.RoleID)
					if err != nil {
						return report, err
					}
					addPeople(ids)
				}
			}
		}
	}
	orderedKinds := make([]string, 0, len(kinds))
	for kind := range kinds {
		orderedKinds = append(orderedKinds, kind)
	}
	slices.Sort(orderedKinds)
	for index := 0; index < len(queue); index++ {
		for _, kind := range orderedKinds {
			person := queue[index]
			if !reserve("replacements", person, kind, len(p.catalog.ReplacementsFor(person, kind))) {
				continue
			}
			ids, err := guard.Replacements(ctx, p, person, kind)
			if err != nil {
				return report, err
			}
			addPeople(ids)
		}
	}
	return report, nil
}
