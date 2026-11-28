package impact

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/pbac"
)

func routeResearchFixture(t *testing.T) (catalog.Graph, *pbac.Evaluator) {
	t.Helper()
	raw, err := os.ReadFile("../../examples/common-requirements/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var g catalog.Graph
	if err = json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	e, err := pbac.NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return g, e
}

func researchConditions(kind, value string) []catalog.Condition {
	return []catalog.Condition{{Kind: kind, Value: json.RawMessage(value)}}
}

func TestRouteContextRequiresOneJointRequestAndPreservesUnknown(t *testing.T) {
	g, e := routeResearchFixture(t)
	g.Layouts[0].Conditions = append(g.Layouts[0].Conditions, catalog.Condition{Kind: "duration_lte", Value: json.RawMessage(`30`)})
	g.Policies = append(g.Policies,
		catalog.Policy{ID: "migration", Conditions: researchConditions("purpose_eq", `"migration"`)},
		catalog.Policy{ID: "invalid", Conditions: researchConditions("duration_lte", `"unfinished"`)},
	)
	raw, _ := json.Marshal(g)
	r, err := InspectRouteContext(context.Background(), raw, RouteContextSelection{LayoutID: "redis-local", AccessID: "read"}, e)
	if err != nil {
		t.Fatal(err)
	}
	l := r.Layouts[0]
	statuses := map[string]Compatibility{}
	for _, p := range l.Policies {
		statuses[p.PolicyID] = p
	}
	if statuses["db-security"].Status != "incompatible" || statuses["pg-check"].Status != "incompatible" || statuses["db-owner"].Status != "compatible" {
		t.Fatalf("joint duration/static predicates: %+v", l)
	}
	if statuses["migration"].Witness == nil || statuses["migration"].Witness.Purpose != "migration" || statuses["invalid"].Status != "unknown" || r.Complete {
		t.Fatalf("witness and unfinished conditions: %+v", r)
	}
	// Invalid roles/actions are not applicability predicates. No people are resolved.
	g.Policies[0].Tasks[0].RoleID = ""
	changed, _ := json.Marshal(g)
	next, err := InspectRouteContext(context.Background(), changed, r.Selection, e)
	if err != nil || next.Layouts[0].Policies[0].Status != "compatible" || next.InputFingerprint == r.InputFingerprint {
		t.Fatalf("actions/fingerprint: %+v %v", next, err)
	}
}

func TestRouteContextPurposesScopesAndMissingAssignments(t *testing.T) {
	g, e := routeResearchFixture(t)
	g.Layouts[0].Conditions = append(g.Layouts[0].Conditions, catalog.Condition{Kind: "purpose_in", Value: json.RawMessage(`["support","migration"]`)})
	g.Policies = append(g.Policies,
		catalog.Policy{ID: "different-purpose", Conditions: researchConditions("purpose_eq", `"audit"`)},
		catalog.Policy{ID: "selected", ResourceScope: &catalog.ResourceScope{RootID: "root", Mode: "selected", SelectedResourceIDs: []string{"postgres"}}},
		catalog.Policy{ID: "excluded", ResourceScope: &catalog.ResourceScope{RootID: "root", Mode: "subtree", ExcludedResourceIDs: []string{"redis"}}},
		catalog.Policy{ID: "subtree", ResourceScope: &catalog.ResourceScope{RootID: "root", Mode: "subtree"}},
	)
	g.Assignments = nil
	raw, _ := json.Marshal(g)
	r, err := InspectRouteContext(context.Background(), raw, RouteContextSelection{LayoutID: "redis-local"}, e)
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[string]string{}
	for _, p := range r.Layouts[0].Policies {
		statuses[p.PolicyID] = p.Status
	}
	if !r.Complete || statuses["different-purpose"] != "incompatible" || statuses["selected"] != "incompatible" || statuses["excluded"] != "incompatible" || statuses["subtree"] != "compatible" || statuses["db-owner"] != "compatible" || len(r.AssignmentWarnings["db-owner"]) == 0 {
		t.Fatalf("joint purpose/scope/assignments: %+v", r)
	}
	// Policy editor must research the same request for layout + edited policy + neighbor.
	r, err = InspectRouteContext(context.Background(), raw, RouteContextSelection{PolicyID: "different-purpose", ResourceID: "redis"}, e)
	if err != nil || r.Layouts[0].Status != "incompatible" {
		t.Fatalf("policy view: %+v %v", r, err)
	}
}

func TestRouteContextBoundedSearchDoesNotHideUnwitnessedPolicies(t *testing.T) {
	g, e := routeResearchFixture(t)
	raw, _ := json.Marshal(g)
	r, err := inspectRouteContext(context.Background(), raw, RouteContextSelection{LayoutID: "redis-local"}, e, 1)
	if err != nil || r.Complete {
		t.Fatalf("budget: %+v %v", r, err)
	}
	for _, p := range r.Layouts[0].Policies {
		if p.PolicyID == "db-security" && (p.Status != "unknown" || p.Complete) {
			t.Fatal("bounded dynamic search falsely proves disjointness", p)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := InspectRouteContext(cancelled, raw, r.Selection, e); err == nil {
		t.Fatal("cancelled research must not look complete")
	}
	if _, err := InspectRouteContext(context.Background(), raw, RouteContextSelection{LayoutID: "redis-local", AccessID: "unfinished-access"}, e); err == nil {
		t.Fatal("invalid view field must not prove incompatibility")
	}
}

func TestRouteContextContradictionsAndAllDynamicRepresentatives(t *testing.T) {
	g, e := routeResearchFixture(t)
	g.Layouts[0].Conditions = append(g.Layouts[0].Conditions, catalog.Condition{Kind: "duration_gt", Value: json.RawMessage(`4294967294`)})
	g.Policies = append(g.Policies, catalog.Policy{ID: "max", Conditions: researchConditions("duration_gte", `4294967295`)})
	raw, _ := json.Marshal(g)
	r, err := InspectRouteContext(context.Background(), raw, RouteContextSelection{LayoutID: "redis-local"}, e)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range r.Layouts[0].Policies {
		if p.PolicyID == "max" && (p.Witness == nil || *p.Witness.DurationDays != 4294967295) {
			t.Fatal("missing uint32 endpoint", p)
		}
	}
	g.Layouts[0].Conditions = append(g.Layouts[0].Conditions, catalog.Condition{Kind: "duration_lte", Value: json.RawMessage(`30`)})
	raw, _ = json.Marshal(g)
	r, err = InspectRouteContext(context.Background(), raw, r.Selection, e)
	if err != nil || r.Layouts[0].Status != "incompatible" || !r.Layouts[0].Complete {
		t.Fatalf("contradictory layout: %+v %v", r, err)
	}
	plan, err := BuildPlan(g, g, "requester", MaxScenarios, false)
	if err != nil || plan.Durations[0] != nil {
		t.Fatal("absent duration lost", err)
	}
	seenEmpty, seenOther := false, false
	for _, purpose := range plan.Purposes {
		seenEmpty = seenEmpty || purpose == ""
		seenOther = seenOther || purpose == "__impact_other__"
	}
	if !seenEmpty || !seenOther {
		t.Fatal("empty/other purposes lost", plan.Purposes)
	}
}

func TestRouteContextExplicitAttributesAndDisabledAccess(t *testing.T) {
	g, e := routeResearchFixture(t)
	g.Categories[0].Attributes = []catalog.AttributeDefinition{{ID: "risk", Name: "Risk", Kind: "integer"}, {ID: "env", Name: "Environment", Kind: "string"}, {ID: "flag", Name: "Flag", Kind: "boolean"}}
	g.Resources[1].Attributes = map[string]json.RawMessage{"risk": json.RawMessage(`9007199254740991`), "env": json.RawMessage(`"production"`), "flag": json.RawMessage(`false`)}
	for _, tc := range []struct{ id, kind, attr, value, want string }{
		{"eq", "resource_attr_eq", "risk", "9007199254740991", "compatible"},
		{"gte", "resource_attr_gte", "risk", "9007199254740991", "compatible"},
		{"lte", "resource_attr_lte", "risk", "9007199254740990", "incompatible"},
		{"set", "resource_attr_in", "env", `["development","production"]`, "compatible"},
		{"present", "resource_attr_present", "flag", "null", "compatible"},
		{"absent", "resource_attr_absent", "flag", "null", "incompatible"},
	} {
		g.Policies = append(g.Policies, catalog.Policy{ID: tc.id, Conditions: []catalog.Condition{{Kind: tc.kind, Attribute: tc.attr, Value: json.RawMessage(tc.value)}}})
	}
	raw, _ := json.Marshal(g)
	r, err := InspectRouteContext(context.Background(), raw, RouteContextSelection{LayoutID: "redis-local"}, e)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"eq": "compatible", "gte": "compatible", "lte": "incompatible", "set": "compatible", "present": "compatible", "absent": "incompatible"}
	for _, p := range r.Layouts[0].Policies {
		if status, ok := want[p.PolicyID]; ok && p.Status != status {
			t.Fatal(p.PolicyID, p.Status, status)
		}
	}
	// Explicit attributes on the parent must not become Redis attributes.
	g.Resources[0].Attributes = g.Resources[1].Attributes
	g.Resources[0].CategoryID = "db"
	g.Resources[1].Attributes = nil
	raw, _ = json.Marshal(g)
	r, err = InspectRouteContext(context.Background(), raw, r.Selection, e)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range r.Layouts[0].Policies {
		if p.PolicyID == "present" && p.Status != "incompatible" || p.PolicyID == "absent" && p.Status != "compatible" {
			t.Fatal("inherited attributes", p)
		}
	}
	g.Resources[1].DisabledAccessTypeIDs = []string{"read"}
	raw, _ = json.Marshal(g)
	r, err = InspectRouteContext(context.Background(), raw, r.Selection, e)
	if err != nil || r.Layouts[0].Status != "incompatible" || !r.Layouts[0].Complete {
		t.Fatalf("disabled access: %+v %v", r, err)
	}
}
