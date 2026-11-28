package impact

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
)

func TestLayoutMigrationPreservesPoliciesAndDoesNotGuessDynamicChoice(t *testing.T) {
	raw, err := os.ReadFile("../../examples/common-requirements/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	e, err := pbac.NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	result, err := PreviewLayoutMigration(context.Background(), raw, e)
	if err != nil {
		t.Fatal(err)
	}
	if result.Graph.AssignedLayout("redis", "read") != "redis-local" || result.Graph.AssignedLayout("postgres", "read") != "pg-local" {
		t.Fatal(result)
	}
	var before catalog.Graph
	json.Unmarshal(raw, &before)
	a, _ := json.Marshal(before.Policies)
	b, _ := json.Marshal(result.Graph.Policies)
	if string(a) != string(b) {
		t.Fatal("migration rewrote policies")
	}
	contextResult, err := InspectRouteContext(context.Background(), mustMigrationJSON(t, result.Graph), RouteContextSelection{ResourceID: "redis", AccessID: "read"}, e)
	if err != nil {
		t.Fatal(err)
	}
	for _, layout := range contextResult.Layouts {
		if layout.LayoutID != "redis-local" && layout.Status != "incompatible" {
			t.Fatal("research included unassigned layout", layout)
		}
	}
	before.Layouts = append(before.Layouts, catalog.Layout{ID: "long", Name: "Long", Conditions: []catalog.Condition{{Kind: "resource_eq", Value: json.RawMessage(`"redis"`)}, {Kind: "duration_gt", Value: json.RawMessage(`30`)}}, ReplacesLayoutIDs: []string{"redis-local"}, Positions: []catalog.Position{{ID: "long-position", Kind: "parallel"}}})
	result, err = PreviewLayoutMigration(context.Background(), mustMigrationJSON(t, before), e)
	if err != nil {
		t.Fatal(err)
	}
	if result.Graph.AssignedLayout("redis", "read") != "" {
		t.Fatal("dynamic selection was guessed")
	}
	found := false
	for _, choice := range result.Choices {
		found = found || choice.ResourceID == "redis"
	}
	if !found {
		t.Fatal("unresolved migration hidden")
	}
}
func mustMigrationJSON(t *testing.T, g catalog.Graph) []byte {
	t.Helper()
	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
