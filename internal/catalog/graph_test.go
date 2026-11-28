package catalog

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func sampleGraph() Graph {
	return Graph{
		FormatVersion: GraphFormatVersion,
		Categories: []Category{{
			ID: "database", Name: "База данных",
			AccessTypes: []Named{{ID: "read", Name: "Чтение"}, {ID: "admin", Name: "Администрирование"}},
			Attributes: []AttributeDefinition{{ID: "critical", Name: "Критичность", Kind: "boolean"},
				{ID: "capacity", Name: "Ёмкость", Kind: "integer"}, {ID: "environment", Name: "Среда", Kind: "string"}},
		}},
		Resources: []Resource{
			{ID: "pg143", Name: "PostgreSQL 143", CategoryID: "database", Requestable: true,
				DisabledAccessTypeIDs: []string{"admin"}, Attributes: map[string]json.RawMessage{"critical": json.RawMessage(`true`)}},
			{ID: "finance", Name: "Финансовая система", CategoryID: "database"},
			{ID: "warehouse", Name: "Складская система", CategoryID: "database"},
		},
		People:      []Named{{ID: "boris", Name: "Борис"}, {ID: "anna", Name: "Анна"}, {ID: "charlie", Name: "Чарли"}},
		Groups:      []Named{{ID: "dba", Name: "DBA"}},
		Roles:       []Named{{ID: "technical_owner", Name: "Технический владелец"}},
		Memberships: []Membership{{ID: "member-1", GroupID: "dba", PersonID: "boris"}},
		Assignments: []Assignment{
			{ID: "a1", ResourceID: "pg143", RoleID: "technical_owner", SubjectKind: "person", SubjectID: "anna"},
			{ID: "a2", ResourceID: "pg143", RoleID: "technical_owner", SubjectKind: "group", SubjectID: "dba"},
		},
		Uses: []Use{{ID: "u1", ConsumerID: "finance", ProviderID: "pg143", Order: 2},
			{ID: "u2", ConsumerID: "warehouse", ProviderID: "pg143", Order: 1}},
	}
}

