package openfga

import (
	"context"
	"fmt"
	"sort"
)

// Replacements reads the explicit links from the pinned catalog and verifies
// each against its OpenFGA projection before a replacement can be used.
func (c Client) Replacements(ctx context.Context, pinned *PinnedGraph, personID, kind string) ([]string, error) {
	if pinned == nil || personID == "" || (kind != "delegate" && kind != "manager" && kind != "peer") {
		return nil, ErrInvalidCandidateQuery
	}
	var result []string
	for _, link := range pinned.catalog.ReplacementsFor(personID, kind) {
		if link.PersonID != personID || link.Kind != kind {
			continue
		}
		allowed, err := c.check(ctx, pinned.storeID, pinned.modelID, Tuple{
			Object: "user:" + encodedUID(personID), Relation: kind,
			User: "user:" + encodedUID(link.ReplacementPersonID),
		})
		if err != nil {
			return nil, fmt.Errorf("check replacement %q: %w", link.ID, err)
		}
		if !allowed {
			return nil, fmt.Errorf("replacement %q missing from pinned OpenFGA store: %w", link.ID, ErrProjectionMismatch)
		}
		result = append(result, link.ReplacementPersonID)
	}
	sort.Strings(result)
	return result, nil
}
