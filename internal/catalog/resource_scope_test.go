package catalog

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestResourceScopeValidationAndCopies(t *testing.T) {
	g := sampleGraph()
	g.PolicySemanticsVersion = 3
	g.Resources = append(g.Resources, Resource{ID: "branch", Name: "Branch", CategoryID: g.Resources[0].CategoryID, ParentID: g.Resources[0].ID}, Resource{ID: "child", Name: "Child", CategoryID: g.Resources[0].CategoryID, ParentID: "branch"})
	g.Layouts = []Layout{{ID: "layout", Name: "Layout", Positions: []Position{{ID: "tech", Kind: "parallel"}}}}
	g.Policies = []Policy{{ID: "scope", Name: "Scope", ResourceScope: &ResourceScope{RootID: g.Resources[0].ID, Mode: "selected", SelectedResourceIDs: []string{"child"}}, Tasks: []PolicyTask{{ID: "task", Position: "tech", Source: "target", RoleID: "technical_owner", Mode: "any_one"}}}}
	parse := func() (*Catalog, error) { raw, _ := json.Marshal(g); return ParseGraph(raw) }
	parsed, err := parse()
	if err != nil {
		t.Fatal(err)
	}
	view, _ := parsed.PolicyView("child")
	view.Policies[0].ResourceScope.SelectedResourceIDs[0] = "changed"
	view.Resource.AncestorIDs[0] = "changed"
	again, _ := parsed.PolicyView("child")
	if again.Policies[0].ResourceScope.SelectedResourceIDs[0] != "child" || again.Resource.AncestorIDs[0] != "branch" {
		t.Fatal("caller changed immutable scope")
	}
	for _, ids := range [][]string{{"missing"}, {"child", "child"}, {g.Resources[0].ID}, {g.Resources[1].ID}} {
		g.Policies[0].ResourceScope.SelectedResourceIDs = ids
		if _, err := parse(); err == nil {
			t.Fatalf("invalid list accepted: %v", ids)
		}
	}
	g.Policies[0].ResourceScope.SelectedResourceIDs = []string{"child"}
	g.Resources[len(g.Resources)-1].ParentID = ""
	if _, err := parse(); err == nil || !strings.Contains(err.Error(), "outside scope root") {
		t.Fatalf("moved selection must be corrected: %v", err)
	}
	g.Resources[len(g.Resources)-1].ParentID = "branch"
	g.PolicySemanticsVersion = 2
	if _, err := parse(); err == nil {
		t.Fatal("old semantics accepted new scope")
	}
}
