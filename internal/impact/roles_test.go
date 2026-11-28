package impact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
)

func roleTestGraph() catalog.Graph {
	return catalog.Graph{FormatVersion: 1, PolicySemanticsVersion: 3,
		Categories: []catalog.Category{{ID: "database", Name: "Database", AccessTypes: []catalog.Named{{ID: "read", Name: "Read"}}, Attributes: []catalog.AttributeDefinition{{ID: "dbms", Name: "DBMS", Kind: "string"}}}},
		Resources:  []catalog.Resource{{ID: "root", Name: "Root", CategoryID: "database"}, {ID: "redis-a", Name: "Redis A", CategoryID: "database", ParentID: "root", Requestable: true, Attributes: map[string]json.RawMessage{"dbms": json.RawMessage(`"redis"`)}}, {ID: "redis-b", Name: "Redis B", CategoryID: "database", ParentID: "root", Requestable: true, Attributes: map[string]json.RawMessage{"dbms": json.RawMessage(`"redis"`)}}, {ID: "pg", Name: "Postgres", CategoryID: "database", ParentID: "root", Requestable: true, Attributes: map[string]json.RawMessage{"dbms": json.RawMessage(`"postgres"`)}}, {ID: "no-attr", Name: "No attr", CategoryID: "database", ParentID: "root", Requestable: true}, {ID: "crm", Name: "CRM", CategoryID: "database"}, {ID: "billing", Name: "Billing", CategoryID: "database"}},
		Roles:      []catalog.Named{{ID: "owner", Name: "Owner"}, {ID: "security", Name: "Security"}, {ID: "unused", Name: "Unused"}}, People: []catalog.Named{{ID: "anna", Name: "Anna"}, {ID: "boris", Name: "Boris"}}, Groups: []catalog.Named{{ID: "ops", Name: "Ops"}, {ID: "empty", Name: "Empty"}}, Memberships: []catalog.Membership{{ID: "m1", GroupID: "ops", PersonID: "anna"}},
		Assignments: []catalog.Assignment{{ID: "a1", ResourceID: "redis-a", RoleID: "owner", SubjectKind: "person", SubjectID: "anna"}, {ID: "a2", ResourceID: "redis-a", RoleID: "owner", SubjectKind: "group", SubjectID: "ops"}, {ID: "a3", ResourceID: "redis-b", RoleID: "owner", SubjectKind: "group", SubjectID: "empty"}, {ID: "a4", ResourceID: "redis-a", RoleID: "security", SubjectKind: "group", SubjectID: "empty"}, {ID: "a5", ResourceID: "redis-a", RoleID: "security", SubjectKind: "person", SubjectID: "boris"}, {ID: "a6", ResourceID: "crm", RoleID: "owner", SubjectKind: "person", SubjectID: "boris"}},
		Uses:        []catalog.Use{{ID: "u1", ProviderID: "redis-a", ConsumerID: "crm", Order: 1}, {ID: "u2", ProviderID: "redis-a", ConsumerID: "billing", Order: 2}}}
}
func inspectRoleTest(t *testing.T, g catalog.Graph, p catalog.Policy, source string) RoleReport {
	t.Helper()
	data, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	e, err := pbac.NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	result, err := InspectRoles(context.Background(), data, p, source, e)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func roleCoverage(t *testing.T, r RoleReport, id string) RoleCoverage {
	t.Helper()
	for _, c := range r.Roles {
		if c.ID == id {
			return c
		}
	}
	t.Fatal("missing role", id)
	return RoleCoverage{}
}
func redisRolePolicy() catalog.Policy {
	return catalog.Policy{Conditions: []catalog.Condition{{Kind: "resource_attr_eq", Attribute: "dbms", Value: json.RawMessage(`"redis"`)}, {Kind: "access_eq", Value: json.RawMessage(`"read"`)}}, ResourceScope: &catalog.ResourceScope{RootID: "root", Mode: "subtree"}}
}
func TestRoleReportCountsActualPeopleAcrossFilteredArea(t *testing.T) {
	g := roleTestGraph()
	before, _ := json.Marshal(g)
	r := inspectRoleTest(t, g, redisRolePolicy(), "target")
	if !r.Complete || r.TargetCount != 2 || r.ExactResourceID != "" {
		t.Fatal(r)
	}
	owner := roleCoverage(t, r, "owner")
	if owner.CoveredTargets != 1 || owner.ExaminedTargets != 2 || owner.Details[0].PeopleCount != 1 || owner.Details[1].Code != "empty_group" {
		t.Fatal(owner)
	}
	if roleCoverage(t, r, "security").CoveredTargets != 1 || roleCoverage(t, r, "unused").CoveredTargets != 0 {
		t.Fatal(r)
	}
	if len(roleCoverage(t, r, "security").Details[0].EmptyGroupIDs) != 1 {
		t.Fatal("lost mixed empty group warning")
	}
	after, _ := json.Marshal(g)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("research mutated graph")
	}
}
func TestRoleReportSeparatesTargetFromEveryConsumer(t *testing.T) {
	p := catalog.Policy{Conditions: []catalog.Condition{{Kind: "resource_eq", Value: json.RawMessage(`"redis-a"`)}}}
	g := roleTestGraph()
	r := inspectRoleTest(t, g, p, "reverse_uses")
	c := roleCoverage(t, r, "owner")
	if r.ExactResourceID != "redis-a" || r.TargetCount != 1 || r.BindingCount != 2 || c.CoveredBindings != 1 || c.CoveredTargets != 0 {
		t.Fatal(r)
	}
	if roleCoverage(t, r, "security").CoveredBindings != 0 {
		t.Fatal("target role leaked to consumers")
	}
	g.Uses[0].Order = 0
	r = inspectRoleTest(t, g, p, "reverse_uses")
	if len(r.UnorderedTargets) != 1 {
		t.Fatal(r)
	}
	g.Uses = nil
	r = inspectRoleTest(t, g, p, "reverse_uses")
	if len(r.NoUsingTargets) != 1 || roleCoverage(t, r, "owner").CoveredTargets != 0 {
		t.Fatal(r)
	}
}
func TestRoleReportScopeSelectionGrowthAndNoInheritance(t *testing.T) {
	g := roleTestGraph()
	g.Assignments = append(g.Assignments, catalog.Assignment{ID: "root-owner", ResourceID: "root", RoleID: "unused", SubjectKind: "person", SubjectID: "anna"})
	p := redisRolePolicy()
	p.ResourceScope.ExcludedResourceIDs = []string{"redis-b"}
	r := inspectRoleTest(t, g, p, "target")
	if r.TargetCount != 1 || roleCoverage(t, r, "unused").CoveredTargets != 0 {
		t.Fatal(r)
	}
	p.ResourceScope = &catalog.ResourceScope{RootID: "root", Mode: "selected", SelectedResourceIDs: []string{"redis-a"}}
	r = inspectRoleTest(t, g, p, "target")
	if r.ExactResourceID != "redis-a" {
		t.Fatal(r)
	}
	g.Resources = append(g.Resources, catalog.Resource{ID: "new-redis", Name: "New", CategoryID: "database", ParentID: "root", Requestable: true, Attributes: map[string]json.RawMessage{"dbms": json.RawMessage(`"redis"`)}})
	if inspectRoleTest(t, g, p, "target").TargetCount != 1 {
		t.Fatal("fixed selection grew")
	}
	p.ResourceScope = &catalog.ResourceScope{RootID: "root", Mode: "subtree"}
	r = inspectRoleTest(t, g, p, "target")
	if r.TargetCount != 3 {
		t.Fatal("dynamic area did not grow")
	}
	g.Resources[len(g.Resources)-1].ParentID = ""
	if inspectRoleTest(t, g, p, "target").TargetCount != 2 {
		t.Fatal("moved resource remained inside")
	}
	p.ResourceScope.ExcludedSubtreeIDs = []string{"redis-a"}
	if inspectRoleTest(t, g, p, "target").TargetCount != 1 {
		t.Fatal("branch exclusion lost")
	}
}
func TestRoleReportChangesWithMembershipAndPotentialRequest(t *testing.T) {
	g := roleTestGraph()
	p := redisRolePolicy()
	p.Tasks = []catalog.PolicyTask{{ID: "unfinished"}}
	p.Conditions = append(p.Conditions, catalog.Condition{Kind: "duration_gt", Value: json.RawMessage(`30`)})
	r := inspectRoleTest(t, g, p, "target")
	if r.TargetCount != 2 {
		t.Fatal("request predicate removed potential resources")
	}
	g.Memberships = append(g.Memberships, catalog.Membership{ID: "m2", GroupID: "empty", PersonID: "boris"})
	r = inspectRoleTest(t, g, p, "target")
	if roleCoverage(t, r, "owner").CoveredTargets != 2 {
		t.Fatal("membership not reflected")
	}
}
func TestRoleReportHonestLimitsCancellationAndInvalidReferences(t *testing.T) {
	g := roleTestGraph()
	g.Roles = nil
	for i := 0; i < 257; i++ {
		g.Roles = append(g.Roles, catalog.Named{ID: fmt.Sprint("role-", i), Name: "Role"})
	}
	g.Assignments = nil
	r := inspectRoleTest(t, g, redisRolePolicy(), "target")
	if r.Complete || len(r.Roles) != 256 {
		t.Fatal("role limit claimed complete")
	}
	g = roleTestGraph()
	g.Resources = nil
	g.Assignments = nil
	g.Uses = nil
	for i := 0; i < 4097; i++ {
		g.Resources = append(g.Resources, catalog.Resource{ID: fmt.Sprint("r", i), Name: "R", CategoryID: "database", Requestable: true})
	}
	r = inspectRoleTest(t, g, catalog.Policy{}, "target")
	if r.Complete || r.TargetCount != 4096 || r.DetailsComplete {
		t.Fatal("area/details limit claimed complete")
	}
	g = roleTestGraph()
	data, _ := json.Marshal(g)
	e, _ := pbac.NewEvaluator(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := InspectRoles(ctx, data, redisRolePolicy(), "target", e); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, source := range []string{"other", "target"} {
		p := redisRolePolicy()
		p.Conditions = []catalog.Condition{{Kind: "resource_eq", Value: json.RawMessage(`"missing"`)}}
		if _, err := InspectRoles(context.Background(), data, p, source, e); err == nil {
			t.Fatal("invalid accepted")
		}
	}
}
