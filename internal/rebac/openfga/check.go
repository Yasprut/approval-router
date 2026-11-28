package openfga

import (
	"context"
	"fmt"
	"net/url"
)

// check makes one pinned, high-consistency query and requires an explicit
// boolean response. A transport or decoding error is never a negative answer.
func (c Client) check(ctx context.Context, storeID, modelID string, tuple Tuple) (bool, error) {
	if storeID == "" || modelID == "" {
		return false, ErrInvalidCandidateQuery
	}
	request := map[string]any{
		"authorization_model_id": modelID,
		"tuple_key":              tuple,
		"consistency":            "HIGHER_CONSISTENCY",
	}
	var response struct {
		Allowed *bool `json:"allowed"`
	}
	if err := c.post(ctx, "/stores/"+url.PathEscape(storeID)+"/check", request, &response); err != nil {
		return false, err
	}
	if response.Allowed == nil {
		return false, fmt.Errorf("%w: Check returned no allowed value", ErrInvalidResponse)
	}
	return *response.Allowed, nil
}
