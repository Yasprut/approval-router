package catalog

import (
	"encoding/json"
	"testing"
)

func TestRestrictedAttributeOptions(t *testing.T) {
	g := sampleGraph()
	a := &g.Categories[0].Attributes[2]
	a.Values = []Named{{ID: "production", Name: "Production"}}
	g.Resources[0].Attributes["environment"] = json.RawMessage(`"other"`)
	parse := func() error { raw, _ := json.Marshal(g); _, err := ParseGraph(raw); return err }
	if err := parse(); err != nil {
		t.Fatalf("legacy display dictionary remains open: %v", err)
	}
	a.RestrictValues = true
	if err := parse(); err == nil {
		t.Fatal("unknown resource option accepted")
	}
	g.Resources[0].Attributes["environment"] = json.RawMessage(`"production"`)
	if err := parse(); err != nil {
		t.Fatal(err)
	}
	g.Policies = []Policy{{ID: "list-rule", Name: "List", Conditions: []Condition{condition("category_eq", `"database"`), {Kind: "resource_attr_eq", Attribute: "environment", Value: json.RawMessage(`"other"`)}}}}
	g.Layouts = []Layout{{ID: "layout", Name: "Layout", Positions: []Position{{ID: "tech", Kind: "parallel"}}}}
	g.Policies[0].Tasks = []PolicyTask{{ID: "task", Position: "tech", Source: "target", RoleID: "technical_owner", Mode: "any_one"}}
	if err := parse(); err == nil {
		t.Fatal("unknown condition option accepted")
	}
	g.PolicySemanticsVersion = 2
	g.Policies[0].Conditions[1] = Condition{Kind: "resource_attr_in", Attribute: "environment", Value: json.RawMessage(`["production","other"]`)}
	if err := parse(); err == nil {
		t.Fatal("unknown list option accepted")
	}
	g.Policies[0].Conditions[1].Value = json.RawMessage(`["production"]`)
	if err := parse(); err != nil {
		t.Fatal(err)
	}
	a.Values = nil
	if err := parse(); err == nil {
		t.Fatal("empty restricted list accepted")
	}
}
