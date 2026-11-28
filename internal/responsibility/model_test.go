package responsibility

import (
	"encoding/json"
	"reflect"
	"testing"
)

func fixture() (Config, Graph) {
	c := Config{Enabled: true, Chiefs: []string{"chief"}, Areas: []Area{{ID: "it", Name: "IT", RootID: "it-root"}, {ID: "redis", Name: "Redis", RootID: "redis-root", ParentID: "it"}, {ID: "finance", Name: "Finance", RootID: "fin-root"}}, Grants: []Grant{{AccountID: "it-admin", AreaID: "it", Descendants: true, View: true, Edit: true, Review: true, Publish: true, Delegate: true, Related: true}, {AccountID: "redis-editor", AreaID: "redis", View: true, Edit: true}}, Owners: map[string]map[string]string{"categories": {"db": "it"}, "layouts": {"layout": "it"}}, CategoryAccess: []CategoryAccess{{CategoryID: "db", AreaID: "redis"}}}
	g, _ := Parse([]byte(`{"format_version":1,"policy_semantics_version":6,"categories":[{"id":"db","name":"БД","access_types":[],"attributes":[]}],"resources":[{"id":"it-root","name":"IT","category_id":"db","requestable":false},{"id":"redis-root","name":"Redis","parent_id":"it-root","category_id":"db","requestable":false},{"id":"r","name":"Redis DB","parent_id":"redis-root","category_id":"db","requestable":true,"layout_id":"layout"},{"id":"fin-root","name":"SECRET FINANCE","category_id":"db","requestable":false},{"id":"f","name":"SECRET SALARY","parent_id":"fin-root","category_id":"db","requestable":true}],"people":[],"roles":[],"groups":[],"assignments":[],"memberships":[],"uses":[{"id":"u","consumer_id":"f","provider_id":"r"}],"layouts":[{"id":"layout","name":"Order","positions":[]}],"policies":[],"common_stages":[]}`))
	return c, g
}
func cloneGraph(g Graph) Graph { data, _ := json.Marshal(g); c, _ := Parse(data); return c }
func TestPartialSavePreservesHidden(t *testing.T) {
	c, g := fixture()
	view := cloneGraph(c.Project("redis-editor", g).Graph)
	for _, r := range Rows(view, "resources") {
		if ID(r, "id") == "r" {
			r["name"] = "Changed"
		}
	}
	result, err := c.ApplyView("redis-editor", g, view)
	if err != nil {
		t.Fatal(err)
	}
	if ID(index(result, "resources")["f"], "name") != "SECRET SALARY" {
		t.Fatal("hidden resource lost")
	}
	if ID(index(result, "resources")["r"], "name") != "Changed" {
		t.Fatal("edit not applied")
	}
	if !reflect.DeepEqual(result["uses"], g["uses"]) {
		t.Fatal("hidden edge changed")
	}
}
func TestHiddenGuessedIDDenied(t *testing.T) {
	c, g := fixture()
	v := cloneGraph(c.Project("redis-editor", g).Graph)
	v["resources"] = append(list(v["resources"]), map[string]any{"id": "f", "name": "Attack", "category_id": "db"})
	if _, err := c.ApplyView("redis-editor", g, v); err == nil {
		t.Fatal("guessed hidden ID accepted")
	}
}
func TestAncestorReadOnly(t *testing.T) {
	c, g := fixture()
	v := cloneGraph(c.Project("redis-editor", g).Graph)
	for _, r := range Rows(v, "resources") {
		if ID(r, "id") == "it-root" {
			r["name"] = "Attack"
		}
	}
	if _, err := c.ApplyView("redis-editor", g, v); err == nil {
		t.Fatal("ancestor edited")
	}
}
func TestDelegationCannotEscalate(t *testing.T) {
	c, _ := fixture()
	next := c
	next.Grants = append(append([]Grant{}, c.Grants...), Grant{AccountID: "other", AreaID: "finance", View: true, Edit: true})
	if err := c.AuthorizeConfigChange("it-admin", next); err == nil {
		t.Fatal("delegation crossed boundary")
	}
	next.Grants[len(next.Grants)-1].AreaID = "redis"
	if err := c.AuthorizeConfigChange("it-admin", next); err != nil {
		t.Fatal(err)
	}
	next.Grants[len(next.Grants)-1].AccountID = "it-admin"
	if err := c.AuthorizeConfigChange("it-admin", next); err == nil {
		t.Fatal("self escalation")
	}
}
func TestCrossAreaLinkRequiresBothReviews(t *testing.T) {
	c, g := fixture()
	next := cloneGraph(g)
	Rows(next, "uses")[0]["order"] = float64(1)
	areas := c.Affected(g, next)
	if !reflect.DeepEqual(areas, []string{"finance", "redis"}) {
		t.Fatalf("areas: %v", areas)
	}
}
func TestCategoryCreationRequiresSystemReview(t *testing.T) {
	c, g := fixture()
	next := cloneGraph(g)
	next["categories"] = append(list(next["categories"]), map[string]any{"id": "local-db", "name": "БД", "owner_area_id": "redis", "access_types": []any{}, "attributes": []any{}})
	if err := c.AuthorizeEdit("redis-editor", g, next); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.Affected(g, next), []string{"redis", "system"}) {
		t.Fatal(c.Affected(g, next))
	}
}
func TestPolicyScopeIntersectsCategoryAndSelection(t *testing.T) {
	c, g := fixture()
	p := map[string]any{"resource_scope": map[string]any{"root_id": "it-root", "mode": "selected", "selected_resource_ids": []any{"r"}}, "conditions": []any{map[string]any{"kind": "category_eq", "value": "warehouse"}}}
	if len(c.PolicyResources(g, p)) != 0 {
		t.Fatal("category ignored")
	}
	p["conditions"] = []any{}
	if !reflect.DeepEqual(c.PolicyResources(g, p), []string{"r"}) {
		t.Fatal("selected scope expanded")
	}
}
func TestNewGroupHasLocalOwner(t *testing.T) {
	c, g := fixture()
	n := cloneGraph(g)
	n["groups"] = append(list(n["groups"]), map[string]any{"id": "local-team", "name": "Team", "owner_area_id": "redis"})
	if err := c.AuthorizeEdit("redis-editor", g, n); err != nil {
		t.Fatal(err)
	}
	if len(Rows(c.Project("redis-editor", n).Graph, "groups")) != 1 {
		t.Fatal("owned unassigned group hidden")
	}
}

