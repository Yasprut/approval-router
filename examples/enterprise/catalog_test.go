package enterprise_test

import (
	"encoding/json"
	"os"
	"testing"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/review"
)

func TestCompanyGraphAndCheckTargets(t *testing.T) {
	data, err := os.ReadFile("catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := catalog.ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	var graph catalog.Graph
	if err := json.Unmarshal(data, &graph); err != nil {
		t.Fatal(err)
	}
	if len(graph.People) < 250 || len(graph.Groups) < 100 {
		t.Fatal("enterprise fixture lacks distinct approval teams")
	}
	assignedGroups := map[string]bool{}
	for _, assignment := range graph.Assignments {
		if assignment.SubjectKind == "group" {
			assignedGroups[assignment.SubjectID] = true
		}
	}
	for _, group := range graph.Groups {
		if !assignedGroups[group.ID] {
			t.Fatalf("group %s has no responsibility in the catalog", group.ID)
		}
	}
	owners := map[string]string{}
	for _, assignment := range graph.Assignments {
		if assignment.RoleID == "technical_owner" && assignment.SubjectKind == "group" {
			owners[assignment.ResourceID] = assignment.SubjectID
		}
	}
	seenOwners := map[string]bool{}
	for _, resource := range []string{"pg-orders-prod", "pg-payments-prod", "pg-stock-prod", "pg-orders-dev"} {
		owner := owners[resource]
		if owner == "" || seenOwners[owner] {
			t.Fatalf("database %s lacks a dedicated ownership team", resource)
		}
		seenOwners[owner] = true
	}
	parents := map[string]string{}
	for _, resource := range graph.Resources {
		parents[resource.ID] = resource.ParentID
	}
	maxDepth := 0
	for _, resource := range graph.Resources {
		current, depth := resource.ID, 1
		for parents[current] != "" {
			current = parents[current]
			depth++
		}
		if current != "org-atlas" {
			t.Fatalf("resource %s is outside the organization root", resource.ID)
		}
		if depth > maxDepth {
			maxDepth = depth
		}
	}
	if maxDepth < 7 {
		t.Fatalf("fixture has no deep hierarchy: %d", maxDepth)
	}
	data, err = os.ReadFile("checks.json")
	if err != nil {
		t.Fatal(err)
	}
	suite, err := review.ParseSuite(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range suite.Checks {
		if err := parsed.CheckRequestedAccess(check.Request.ResourceID, check.Request.AccessTypeID); err != nil {
			t.Fatalf("check %s targets unavailable access: %v", check.ID, err)
		}
	}
}
