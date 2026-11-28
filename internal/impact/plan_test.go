package impact

import (
	"approvalrouter/internal/catalog"
	"encoding/json"
	"testing"
)

func TestUnionBoundariesCombinationsAndLimits(t *testing.T) {
	g := catalog.Graph{Categories: []catalog.Category{{ID: "c", AccessTypes: []catalog.Named{{ID: "read"}, {ID: "write"}}}}, Resources: []catalog.Resource{{ID: "r", CategoryID: "c", Requestable: true, DisabledAccessTypeIDs: []string{"write"}}}, Layouts: []catalog.Layout{{Conditions: []catalog.Condition{{Kind: "duration_gt", Value: json.RawMessage(`30`)}}}}, Policies: []catalog.Policy{{Conditions: []catalog.Condition{{Kind: "purpose_eq", Value: json.RawMessage(`"audit"`)}}}}}
	next := g
	next.Resources = []catalog.Resource{{ID: "new", CategoryID: "c", Requestable: true}}
	plan, err := BuildPlan(g, next, "person", MaxScenarios, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Pairs) != 3 || plan.TotalScenarios != 90 || len(plan.Scenarios) != 90 {
		t.Fatal(plan)
	}
	seen := map[string]bool{}
	for _, s := range plan.Scenarios {
		if s.Request.ResourceID == "r" && s.Request.Purpose == "audit" && s.Request.DurationDays != nil {
			seen[string(rune(*s.Request.DurationDays))] = true
		}
	}
	for _, n := range []uint32{29, 30, 31} {
		if !seen[string(rune(n))] {
			t.Fatal("missing boundary", n)
		}
	}
	for _, p := range plan.Pairs {
		if p.ResourceID == "r" && (!p.Before || p.After) {
			t.Fatal(p)
		}
		if p.ResourceID == "new" && (p.Before || !p.After) {
			t.Fatal(p)
		}
	}
	small, err := BuildPlan(g, next, "person", 2, true)
	if err != nil || len(small.Scenarios) != 2 || small.TotalScenarios != 90 {
		t.Fatal(small, err)
	}
	if small.Scenarios[0].Request.ResourceID == small.Scenarios[1].Request.ResourceID && small.Scenarios[0].Request.AccessTypeID == small.Scenarios[1].Request.AccessTypeID {
		t.Fatal("pair coverage must precede boundary expansion")
	}
}

func TestFocusedPlanIncludesNewBoundariesAndAllPurposes(t *testing.T) {
	g := catalog.Graph{Categories: []catalog.Category{{ID: "c", AccessTypes: []catalog.Named{{ID: "read"}}}}, Resources: []catalog.Resource{{ID: "r", CategoryID: "c", Requestable: true}, {ID: "other", CategoryID: "c", Requestable: true}}, Policies: []catalog.Policy{{Conditions: []catalog.Condition{{Kind: "duration_lte", Value: json.RawMessage(`30`)}, {Kind: "purpose_in", Value: json.RawMessage(`["audit","support"]`)}}}}}
	plan, err := BuildPlanForPairs(g, g, "person", MaxScenarios, false, []Pair{{ResourceID: "r", AccessID: "read"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Pairs) != 1 || len(plan.Purposes) != 4 || len(plan.Durations) != 5 || plan.TotalScenarios != 20 {
		t.Fatal(plan)
	}
	for _, s := range plan.Scenarios {
		if s.Request.ResourceID != "r" {
			t.Fatal("scope escaped", s)
		}
	}
}