func TestCategoryProvisionRequiresOwnerAndDelegation(t *testing.T) {
	c, _ := fixture()
	next := c
	next.CategoryAccess = append(append([]CategoryAccess{}, c.CategoryAccess...), CategoryAccess{CategoryID: "db", AreaID: "finance"})
	if c.AuthorizeConfigChange("it-admin", next) == nil {
		t.Fatal("shared category outside delegation")
	}
	next.CategoryAccess[len(next.CategoryAccess)-1] = CategoryAccess{CategoryID: "db", AreaID: "it", Descendants: true}
	if err := c.AuthorizeConfigChange("it-admin", next); err != nil {
		t.Fatal(err)
	}
	if c.AuthorizeConfigChange("redis-editor", next) == nil {
		t.Fatal("nonowner shared category")
	}
}
func TestCategoryProvisionDoesNotImplicitlyInherit(t *testing.T) {
	c, _ := fixture()
	c.CategoryAccess = []CategoryAccess{{CategoryID: "db", AreaID: "it"}}
	if c.CategoryAllowed("redis-editor", "db", "redis") {
		t.Fatal("parent provision silently inherited")
	}
	c.CategoryAccess[0].Descendants = true
	if !c.CategoryAllowed("redis-editor", "db", "redis") {
		t.Fatal("explicit provision lost")
	}
}
func TestDeletedResourceRequiresProtectedOwnerReview(t *testing.T) {
	c, g := fixture()
	g["policies"] = []any{map[string]any{"id": "mandatory", "protected": true, "conditions": []any{map[string]any{"kind": "resource_eq", "value": "r"}}}}
	next := cloneGraph(g)
	rows := []any{}
	for _, r := range Rows(next, "resources") {
		if ID(r, "id") != "r" {
			rows = append(rows, r)
		}
	}
	next["resources"] = rows
	if !reflect.DeepEqual(c.Affected(g, next), []string{"redis", "system"}) {
		t.Fatal(c.Affected(g, next))
	}
}

