package main

import (
	"context"
	"fmt"
	"slices"

	routev1 "approvalrouter/api/route/v1"
)

// Independently check the two approved absence rules, rather than merely
// trusting the sequential reference when computing hashes under load.
// The IDs belong to the enterprise fixture; -changes is an enterprise scenario.
func checkEnterpriseAbsence(o options, client routev1.RouteServiceClient) error {
	for _, access := range []string{"db_write", "db_admin"} {
		ctx, cancel := context.WithTimeout(context.Background(), o.timeout)
		r, err := client.CalculateRoute(ctx, &routev1.AccessRequest{RequesterId: "requester", ResourceId: "pg-orders-prod", AccessTypeId: access})
		cancel()
		if err != nil {
			return err
		}
		if r.GetReady() == nil {
			return fmt.Errorf("absence probe %s not ready", access)
		}
		ownerStage, substituteStage := -1, -1
		for i, stage := range r.GetReady().Stages {
			for _, task := range stage.Tasks {
				ids := task.CandidateUserIds
				if slices.Contains(ids, "anna") {
					return fmt.Errorf("absent Anna is still a candidate")
				}
				if slices.Contains(ids, "boris") {
					if len(ids) != 1 {
						return fmt.Errorf("available owner slot changed")
					}
					ownerStage = i
					expected := routev1.ApprovalMode_APPROVAL_MODE_ANY_ONE
					if access == "db_admin" {
						expected = routev1.ApprovalMode_APPROVAL_MODE_ALL
					}
					if task.ApprovalMode != expected {
						return fmt.Errorf("wrong owner mode")
					}
				}
				if slices.Contains(ids, "db-x") || slices.Contains(ids, "db-y") {
					if access == "db_write" {
						return fmt.Errorf("ANY_ONE searched unnecessary substitutes")
					}
					if task.ApprovalMode != routev1.ApprovalMode_APPROVAL_MODE_ANY_ONE || len(ids) != 2 || !slices.Contains(ids, "db-x") || !slices.Contains(ids, "db-y") {
						return fmt.Errorf("ALL replacement became mandatory substitutes")
					}
					substituteStage = i
				}
			}
		}
		if ownerStage < 0 || (access == "db_admin" && substituteStage != ownerStage) {
			return fmt.Errorf("owner and replacement stages inconsistent")
		}
	}
	return nil
}
