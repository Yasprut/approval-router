package impact

import (
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
	"context"
	"encoding/json"
	"os"
	"testing"
)

func TestPotentialScopeUsesRegoAndReportsDependencies(t *testing.T) {
	ctx := context.Background()
	e, err := pbac.NewEvaluator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../examples/demo/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var g catalog.Graph
	_ = json.Unmarshal(data, &g)
	g.Categories = append(g.Categories, catalog.Category{ID: "synthetic", Name: "New category", AccessTypes: []catalog.Named{{ID: "new", Name: "New"}}, Attributes: []catalog.AttributeDefinition{{ID: "criticality", Name: "Critical", Kind: "boolean"}}})
	g.Resources = append(g.Resources, catalog.Resource{ID: "new-r", Name: "New", CategoryID: "synthetic", Requestable: true, Attributes: map[string]json.RawMessage{"criticality": json.RawMessage(`true`)}})
	g.Policies = append(g.Policies, catalog.Policy{ID: "new-policy", Name: "Dynamic general", Conditions: []catalog.Condition{{Kind: "resource_attr_eq", Attribute: "criticality", Value: json.RawMessage(`true`)}, {Kind: "duration_gt", Value: json.RawMessage(`30`)}}, Tasks: []catalog.PolicyTask{{ID: "new-task", Source: "target", RoleID: "security", Mode: "any_one", Position: "security"}}})
	encoded, _ := json.Marshal(g)
	scope, err := PolicyScope(ctx, encoded, "new-policy", e)
	if err != nil {
		t.Fatal(err)
	}
	if scope.PairCount != 1 || scope.Pairs[0].ResourceID != "new-r" || len(scope.Dependencies) != 1 || len(scope.Warnings) != 1 || scope.Warnings[0].Code != "no_assignment" {
		t.Fatal(scope)
	}
	scope, err = PolicyScope(ctx, encoded, "it_owner", e)
	if err != nil || scope.PairCount != 1 {
		t.Fatal(scope, err)
	}
	// A general static policy does not disappear when a specific policy matches.
	g.Policies[len(g.Policies)-1].Conditions = nil
	encoded, _ = json.Marshal(g)
	scope, err = PolicyScope(ctx, encoded, "new-policy", e)
	if err != nil || scope.PairCount <= 1 {
		t.Fatal(scope, err)
	}
	g.Resources[len(g.Resources)-1].Requestable = false
	g.Policies[len(g.Policies)-1].Conditions = []catalog.Condition{{Kind: "category_eq", Value: json.RawMessage(`"synthetic"`)}}
	encoded, _ = json.Marshal(g)
	scope, err = PolicyScope(ctx, encoded, "new-policy", e)
	if err != nil || scope.PairCount != 0 || !scope.Complete {
		t.Fatal(scope, err)
	}
}
