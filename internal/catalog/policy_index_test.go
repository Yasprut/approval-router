package catalog

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestPolicyIndexKeepsGeneralAndScopedExceptions(t *testing.T) {
	g := graphWithPolicies()
	g.Categories[0].AccessTypes = append(g.Categories[0].AccessTypes, Named{ID: "export", Name: "Export"})
	add := func(id string, conditions ...Condition) {
		g.Policies = append(g.Policies, Policy{ID: id, Name: id, Conditions: conditions, ExcludeTaskIDs: []string{"owner-approval"}})
	}
	add("category", condition("category_eq", `"database"`))
	add("resource", condition("resource_eq", `"pg143"`))
	add("access", condition("access_eq", `"export"`))
	add("both", condition("resource_eq", `"pg143"`), condition("category_eq", `"database"`), condition("access_eq", `"export"`))
	add("other-resource", condition("resource_eq", `"finance"`))
	data, _ := json.Marshal(g)
	c, err := ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	view, err := c.CandidatePolicyView("pg143", "export")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, policy := range view.Policies {
		ids = append(ids, policy.ID)
	}
	if !reflect.DeepEqual(ids, []string{"base", "specific", "exception", "category", "resource", "access", "both"}) {
		t.Fatal("general, dynamic or scoped rules lost/duplicated", ids)
	}
	view.Policies[0].Tasks[0].ID = "mutated"
	view.Policies[3].Conditions[0].Value[1] = 'x'
	fresh, err := c.CandidatePolicyView("pg143", "export")
	if err != nil || fresh.Policies[0].Tasks[0].ID != "owner-approval" || string(fresh.Policies[3].Conditions[0].Value) != `"database"` {
		t.Fatal("caller mutated index", fresh, err)
	}
	if len(view.Layouts) != len(g.Layouts) {
		t.Fatal("layout replacements narrowed")
	}
}