func TestLocalPolicyOwnershipPersistsAndCannotExpand(t *testing.T) {
	c, g := fixture()
	next := cloneGraph(g)
	next["policies"] = []any{map[string]any{"id": "local", "name": "Local", "owner_area_id": "redis", "conditions": []any{map[string]any{"kind": "resource_eq", "value": "r"}}, "tasks": []any{}}}
	if err := c.AuthorizeEdit("redis-editor", g, next); err != nil {
		t.Fatal(err)
	}
	if len(c.Project("redis-editor", next).Readonly["policies"]) != 0 {
		t.Fatal("local policy became readonly")
	}
	edited := cloneGraph(next)
	Rows(edited, "policies")[0]["name"] = "Changed"
	if err := c.AuthorizeEdit("redis-editor", next, edited); err != nil {
		t.Fatal(err)
	}
	expanded := cloneGraph(next)
	Rows(expanded, "policies")[0]["conditions"] = []any{}
	if !reflect.DeepEqual(c.Affected(next, expanded), []string{"finance", "it", "redis"}) {
		t.Fatal(c.Affected(next, expanded))
	}
	forged := cloneGraph(next)
	Rows(forged, "policies")[0]["owner_area_id"] = "finance"
	if c.AuthorizeEdit("redis-editor", g, forged) == nil {
		t.Fatal("foreign policy owner forged")
	}
}
func TestMembershipChangesRequireGroupOwner(t *testing.T) {
	c, g := fixture()
	g["groups"] = []any{map[string]any{"id": "shared", "name": "Shared"}}
	g["assignments"] = []any{map[string]any{"id": "a", "resource_id": "r", "subject_kind": "group", "subject_id": "shared"}}
	next := cloneGraph(g)
	next["memberships"] = []any{map[string]any{"id": "m", "group_id": "shared", "person_id": "attacker"}}
	if c.AuthorizeEdit("redis-editor", g, next) == nil {
		t.Fatal("member changed globally owned group")
	}
	Rows(g, "groups")[0]["owner_area_id"] = "redis"
	Rows(next, "groups")[0]["owner_area_id"] = "redis"
	if err := c.AuthorizeEdit("redis-editor", g, next); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.Affected(g, next), []string{"redis"}) {
		t.Fatal(c.Affected(g, next))
	}
}

func TestNewResourceOwnerDoesNotFollowLaterMove(t *testing.T) {
	c, g := fixture()
	next := cloneGraph(g)
	next["resources"] = append(list(next["resources"]), map[string]any{"id": "new", "name": "New", "category_id": "db", "parent_id": "redis-root", "owner_area_id": "redis"})
	if err := c.AuthorizeEdit("redis-editor", g, next); err != nil {
		t.Fatal(err)
	}
	moved := cloneGraph(next)
	index(moved, "resources")["new"]["parent_id"] = "fin-root"
	if c.ResourceArea(moved, "new") != "redis" {
		t.Fatal("move changed authority")
	}
	if !reflect.DeepEqual(c.Affected(next, moved), []string{"finance", "redis"}) {
		t.Fatal(c.Affected(next, moved))
	}
	forged := cloneGraph(g)
	forged["resources"] = append(list(forged["resources"]), index(moved, "resources")["new"])
	if c.AuthorizeEdit("redis-editor", g, forged) == nil {
		t.Fatal("creation under foreign parent accepted")
	}
}

func TestPublishedLocalCategoryCanBeExplicitlyProvided(t *testing.T) {
	c, g := fixture()
	g["categories"] = append(list(g["categories"]), map[string]any{"id": "local", "name": "Local", "owner_area_id": "it"})
	next := c
	next.CategoryAccess = append(append([]CategoryAccess{}, c.CategoryAccess...), CategoryAccess{CategoryID: "local", AreaID: "redis"})
	if err := c.AuthorizeConfigChange("it-admin", next, g); err != nil {
		t.Fatal(err)
	}
	if c.AuthorizeConfigChange("redis-editor", next, g) == nil {
		t.Fatal("category provided by nonowner")
	}
}
