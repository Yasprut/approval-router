package integration

import (
	"encoding/json"
	"testing"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/responsibility"
)

func raw(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

func TestOpaqueAncestorDoesNotExposeItsNativeResource(t *testing.T) {
	source := testSource()
	p, err := Build(emptyState(), source, initialBatch())
	if err != nil {
		t.Fatal(err)
	}
	state := applyPlan(emptyState(), p)
	root, _ := state.external(source.ID, "resource", "root")
	child, _ := state.external(source.ID, "resource", "db-742")
	state.Authority.Config = responsibility.Config{Enabled: true, Chiefs: []string{"admin"}, Areas: []responsibility.Area{{ID: "team", Name: "Team", RootID: child.ID}}, Grants: []responsibility.Grant{{AccountID: source.AccountID, AreaID: "team", View: true, Edit: true, Publish: true}}, Owners: map[string]map[string]string{"resources": {child.ID: "team", root.ID: "system"}}}
	if referenceVisible(state, source, "resource", root.ID) {
		t.Fatal("opaque ancestor exposed as a readable native resource")
	}
	if !referenceVisible(state, source, "resource", child.ID) {
		t.Fatal("own visible child was hidden")
	}
}
func emptyState() State {
	var s State
	_ = json.Unmarshal([]byte(`{"format_version":1,"policy_semantics_version":6,"categories":[],"resources":[],"people":[],"groups":[],"roles":[],"memberships":[],"assignments":[],"uses":[]}`), &s.Graph)
	return s
}
func testSource() Source {
	return Source{ID: "cmdb", Name: "CMDB", AccountID: "integration", OwnerAreaID: "system", AllowRootCreation: true}
}
func categoryInput() any {
	return map[string]any{"name": "Базы данных", "access_types": []Named{{ID: "read", Name: "Чтение"}}, "attribute_definitions": []AttributeDefinition{{ID: "environment", Name: "Среда", Type: "string", AllowedValues: []string{"dev", "prod"}}}}
}
func resourceInput(parent *Reference) ResourceData {
	return ResourceData{Name: "PostgreSQL", Category: Reference{ExternalID: "database"}, Parent: parent, Requestable: true, Attributes: map[string]json.RawMessage{"environment": raw("prod")}, Responsibles: []Responsible{}}
}
func initialBatch() Batch {
	return Batch{ClientRequestID: "initial", Items: []Item{
		{ItemID: "child", Kind: "resource", Action: "create", ExternalID: "db-742", Data: raw(resourceInput(&Reference{ExternalID: "root"}))},
		{ItemID: "category", Kind: "category", Action: "create", ExternalID: "database", Data: raw(categoryInput())},
		{ItemID: "root", Kind: "resource", Action: "create", ExternalID: "root", Data: raw(resourceInput(nil))},
	}}
}
func applyPlan(s State, p Plan) State {
	s.Graph = p.Graph
	s.Entities = append(s.Entities, p.Creates...)
	for i := range s.Entities {
		for _, r := range p.Results {
			if r.ID == s.Entities[i].ID {
				s.Entities[i].Revision = r.Revision
				s.Entities[i].Deleted = r.Effect == "deleted"
			}
		}
	}
	return s
}
func expectCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %s, got success", code)
	}
	p := asProblem(err)
	if p.Code != code {
		t.Fatalf("expected %s, got %#v", code, p)
	}
}

