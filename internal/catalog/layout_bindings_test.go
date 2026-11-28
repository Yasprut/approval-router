package catalog

import (
	"encoding/json"
	"testing"
)

func TestAssignedLayoutValidationAndNoCategoryFallback(t *testing.T) {
	makeGraph := func() Graph {
		g := commonExample(t)
		g.PolicySemanticsVersion = AssignedLayoutPolicySemanticsVersion
		for i := range g.Layouts {
			g.Layouts[i].Conditions = nil
			g.Layouts[i].ReplacesLayoutIDs = nil
		}
		g.Categories[0].DefaultLayoutID = "pg-local"
		g.Resources[1].LayoutID = "redis-local"
		g.Resources[1].AccessLayoutIDs = map[string]string{"read": "pg-local"}
		return g
	}
	g := makeGraph()
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	if g.AssignedLayout("redis", "read") != "pg-local" || g.AssignedLayout("redis", "other") != "redis-local" || g.AssignedLayout("postgres", "read") != "" {
		t.Fatal("assignment lookup invented a fallback")
	}
	for name, mutate := range map[string]func(*Graph){
		"unknown layout": func(g *Graph) { g.Resources[1].LayoutID = "missing" },
		"unknown access": func(g *Graph) { g.Resources[1].AccessLayoutIDs["missing"] = "redis-local" },
		"empty override": func(g *Graph) { g.Resources[1].AccessLayoutIDs["read"] = "" },
		"old version":    func(g *Graph) { g.PolicySemanticsVersion = 5 },
		"selection conditions": func(g *Graph) {
			g.Layouts[0].Conditions = []Condition{{Kind: "resource_eq", Value: json.RawMessage(`"redis"`)}}
		},
		"replacements": func(g *Graph) { g.Layouts[0].ReplacesLayoutIDs = []string{"pg-local"} },
	} {
		t.Run(name, func(t *testing.T) {
			g := makeGraph()
			mutate(&g)
			if g.Validate() == nil {
				t.Fatal("invalid binding accepted")
			}
		})
	}
	raw, _ := json.Marshal(makeGraph())
	parsed, err := ParseGraph(raw)
	if err != nil {
		t.Fatal(err)
	}
	view, err := parsed.PolicyView("redis")
	if err != nil {
		t.Fatal(err)
	}
	view.Resource.AccessLayoutIDs["read"] = "redis-local"
	next, _ := parsed.PolicyView("redis")
	if next.Resource.AccessLayoutIDs["read"] != "pg-local" {
		t.Fatal("view mutated immutable snapshot")
	}
}
