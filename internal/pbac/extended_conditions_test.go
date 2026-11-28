package pbac

import (
	"approvalrouter/internal/catalog"
	"context"
	"encoding/json"
	"testing"
)

// Each case checks the real OPA predicates, static scope, brief indexed
// evaluation and field diagnostics on the same validated version-2 catalog.
func TestExtendedConditionsBoundariesAndPresence(t *testing.T) {
	ctx := context.Background()
	e, err := NewEvaluator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n0, n30, n31 := uint32(1), uint32(30), uint32(31)
	cases := []struct {
		kind, value, attribute, stored, purpose string
		days                                    *uint32
		want                                    bool
	}{
		{"access_in", `["read","write"]`, "", "", "", nil, true},
		{"purpose_in", `["audit","support"]`, "", "", "audit", nil, true},
		{"purpose_in", `["audit","support"]`, "", "", "other", nil, false},
		{"duration_gte", `30`, "", "", "", &n30, true}, {"duration_gte", `30`, "", "", "", &n0, false},
		{"duration_lte", `30`, "", "", "", &n30, true}, {"duration_lte", `30`, "", "", "", &n31, false},
		{"duration_lte", `30`, "", "", "", nil, false},
		{"resource_attr_gte", `9007199254740991`, "number", `9007199254740991`, "", nil, true},
		{"resource_attr_gte", `9007199254740991`, "number", `9007199254740990`, "", nil, false},
		{"resource_attr_lte", `-9007199254740991`, "number", `-9007199254740991`, "", nil, true},
		{"resource_attr_lte", `0`, "number", "", "", nil, false},
		{"resource_attr_in", `["high","critical"]`, "text", `"critical"`, "", nil, true},
		{"resource_attr_in", `["high","critical"]`, "text", "", "", nil, false},
		{"resource_attr_present", `null`, "number", `0`, "", nil, true},
		{"resource_attr_present", `null`, "flag", `false`, "", nil, true},
		{"resource_attr_present", `null`, "text", `""`, "", nil, true},
		{"resource_attr_present", `null`, "text", "", "", nil, false},
		{"resource_attr_absent", `null`, "text", "", "", nil, true},
		{"resource_attr_absent", `null`, "flag", `false`, "", nil, false},
	}
	for _, c := range cases {
		t.Run(c.kind+"/"+c.value+"/"+c.stored, func(t *testing.T) {
			g := catalog.Graph{FormatVersion: 1, PolicySemanticsVersion: 2, Categories: []catalog.Category{{ID: "category", Name: "Category", AccessTypes: []catalog.Named{{ID: "read", Name: "Read"}, {ID: "write", Name: "Write"}}, Attributes: []catalog.AttributeDefinition{{ID: "number", Name: "Number", Kind: "integer"}, {ID: "text", Name: "Text", Kind: "string"}, {ID: "flag", Name: "Flag", Kind: "boolean"}}}}, Resources: []catalog.Resource{{ID: "resource", Name: "Resource", CategoryID: "category", Requestable: true, Attributes: map[string]json.RawMessage{}}}, Roles: []catalog.Named{{ID: "owner", Name: "Owner"}}, Layouts: []catalog.Layout{{ID: "layout", Name: "Layout", Positions: []catalog.Position{{ID: "position", Kind: "parallel"}}}}, Policies: []catalog.Policy{{ID: "policy", Name: "Policy", Conditions: []catalog.Condition{{Kind: c.kind, Attribute: c.attribute, Value: json.RawMessage(c.value)}}, Tasks: []catalog.PolicyTask{{ID: "task", Position: "position", Source: "target", RoleID: "owner", Mode: "any_one"}}}}}
			if c.stored != "" {
				g.Resources[0].Attributes[c.attribute] = json.RawMessage(c.stored)
			}
			raw, _ := json.Marshal(g)
			parsed, err := catalog.ParseGraph(raw)
			if err != nil {
				t.Fatal(err)
			}
			req := Request{ResourceID: "resource", Access: "read", Purpose: c.purpose, DurationDays: c.days}
			full, err := e.EvaluateGraph(ctx, "version", parsed, req)
			if err != nil {
				t.Fatal(err)
			}
			brief, err := e.EvaluateGraphBrief(ctx, "version", parsed, req)
			if err != nil {
				t.Fatal(err)
			}
			if (len(full.MatchedPolicyIDs) > 0) != c.want || (len(brief.MatchedPolicyIDs) > 0) != c.want {
				t.Fatalf("full=%+v brief=%+v want=%v", full, brief, c.want)
			}
			actual, err := e.ResearchPolicies(ctx, parsed, g.Policies, req, false)
			if err != nil || (len(actual) > 0) != c.want {
				t.Fatalf("condition research=%v err=%v", actual, err)
			}
			potential, err := e.PotentialPolicyIDs(ctx, parsed, req.ResourceID, req.Access)
			if err != nil {
				t.Fatal(err)
			}
			dynamic := c.kind == "purpose_in" || c.kind == "duration_gte" || c.kind == "duration_lte"
			if (len(potential) > 0) != (dynamic || c.want) {
				t.Fatalf("potential=%v", potential)
			}
			if !c.want && c.attribute != "" && c.stored == "" && full.PolicyChecks[0].FailedConditions[0].Reason != "attribute_missing" {
				t.Fatal(full.PolicyChecks)
			}
		})
	}
}
