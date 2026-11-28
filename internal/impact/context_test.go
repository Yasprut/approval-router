package impact

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
)

func TestContextIncludesCommonRulesWhileActionsAreUnfinished(t *testing.T) {
	data, err := os.ReadFile("../../examples/enterprise/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var graph catalog.Graph
	if err := json.Unmarshal(data, &graph); err != nil {
		t.Fatal(err)
	}
	graph.Policies = append(graph.Policies, catalog.Policy{ID: "unfinished", Name: "New", Conditions: []catalog.Condition{{Kind: "resource_eq", Value: json.RawMessage(`"pg-orders-prod"`)}}, Tasks: []catalog.PolicyTask{{ID: "not-ready"}}})
	encoded, _ := json.Marshal(graph)
	if _, err := catalog.ParseGraph(encoded); err == nil {
		t.Fatal("unfinished actions must still block normal validation")
	}
	evaluator, err := pbac.NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	result, err := InspectContext(context.Background(), encoded, "pg-orders-prod", "", evaluator)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, pair := range result.Pairs {
		if pair.AccessID == "db_read" {
			ids = pair.PolicyIDs
		}
	}
	for _, id := range []string{"db_read", "unfinished"} {
		if !slices.Contains(ids, id) {
			t.Fatalf("missing %s in %v", id, ids)
		}
	}
	for _, policy := range graph.Policies {
		if len(policy.ExcludeTaskIDs) > 0 && slices.Contains(ids, policy.ID) {
			return
		}
	}
	t.Fatal("the resource context must include a potential exception")
}

func TestContextReportsInvalidConditionsAsUnknown(t *testing.T) {
	data, _ := os.ReadFile("../../examples/enterprise/catalog.json")
	var graph catalog.Graph
	_ = json.Unmarshal(data, &graph)
	graph.Policies = append(graph.Policies, catalog.Policy{ID: "incompatible", Conditions: []catalog.Condition{{Kind: "category_eq", Value: json.RawMessage(`"db_platform"`)}, {Kind: "access_eq", Value: json.RawMessage(`"db_read"`)}}})
	encoded, _ := json.Marshal(graph)
	evaluator, err := pbac.NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	result, err := InspectContext(context.Background(), encoded, "pg-platform", "", evaluator)
	if err != nil || result.InvalidConditions["incompatible"] == "" {
		t.Fatal(result, err)
	}
}

func TestContextRespectsScopeEvenWithUnfinishedTasks(t *testing.T) {
	data, _ := os.ReadFile("../../examples/enterprise/catalog.json")
	var graph catalog.Graph
	_ = json.Unmarshal(data, &graph)
	graph.PolicySemanticsVersion = 3
	graph.Policies = append(graph.Policies,
		catalog.Policy{ID: "scoped", ResourceScope: &catalog.ResourceScope{RootID: "pg-platform", Mode: "subtree", ExcludedResourceIDs: []string{"pg-orders-prod"}}},
		catalog.Policy{ID: "invalid-scope", ResourceScope: &catalog.ResourceScope{RootID: "pg-platform", Mode: "selected", SelectedResourceIDs: []string{"redis-sessions"}}},
	)
	encoded, _ := json.Marshal(graph)
	evaluator, err := pbac.NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	result, err := InspectContext(context.Background(), encoded, "pg-orders-prod", "", evaluator)
	if err != nil {
		t.Fatal(err)
	}
	if result.InvalidConditions["invalid-scope"] == "" {
		t.Fatal("outside-root selection was not marked unknown")
	}
	for _, pair := range result.Pairs {
		if slices.Contains(pair.PolicyIDs, "scoped") {
			t.Fatal("resource exclusion lost in research")
		}
	}
}

func TestInteractionsDoNotLoseDisjointSelections(t *testing.T) {
	data, _ := os.ReadFile("../../examples/enterprise/catalog.json")
	var graph catalog.Graph
	_ = json.Unmarshal(data, &graph)
	graph.PolicySemanticsVersion = 3
	graph.Policies = []catalog.Policy{
		{ID: "first", ResourceScope: &catalog.ResourceScope{RootID: "pg-platform", Mode: "selected", SelectedResourceIDs: []string{"pg-orders-prod"}}},
		{ID: "second", ResourceScope: &catalog.ResourceScope{RootID: "pg-platform", Mode: "subtree", ExcludedResourceIDs: []string{"pg-orders-prod"}}},
	}
	encoded, _ := json.Marshal(graph)
	e, err := pbac.NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	result, err := InspectInteractions(context.Background(), encoded, "first", e)
	if err != nil || len(result.Items) != 1 || result.Items[0].Status != "no_intersection" {
		t.Fatalf("disjoint scopes: %+v %v", result, err)
	}
}
