package openfga

import (
	"context"
	"net/url"

	"approvalrouter/internal/catalogpg"
)

// Ready checks the pinned model through the datastore without reading all
// tuples. Full integrity verification remains a publication operation.
func (c Client) Ready(ctx context.Context, projection catalogpg.ActiveProjection) error {
	var response struct {
		AuthorizationModel struct {
			ID string `json:"id"`
		} `json:"authorization_model"`
	}
	path := "/stores/" + url.PathEscape(projection.StoreID) + "/authorization-models/" + url.PathEscape(projection.ModelID)
	if err := c.get(ctx, path, &response); err != nil {
		return err
	}
	if response.AuthorizationModel.ID != projection.ModelID {
		return ErrProjectionMismatch
	}
	// Exercise the relationship datastore with one non-mutating high-consistency
	// check. Reading a cached model alone would not prove checks can run.
	_, err := c.check(ctx, projection.StoreID, projection.ModelID, Tuple{User: "user:" + encodedUID("__readiness__"), Relation: "assignee", Object: "role_binding:" + RoleBindingID("__readiness_resource__", "__readiness_role__")})
	return err
}
