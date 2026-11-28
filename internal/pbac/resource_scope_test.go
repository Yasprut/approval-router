package pbac

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"approvalrouter/internal/catalog"
)

func scopeGraph(scope *catalog.ResourceScope) catalog.Graph {
	g := catalog.Graph{FormatVersion: 1, PolicySemanticsVersion: 3,
		Categories: []catalog.Category{{ID: "db", Name: "DB", AccessTypes: []catalog.Named{{ID: "read", Name: "Read"}}}},
		Roles:      []catalog.Named{{ID: "owner", Name: "Owner"}},
		Layouts:    []catalog.Layout{{ID: "layout", Name: "Layout", Positions: []catalog.Position{{ID: "position", Kind: "parallel"}}}},
		Policies: []catalog.Policy{
			{ID: "common", Name: "Common", Tasks: []catalog.PolicyTask{{ID: "common-task", Position: "position", Source: "target", RoleID: "owner", Mode: "any_one"}}},
			{ID: "scoped", Name: "Scoped", ResourceScope: scope, Tasks: []catalog.PolicyTask{{ID: "scoped-task", Position: "position", Source: "target", RoleID: "owner", Mode: "any_one"}}},
		},
	}
	for _, r := range [][2]string{{"db", ""}, {"pg", "db"}, {"redis", "db"}, {"pg1", "pg"}, {"redis1", "redis"}, {"redis2", "redis"}, {"warehouse", ""}} {
		g.Resources = append(g.Resources, catalog.Resource{ID: r[0], Name: r[0], ParentID: r[1], CategoryID: "db", Requestable: true})
	}
	// A uses edge to another tree must not expand the structural scope.
	g.Uses = []catalog.Use{{ID: "uses", ConsumerID: "warehouse", ProviderID: "redis1"}}
	return g
}

func parseScopeGraph(t *testing.T, g catalog.Graph) *catalog.Catalog {
	t.Helper()
	data, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := catalog.ParseGraph(data)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestResourceScopeMatchesAllEvaluationPaths(t *testing.T) {
	e, err := NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		scope   *catalog.ResourceScope
		matched []string
	}{
		{"legacy", nil, []string{"db", "pg", "redis", "pg1", "redis1", "redis2", "warehouse"}},
		{"descendants without root", &catalog.ResourceScope{RootID: "db", Mode: "subtree"}, []string{"pg", "redis", "pg1", "redis1", "redis2"}},
		{"include root", &catalog.ResourceScope{RootID: "db", Mode: "subtree", IncludeRoot: true}, []string{"db", "pg", "redis", "pg1", "redis1", "redis2"}},
		{"node exclusion keeps its children", &catalog.ResourceScope{RootID: "db", Mode: "subtree", ExcludedResourceIDs: []string{"redis"}}, []string{"pg", "pg1", "redis1", "redis2"}},
		{"branch and node exclusions", &catalog.ResourceScope{RootID: "db", Mode: "subtree", ExcludedSubtreeIDs: []string{"pg"}, ExcludedResourceIDs: []string{"redis1"}}, []string{"redis", "redis2"}},
		{"selection in sibling branches", &catalog.ResourceScope{RootID: "db", Mode: "selected", SelectedResourceIDs: []string{"pg1", "redis1"}}, []string{"pg1", "redis1"}},
		{"empty selection", &catalog.ResourceScope{RootID: "db", Mode: "selected"}, nil},
		{"selected root separately", &catalog.ResourceScope{RootID: "db", Mode: "selected", IncludeRoot: true}, []string{"db"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			g := scopeGraph(test.scope)
			if test.scope == nil {
				g.PolicySemanticsVersion = 1
			}
			parsed := parseScopeGraph(t, g)
			for _, resource := range g.Resources {
				r := Request{ResourceID: resource.ID, Access: "read"}
				full, err := e.EvaluateGraph(context.Background(), "snapshot", parsed, r)
				if err != nil {
					t.Fatal(err)
				}
				brief, err := e.EvaluateGraphBrief(context.Background(), "snapshot", parsed, r)
				if err != nil {
					t.Fatal(err)
				}
				potential, err := e.PotentialPolicyIDs(context.Background(), parsed, resource.ID, "read")
				if err != nil {
					t.Fatal(err)
				}
				want := false
				for _, id := range test.matched {
					want = want || id == resource.ID
				}
				expected := []string{"common"}
				if want {
					expected = append(expected, "scoped")
				}
				if !reflect.DeepEqual(full.MatchedPolicyIDs, expected) || !reflect.DeepEqual(potential, expected) {
					t.Fatalf("%s: full=%v potential=%v want=%v", resource.ID, full.MatchedPolicyIDs, potential, expected)
				}
				if !want && full.PolicyChecks[1].ScopeReason == "" {
					t.Fatalf("missing scope explanation: %+v", full.PolicyChecks)
				}
				full.PolicyChecks, full.LayoutChecks = nil, nil
				if !reflect.DeepEqual(full, brief) {
					t.Fatalf("indexed/full differ for %s", resource.ID)
				}
			}
		})
	}
}

func TestResourceScopeChangesOnlyWithSnapshotAndIntersectsConditions(t *testing.T) {
	e, err := NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"subtree", "selected"} {
		t.Run(mode, func(t *testing.T) {
			g := scopeGraph(&catalog.ResourceScope{RootID: "db", Mode: mode})
			if mode == "selected" {
				g.Policies[1].ResourceScope.SelectedResourceIDs = []string{"redis1"}
			}
			before := parseScopeGraph(t, g)
			// Move an existing UID into the branch, then a new descendant.
			g.Resources[6].ParentID = "redis"
			g.Resources = append(g.Resources, catalog.Resource{ID: "new", Name: "New", ParentID: "redis", CategoryID: "db", Requestable: true})
			after := parseScopeGraph(t, g)
			for _, target := range []string{"warehouse", "new"} {
				d, err := e.EvaluateGraph(context.Background(), "after", after, Request{ResourceID: target, Access: "read"})
				if err != nil {
					t.Fatal(err)
				}
				if (len(d.MatchedPolicyIDs) == 2) != (mode == "subtree") {
					t.Fatalf("%s: %v", target, d.MatchedPolicyIDs)
				}
			}
			d, err := e.EvaluateGraph(context.Background(), "before", before, Request{ResourceID: "warehouse", Access: "read"})
			if err != nil || len(d.MatchedPolicyIDs) != 1 {
				t.Fatalf("pinned scope changed: %v %v", d, err)
			}
			g.Policies[1].Conditions = []catalog.Condition{{Kind: "purpose_in", Value: json.RawMessage(`["audit"]`)}}
			filtered := parseScopeGraph(t, g)
			for _, purpose := range []string{"normal", "audit"} {
				d, err := e.EvaluateGraph(context.Background(), "filtered", filtered, Request{ResourceID: "redis1", Access: "read", Purpose: purpose})
				if err != nil || (len(d.MatchedPolicyIDs) == 2) != (purpose == "audit") {
					t.Fatalf("scope/condition intersection: %v %v", d, err)
				}
			}
		})
	}
}