func TestBatchBuildResolvesForwardReferencesAndKeepsOriginal(t *testing.T) {
	before := emptyState()
	p, err := Build(before, testSource(), initialBatch())
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Graph.Resources) != 2 || len(p.Graph.Categories) != 1 || len(p.Creates) != 3 {
		t.Fatalf("bad plan: %+v", p)
	}
	if len(before.Graph.Resources) != 0 || len(before.Entities) != 0 {
		t.Fatal("validation mutated the input snapshot")
	}
	child := p.Graph.Resources[0]
	if child.ParentID == "" || child.CategoryID == "" {
		t.Fatal("forward references not resolved")
	}
}
func TestInputCannotGrantRightsAndCannotExpandSourceRoots(t *testing.T) {
	source := testSource()
	state := emptyState()
	batch := initialBatch()
	var resource map[string]any
	_ = json.Unmarshal(batch.Items[0].Data, &resource)
	resource["owner_area_id"] = "foreign"
	batch.Items[0].Data = raw(resource)
	_, err := Build(state, source, batch)
	expectCode(t, err, "INVALID_REQUEST")
	source.AllowRootCreation = false
	source.AllowedRootIDs = []string{"some-other-root"}
	_, err = Build(state, source, initialBatch())
	expectCode(t, err, "FORBIDDEN")
}
func TestResourcePatchPreservesAssignmentsAndCategoryPatchPreservesDictionary(t *testing.T) {
	source := testSource()
	p, err := Build(emptyState(), source, initialBatch())
	if err != nil {
		t.Fatal(err)
	}
	state := applyPlan(emptyState(), p)
	child, _ := state.external(source.ID, "resource", "db-742")
	state.Graph.People = []catalog.Named{{ID: "alice", Name: "Alice"}}
	state.Graph.Roles = []catalog.Named{{ID: "owner", Name: "Owner"}}
	state.Graph.Assignments = []catalog.Assignment{{ID: "handmade-id", ResourceID: child.ID, RoleID: "owner", SubjectKind: "person", SubjectID: "alice"}}
	patch := Batch{ClientRequestID: "rename", Items: []Item{{ItemID: "patch", Kind: "resource", Action: "update", ID: child.ID, ExpectedRevision: 1, Data: raw(map[string]any{"name": "Новое имя"})}}}
	updated, err := Build(state, source, patch)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Graph.Assignments) != 1 || updated.Graph.Assignments[0].ID != "handmade-id" {
		t.Fatal("PATCH name changed untouched assignments")
	}
	cat, _ := state.external(source.ID, "category", "database")
	state.Graph.Categories[0].Attributes[0].RestrictValues = false
	patch.Items = []Item{{ItemID: "patch", Kind: "category", Action: "update", ID: cat.ID, ExpectedRevision: 1, Data: raw(map[string]any{"name": "Название категории"})}}
	updated, err = Build(state, source, patch)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Graph.Categories[0].Attributes[0].Values) != 2 || updated.Graph.Categories[0].Attributes[0].RestrictValues {
		t.Fatal("PATCH name changed the old open dictionary")
	}
}
func TestInvalidAttributesStaleRevisionAndDependenciesAreRejected(t *testing.T) {
	source := testSource()
	p, err := Build(emptyState(), source, initialBatch())
	if err != nil {
		t.Fatal(err)
	}
	state := applyPlan(emptyState(), p)
	child, _ := state.external(source.ID, "resource", "db-742")
	root, _ := state.external(source.ID, "resource", "root")
	cases := []struct {
		name, code string
		item       Item
	}{
		{"invalid attribute", "INVALID_GRAPH", Item{ItemID: "x", Kind: "resource", Action: "update", ID: child.ID, ExpectedRevision: 1, Data: raw(map[string]any{"attributes": map[string]string{"environment": "wrong"}})}},
		{"stale revision", "REVISION_CONFLICT", Item{ItemID: "x", Kind: "resource", Action: "update", ID: child.ID, ExpectedRevision: 2, Data: raw(map[string]any{"name": "new"})}},
		{"parent has child", "DEPENDENCIES_EXIST", Item{ItemID: "x", Kind: "resource", Action: "delete", ID: root.ID, ExpectedRevision: 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Build(state, source, Batch{ClientRequestID: "check", Items: []Item{c.item}})
			expectCode(t, err, c.code)
		})
	}
	foreign := source
	foreign.ID = "foreign"
	_, err = Build(state, foreign, Batch{ClientRequestID: "foreign", Items: []Item{{ItemID: "x", Kind: "resource", Action: "update", ID: child.ID, ExpectedRevision: 1, Data: raw(map[string]any{"name": "stolen"})}}})
	expectCode(t, err, "NOT_FOUND")
}
