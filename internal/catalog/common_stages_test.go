package catalog

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func commonExample(t *testing.T) Graph {
	t.Helper()
	raw, err := os.ReadFile("../../examples/common-requirements/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var g Graph
	if err = json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}
func TestCommonStagesValidationAndExplicitOrder(t *testing.T) {
	g := commonExample(t)
	raw, _ := json.Marshal(g)
	c, err := ParseGraph(raw)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(ps []Position) []string {
		out := []string{}
		for _, p := range ps {
			out = append(out, p.ID)
		}
		return out
	}
	if got := ids(c.RoutePositions("pg-local")); !reflect.DeepEqual(got, []string{"common-owner", "pg-dba", "common-security"}) {
		t.Fatal(got)
	}
	if got := ids(c.RoutePositions("redis-local")); !reflect.DeepEqual(got, []string{"common-owner", "common-security"}) {
		t.Fatal(got)
	}
	view, _ := c.CandidatePolicyView("redis", "read")
	view.CommonStages[0].Name = "mutated"
	again, _ := c.PolicyView("redis")
	if again.CommonStages[0].Name == "mutated" {
		t.Fatal("mutable common stages")
	}
	g.Policies[0].ResourceScope = &ResourceScope{RootID: "root", Mode: "subtree"}
	if err = g.Validate(); err != nil {
		t.Fatal("version 4 must retain version 3 scopes", err)
	}
}
func TestCommonRequirementsRejectUnprotectedBypasses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Graph)
	}{
		{"old semantics", func(g *Graph) { g.PolicySemanticsVersion = 3 }},
		{"duplicate common stage", func(g *Graph) { g.CommonStages = append(g.CommonStages, g.CommonStages[0]) }},
		{"unknown phase", func(g *Graph) { g.CommonStages[0].Phase = "somewhere" }},
		{"local overrides common", func(g *Graph) { g.Layouts[0].Positions = []Position{{ID: "common-owner", Kind: "parallel"}} }},
		{"protected task uses local", func(g *Graph) { g.Policies[0].Tasks[0].Position = "pg-dba" }},
		{"unprotected task uses common", func(g *Graph) { g.Policies[0].Protected = false }},
		{"empty protected policy", func(g *Graph) { g.Policies[0].Tasks = nil }},
		{"exception without reason", func(g *Graph) { g.Policies[3].ExceptionReason = "" }},
		{"exception without resource boundary", func(g *Graph) { g.Policies[3].Conditions = g.Policies[3].Conditions[1:] }},
		{"blank reason", func(g *Graph) { g.Policies[3].ExceptionReason = " " }},
		{"empty local without common", func(g *Graph) { g.CommonStages = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := commonExample(t)
			tc.change(&g)
			if err := g.Validate(); err == nil {
				t.Fatal("accepted bypass or malformed configuration")
			}
		})
	}
}

func TestMixedParallelPlacementIsExplicitAndTargetOnly(t *testing.T) {
	g := commonExample(t)
	g.Policies[2].Tasks[0].Position = "common-security"
	if err := g.Validate(); err == nil {
		t.Fatal("version 4 ordinary task must remain local")
	}
	g.PolicySemanticsVersion = MixedParallelPolicySemanticsVersion
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(g)
	c, err := ParseGraph(raw)
	if err != nil {
		t.Fatal(err)
	}
	view, _ := c.PolicyView("postgres")
	if view.Policies[2].Protected || view.Policies[2].Tasks[0].Position != "common-security" {
		t.Fatal("placement changed protection or lost in copy", view)
	}
	g.CommonStages = append(g.CommonStages, CommonStage{ID: "using", Name: "Users", Kind: "reverse_uses_sequence", Phase: "after_local"})
	g.Policies[2].Tasks[0].Position, g.Policies[2].Tasks[0].Source = "using", "reverse_uses"
	if err := g.Validate(); err == nil {
		t.Fatal("ordinary tasks must not enter common uses sequence")
	}
	g.Policies[2].Tasks[0].Position, g.Policies[2].Tasks[0].Source = "missing", "target"
	if err := g.Validate(); err == nil {
		t.Fatal("missing common stage accepted")
	}
}
