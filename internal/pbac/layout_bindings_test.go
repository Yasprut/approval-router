package pbac

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"approvalrouter/internal/catalog"
)

func TestAssignedLayoutIgnoresDurationAndCategoryDefaults(t *testing.T) {
	data, err := os.ReadFile("../../examples/common-requirements/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var g catalog.Graph
	json.Unmarshal(data, &g)
	g.PolicySemanticsVersion = 6
	for i := range g.Layouts {
		g.Layouts[i].Conditions = nil
		g.Layouts[i].ReplacesLayoutIDs = nil
	}
	g.Resources[1].LayoutID = "redis-local"
	g.Categories[0].DefaultLayoutID = "pg-local"
	e, err := NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	parse := func() *catalog.Catalog {
		raw, _ := json.Marshal(g)
		c, err := catalog.ParseGraph(raw)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := parse()
	for _, days := range []uint32{30, 31} {
		request := Request{ResourceID: "redis", Access: "read", DurationDays: &days, Purpose: "migration"}
		full, err := e.EvaluateGraph(context.Background(), "v6", c, request)
		if err != nil {
			t.Fatal(err)
		}
		brief, err := e.EvaluateGraphBrief(context.Background(), "v6", c, request)
		if err != nil {
			t.Fatal(err)
		}
		if full.SelectedLayoutID != "redis-local" || brief.SelectedLayoutID != full.SelectedLayoutID {
			t.Fatal(full, brief)
		}
	}
	g.Resources[1].AccessLayoutIDs = map[string]string{"read": "pg-local"}
	d, err := e.EvaluateGraph(context.Background(), "override", parse(), Request{ResourceID: "redis", Access: "read"})
	if err != nil || d.SelectedLayoutID != "pg-local" {
		t.Fatal(d, err)
	}
	d, err = e.EvaluateGraph(context.Background(), "unassigned", parse(), Request{ResourceID: "postgres", Access: "read"})
	if err != nil || d.LayoutStatus != "no_layout" {
		t.Fatal(d, err)
	}
}
