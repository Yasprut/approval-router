package openfga

import (
	"context"
	"fmt"
)

// UsingResources returns all direct consumers in the catalog's explicit
// order. Every source relationship is verified against the same pinned
// OpenFGA store/model; a missing or failed check invalidates the result.
func (c Client) UsingResources(ctx context.Context, pinned *PinnedGraph, providerID string) ([]string, error) {
	if pinned == nil {
		return nil, ErrInvalidCandidateQuery
	}
	consumers, err := pinned.catalog.UsingResources(providerID)
	if err != nil {
		return nil, err
	}
	for _, consumerID := range consumers {
		allowed, err := c.check(ctx, pinned.storeID, pinned.modelID, Tuple{
			User: "resource:" + encodedUID(providerID), Relation: "uses",
			Object: "resource:" + encodedUID(consumerID),
		})
		if err != nil {
			return nil, fmt.Errorf("check use %q -> %q: %w", consumerID, providerID, err)
		}
		if !allowed {
			return nil, fmt.Errorf("use %q -> %q missing from pinned OpenFGA store: %w",
				consumerID, providerID, ErrProjectionMismatch)
		}
	}
	return consumers, nil
}
