package catalog

import (
	"encoding/json"
	"strings"
	"testing"
)

func condition(kind, value string) Condition {
	return Condition{Kind: kind, Value: json.RawMessage(value)}
}

func graphWithPolicies() Graph {
	graph := sampleGraph()
	graph.PolicySemanticsVersion = PolicySemanticsVersion
	graph.Replacements = []Replacement{{ID: "r1", PersonID: "anna", ReplacementPersonID: "boris", Kind: "delegate"}}
	graph.ReplacementTemplates = []ReplacementTemplate{{ID: "deputies", Name: "Deputies", Kinds: []string{"delegate", "manager"}}}
	graph.Layouts = []Layout{
		{ID: "general", Name: "General", Positions: []Position{{ID: "owner", Kind: "parallel"}}},
		{ID: "specific", Name: "Specific", Conditions: []Condition{condition("resource_eq", `"pg143"`)},
			Positions:         []Position{{ID: "owner", Kind: "parallel"}, {ID: "users", Kind: "reverse_uses_sequence"}},
			ReplacesLayoutIDs: []string{"general"}},
	}
	graph.Policies = []Policy{
		{ID: "base", Name: "Base", Tasks: []PolicyTask{{ID: "owner-approval", Position: "owner", Source: "target", RoleID: "technical_owner", Mode: "any_one", ReplacementTemplateID: "deputies"}}},
		{ID: "specific", Name: "Specific", Conditions: []Condition{condition("resource_attr_eq", `true`)},
			Tasks: []PolicyTask{{ID: "users-approval", Position: "users", Source: "reverse_uses", RoleID: "technical_owner", Mode: "all"}}},
		{ID: "exception", Name: "Exception", Conditions: []Condition{condition("purpose_eq", `"audit"`)}, ExcludeTaskIDs: []string{"users-approval"}},
	}
	graph.Policies[1].Conditions[0].Attribute = "critical"
	return graph
}

func TestPolicyConfigurationValidation(t *testing.T) {
	if err := graphWithPolicies().Validate(); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, want string
		change     func(*Graph)
	}{
		{"unknown condition", "unknown condition", func(g *Graph) { g.Policies[0].Conditions = []Condition{condition("script", `"run"`)} }},
		{"unknown category", "unknown category", func(g *Graph) { g.Policies[0].Conditions = []Condition{condition("category_eq", `"missing"`)} }},
		{"unknown access", "unknown access", func(g *Graph) { g.Policies[0].Conditions = []Condition{condition("access_eq", `"missing"`)} }},
		{"wrong attribute type", "wrong value type", func(g *Graph) { g.Policies[1].Conditions[0].Value = json.RawMessage(`"true"`) }},
		{"attribute from another category", "unknown attribute", func(g *Graph) {
			g.Categories = append(g.Categories, Category{ID: "other", Name: "Other", Attributes: []AttributeDefinition{{ID: "secret", Name: "Secret", Kind: "string"}}})
			g.Policies[1].Conditions = []Condition{condition("category_eq", `"database"`), {Kind: "resource_attr_eq", Attribute: "secret", Value: json.RawMessage(`"x"`)}}
		}},
		{"incompatible access", "unavailable in category", func(g *Graph) {
			g.Categories = append(g.Categories, Category{ID: "other", Name: "Other", AccessTypes: []Named{{ID: "export", Name: "Export"}}})
			g.Policies[0].Conditions = []Condition{condition("category_eq", `"database"`), condition("access_eq", `"export"`)}
		}},
		{"null duration", "request duration range", func(g *Graph) { g.Policies[0].Conditions = []Condition{condition("duration_gt", `null`)} }},
		{"unreachable duration", "request duration range", func(g *Graph) { g.Policies[0].Conditions = []Condition{condition("duration_gt", `4294967296`)} }},
		{"unknown role", "invalid task", func(g *Graph) { g.Policies[0].Tasks[0].RoleID = "missing" }},
		{"wrong position kind", "incompatible position", func(g *Graph) { g.Policies[1].Tasks[0].Position = "owner" }},
		{"unknown exception target", "invalid excluded task", func(g *Graph) { g.Policies[2].ExcludeTaskIDs[0] = "missing" }},
		{"layout replacement cycle", "cycle", func(g *Graph) { g.Layouts[0].ReplacesLayoutIDs = []string{"specific"} }},
		{"conflicting position", "conflicting kinds", func(g *Graph) { g.Layouts[0].Positions[0].Kind = "reverse_uses_sequence" }},
		{"duplicate task", "invalid task", func(g *Graph) { g.Policies[1].Tasks[0].ID = "owner-approval" }},
		{"unsupported semantics", "unsupported policy semantics", func(g *Graph) { g.PolicySemanticsVersion = 7 }},
		{"unknown replacement template", "invalid task", func(g *Graph) { g.Policies[0].Tasks[0].ReplacementTemplateID = "missing" }},
		{"invalid replacement kind", "invalid or duplicate replacement", func(g *Graph) { g.Replacements[0].Kind = "script" }},
		{"duplicate replacement link", "duplicate replacement link", func(g *Graph) {
			g.Replacements = append(g.Replacements, Replacement{ID: "r2", PersonID: "anna", ReplacementPersonID: "boris", Kind: "delegate"})
		}},
		{"unknown replacement person", "invalid or duplicate replacement", func(g *Graph) { g.Replacements[0].ReplacementPersonID = "missing" }},
		{"duplicate template kind", "invalid or repeated replacement kind", func(g *Graph) { g.ReplacementTemplates[0].Kinds = []string{"delegate", "delegate"} }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			graph := graphWithPolicies()
			test.change(&graph)
			if err := graph.Validate(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("want %q error, got %v", test.want, err)
			}
		})
	}
}

