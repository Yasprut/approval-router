package impact

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
)

func TestInteractionsWitnessExceptionAndPreserveUnknown(t *testing.T) {
	data, _ := os.ReadFile("../../examples/enterprise/catalog.json")
	var graph catalog.Graph
	_ = json.Unmarshal(data, &graph)
	var exception string
	for _, policy := range graph.Policies {
		if len(policy.ExcludeTaskIDs) > 0 {
			exception = policy.ID
			break
		}
	}
	evaluator, err := pbac.NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	result, err := InspectInteractions(context.Background(), data, exception, evaluator)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range result.Items {
		if item.PolicyID == "db_read" {
			found = item.Status == "interacts" && item.Witness != nil && item.Witness.Purpose == "audit"
		}
		if item.PolicyID == "platform_admin" && item.Status != "no_intersection" {
			t.Fatal(item)
		}
	}
	if !found {
		t.Fatal("audit exception needs a real shared witness", result)
	}
	graph.Policies = append(graph.Policies, catalog.Policy{ID: "broken", Conditions: []catalog.Condition{{Kind: "category_eq", Value: json.RawMessage(`"missing"`)}}})
	encoded, _ := json.Marshal(graph)
	result, err = InspectInteractions(context.Background(), encoded, exception, evaluator)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range result.Items {
		if item.PolicyID == "broken" {
			if item.Status != "unknown" {
				t.Fatal(item)
			}
			return
		}
	}
	t.Fatal("invalid conditions must not disappear from research")
}