func parseSample(t *testing.T, graph Graph) *Catalog {
	t.Helper()
	encoded, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := ParseGraph(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestGraphSupportsNewCategoryRoleAndCompletePersonUniverse(t *testing.T) {
	graph := sampleGraph()
	graph.Categories = append(graph.Categories, Category{ID: "forklift", Name: "Погрузчик",
		AccessTypes: []Named{{ID: "operate", Name: "Эксплуатация"}},
		Attributes:  []AttributeDefinition{{ID: "risk", Name: "Риск", Kind: "string"}}})
	graph.Resources = append(graph.Resources, Resource{ID: "forklift-7", Name: "Погрузчик 7",
		CategoryID: "forklift", Requestable: true, Attributes: map[string]json.RawMessage{"risk": json.RawMessage(`"high"`)}})
	graph.Roles = append(graph.Roles, Named{ID: "warehouse_owner", Name: "Ответственный за склад"})
	graph.Assignments = append(graph.Assignments, Assignment{ID: "a3", ResourceID: "forklift-7",
		RoleID: "warehouse_owner", SubjectKind: "person", SubjectID: "charlie"})
	catalog := parseSample(t, graph)
	if got := catalog.PersonIDs(); !reflect.DeepEqual(got, []string{"anna", "boris", "charlie"}) {
		t.Fatalf("person universe = %v", got)
	}
	ids := catalog.PersonIDs()
	ids[0] = "injected"
	if catalog.PersonIDs()[0] != "anna" {
		t.Fatal("caller changed the catalog's person universe")
	}
	consumers, err := catalog.UsingResources("pg143")
	if err != nil || !reflect.DeepEqual(consumers, []string{"warehouse", "finance"}) {
		t.Fatalf("using resources = %v, %v", consumers, err)
	}
}

func TestRequestedAccessUsesOnlySelectedNode(t *testing.T) {
	catalog := parseSample(t, sampleGraph())
	if err := catalog.CheckRequestedAccess("pg143", "read"); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		resource, access string
		want             error
	}{
		{"pg143", "admin", ErrAccessTypeUnavailable},
		{"pg143", "export", ErrAccessTypeUnavailable},
		{"finance", "read", ErrResourceNotRequestable},
		{"missing", "read", ErrUnknownResource},
	} {
		if err := catalog.CheckRequestedAccess(test.resource, test.access); !errors.Is(err, test.want) {
			t.Fatalf("access %s to %s: want %v, got %v", test.access, test.resource, test.want, err)
		}
	}
}

func TestGraphRejectsBrokenReferencesAndTypes(t *testing.T) {
	tests := []struct {
		name, want string
		change     func(*Graph)
	}{
		{"unknown category", "unknown category", func(g *Graph) { g.Resources[0].CategoryID = "missing" }},
		{"unknown parent", "unknown parent", func(g *Graph) { g.Resources[0].ParentID = "missing" }},
		{"parent cycle", "cycle", func(g *Graph) { g.Resources[0].ParentID = "finance"; g.Resources[1].ParentID = "pg143" }},
		{"disabled access not in category", "disabled access", func(g *Graph) { g.Resources[0].DisabledAccessTypeIDs = []string{"export"} }},
		{"unknown attribute", "unknown attribute", func(g *Graph) { g.Resources[0].Attributes["secret"] = json.RawMessage(`1`) }},
		{"wrong attribute kind", "must have kind", func(g *Graph) { g.Resources[0].Attributes["critical"] = json.RawMessage(`"true"`) }},
		{"unknown attribute definition kind", "unknown kind", func(g *Graph) { g.Categories[0].Attributes[0].Kind = "object" }},
		{"unknown role", "unknown role", func(g *Graph) { g.Assignments[0].RoleID = "missing" }},
		{"unknown group", "unknown group", func(g *Graph) { g.Memberships[0].GroupID = "missing" }},
		{"duplicate assignment", "duplicate assignment", func(g *Graph) {
			g.Assignments = append(g.Assignments, Assignment{ID: "another", ResourceID: "pg143", RoleID: "technical_owner", SubjectKind: "person", SubjectID: "anna"})
		}},
		{"duplicate use", "duplicate use", func(g *Graph) {
			g.Uses = append(g.Uses, Use{ID: "another", ConsumerID: "finance", ProviderID: "pg143"})
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			graph := sampleGraph()
			test.change(&graph)
			if err := graph.Validate(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("want %q error, got %v", test.want, err)
			}
		})
	}
}

func TestUsingResourcesRequiresExplicitOrderForMultipleConsumers(t *testing.T) {
	graph := sampleGraph()
	graph.Uses[0].Order = 0
	catalog := parseSample(t, graph)
	if consumers, err := catalog.UsingResources("pg143"); !errors.Is(err, ErrUsingResourceOrderUndefined) || consumers != nil {
		t.Fatalf("missing order yielded %v, %v", consumers, err)
	}
	graph.Uses[0].Order = graph.Uses[1].Order
	catalog = parseSample(t, graph)
	if _, err := catalog.UsingResources("pg143"); !errors.Is(err, ErrUsingResourceOrderUndefined) {
		t.Fatalf("duplicate order: %v", err)
	}
	graph.Uses = graph.Uses[:1]
	graph.Uses[0].Order = 0
	catalog = parseSample(t, graph)
	if consumers, err := catalog.UsingResources("pg143"); err != nil || !reflect.DeepEqual(consumers, []string{"finance"}) {
		t.Fatalf("single consumer = %v, %v", consumers, err)
	}
	if consumers, err := catalog.UsingResources("missing"); !errors.Is(err, ErrUnknownResource) || consumers != nil {
		t.Fatalf("unknown provider = %v, %v", consumers, err)
	}
}

func TestParseGraphRejectsUnknownFieldsAndVersion(t *testing.T) {
	if _, err := ParseGraph([]byte(`{"format_version":1,"format_version":2}`)); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
		t.Fatalf("duplicate graph field: %v", err)
	}
	if _, err := ParseGraph([]byte(`{"format_version":1,"surprise":true}`)); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unknown field accepted: %v", err)
	}
	graph := sampleGraph()
	graph.FormatVersion = 2
	if err := graph.Validate(); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("unsupported version accepted: %v", err)
	}
}
