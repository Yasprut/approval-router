package openfga

import (
	"context"
	"errors"
	"fmt"
	"sort"
)

var ErrInvalidCandidateQuery = errors.New("invalid OpenFGA candidate query")

// Candidates checks every person from the pinned version's catalog graph.
// Neither the caller nor a limited ListUsers result can supply a smaller set.
func (c Client) Candidates(ctx context.Context, pinned *PinnedGraph, resourceID, roleID string) ([]string, error) {
	if pinned == nil || !pinned.catalog.HasResource(resourceID) || !pinned.catalog.HasRole(roleID) {
		return nil, ErrInvalidCandidateQuery
	}
	expected := expectedCandidates(pinned, resourceID, roleID)
	return c.candidates(ctx, pinned.storeID, pinned.modelID, resourceID, roleID, pinned.catalog.PersonIDs(), expected)
}

// This is a catalog consistency check for the fixed technical projection, not
// a general ReBAC evaluator. Full model/tuple verification is required before
// the optimized path can narrow the engine queries to these assigned people.
func expectedCandidates(pinned *PinnedGraph, resourceID, roleID string) map[string]bool {
	expected := map[string]bool{}
	for _, personID := range pinned.catalog.AssignedPeople(resourceID, roleID) {
		expected[personID] = true
	}
	return expected
}

func (c Client) verifiedCandidates(ctx context.Context, pinned *PinnedGraph, resourceID, roleID string) ([]string, error) {
	if pinned == nil || !pinned.catalog.HasResource(resourceID) || !pinned.catalog.HasRole(roleID) {
		return nil, ErrInvalidCandidateQuery
	}
	expected := expectedCandidates(pinned, resourceID, roleID)
	people := make([]string, 0, len(expected))
	for id := range expected {
		people = append(people, id)
	}
	sort.Strings(people)
	return c.candidates(ctx, pinned.storeID, pinned.modelID, resourceID, roleID, people, expected)
}

// candidates checks every person in the pinned catalog against the pinned
// OpenFGA store/model. ListUsers can return a successful but truncated result
// when its server-side result limit is reached, so it cannot prove that a
// mandatory task has all of its candidates.
//
// personIDs must be the complete set of person UIDs from the same catalog
// snapshot as storeID. Any failed or malformed check aborts the whole query.
func (c Client) candidates(ctx context.Context, storeID, modelID, resourceID, roleID string, personIDs []string, expected map[string]bool) ([]string, error) {
	if storeID == "" || modelID == "" || resourceID == "" || roleID == "" {
		return nil, ErrInvalidCandidateQuery
	}
	seen := make(map[string]bool, len(personIDs))
	for _, personID := range personIDs {
		if personID == "" || seen[personID] {
			return nil, ErrInvalidCandidateQuery
		}
		seen[personID] = true
	}
	object := "role_binding:" + RoleBindingID(resourceID, roleID)
	var candidates []string
	for _, personID := range personIDs {
		allowed, err := c.check(ctx, storeID, modelID, Tuple{
			User: "user:" + encodedUID(personID), Relation: "assignee", Object: object,
		})
		if err != nil {
			return nil, fmt.Errorf("check candidate %q: %w", personID, err)
		}
		if allowed != expected[personID] {
			return nil, fmt.Errorf("candidate %q: expected %t, OpenFGA returned %t: %w", personID, expected[personID], allowed, ErrProjectionMismatch)
		}
		if allowed {
			candidates = append(candidates, personID)
		}
	}
	sort.Strings(candidates)
	return candidates, nil
}