func TestGraphRoundTripPreservesPolicyData(t *testing.T) {
	graph := graphWithPolicies()
	encoded, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseGraph(encoded)
	if err != nil {
		t.Fatal(err)
	}
	view, err := parsed.PolicyView("pg143")
	if err != nil || len(view.Policies) != 3 || len(view.Layouts) != 2 {
		t.Fatalf("policy view: %+v, %v", view, err)
	}
	view.Policies[0].Tasks[0].RoleID = "tampered"
	again, _ := parsed.PolicyView("pg143")
	if again.Policies[0].Tasks[0].RoleID != "technical_owner" {
		t.Fatal("caller changed pinned policy data")
	}
	template, ok := parsed.ReplacementTemplate("deputies")
	if !ok || len(parsed.Replacements()) != 1 {
		t.Fatal("replacement data disappeared during round trip")
	}
	template.Kinds[0] = "peer"
	againTemplate, _ := parsed.ReplacementTemplate("deputies")
	if againTemplate.Kinds[0] != "delegate" {
		t.Fatal("caller changed pinned replacement template")
	}
}

func TestExtendedConditionsRejectInvalidAndKeepLegacySnapshots(t *testing.T) {
	for _, c := range []Condition{
		{Kind: "purpose_in", Value: json.RawMessage(`["audit","audit"]`)},
		{Kind: "purpose_in", Value: json.RawMessage(`[]`)},
		{Kind: "access_in", Value: json.RawMessage(`["missing"]`)},
		{Kind: "duration_lte", Value: json.RawMessage(`null`)},
		{Kind: "duration_gte", Value: json.RawMessage(`4294967296`)},
		{Kind: "resource_attr_gte", Attribute: "critical", Value: json.RawMessage(`1`)},
		{Kind: "resource_attr_present", Attribute: "critical", Value: json.RawMessage(`true`)},
	} {
		g := graphWithPolicies()
		g.PolicySemanticsVersion = 2
		g.Policies[0].Conditions = []Condition{c}
		if g.Validate() == nil {
			t.Fatalf("accepted invalid condition %+v", c)
		}
	}
	g := graphWithPolicies()
	g.Policies[0].Conditions = []Condition{{Kind: "purpose_in", Value: json.RawMessage(`["audit"]`)}}
	if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "version 2") {
		t.Fatalf("legacy silently extended: %v", err)
	}
	g.PolicySemanticsVersion = 2
	g.PurposeValues = []Named{{ID: "audit", Name: "Аудит"}}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
}
