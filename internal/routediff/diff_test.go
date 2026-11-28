package routediff

import (
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/route"
	"encoding/json"
	"testing"
)

func TestMeaningfulDifference(t *testing.T) {
	task := route.Task{ID: "t", PolicyID: "p", Mode: "all", Name: "Owners", ApprovalResourceID: "r", CandidateUserIDs: []string{"a", "b"}, Evidence: []route.CandidateEvidence{{UserID: "a", Paths: [][]route.EvidenceStep{{{Kind: "assignment", ID: "link"}}}}}}
	original := route.Result{SelectedLayoutID: "row", Ready: []route.Stage{{Tasks: []route.Task{task}}}}
	g := catalog.Graph{Assignments: []catalog.Assignment{{ID: "link", ResourceID: "r", RoleID: "owners", SubjectKind: "person", SubjectID: "a"}}}
	clone := func() route.Result {
		b, _ := json.Marshal(original)
		var r route.Result
		_ = json.Unmarshal(b, &r)
		return r
	}
	for _, kind := range []string{"layout", "mode", "candidates", "removed", "evidence"} {
		t.Run(kind, func(t *testing.T) {
			next := clone()
			newGraph := g
			switch kind {
			case "layout":
				next.SelectedLayoutID = "other"
			case "mode":
				next.Ready[0].Tasks[0].Mode = "any_one"
			case "candidates":
				next.Ready[0].Tasks[0].CandidateUserIDs = []string{"x"}
			case "removed":
				next.Ready = nil
			case "evidence":
				newGraph.Assignments = append([]catalog.Assignment{}, g.Assignments...)
				newGraph.Assignments[0].RoleID = "different"
			}
			d := Compare(&original, next, g, newGraph)
			if !d.Structural {
				t.Fatal(d)
			}
			found := false
			for _, c := range d.Changes {
				found = found || c.Kind == kind
			}
			if !found {
				t.Fatal(d)
			}
		})
	}
	next := clone()
	next.Ready[0].Tasks[0].CandidateUserIDs = []string{"b", "a"}
	next.Context.ConfigurationVersionID = "different"
	if d := Compare(&original, next, g, g); d.Structural || len(d.Changes) != 0 {
		t.Fatal(d)
	}
	next.Ready[0].Tasks[0].Name = "Renamed"
	if d := Compare(&original, next, g, g); d.Structural || len(d.Changes) != 1 || d.Changes[0].Kind != "name" {
		t.Fatal(d)
	}
	next = clone()
	next.Ready = append(next.Ready, route.Stage{Tasks: []route.Task{{ID: "second", Mode: "any_one", CandidateUserIDs: []string{"b"}}}})
	old := next
	next = clone()
	next.Ready = []route.Stage{old.Ready[1], old.Ready[0]}
	if !Compare(&old, next, g, g).Structural {
		t.Fatal("order lost")
	}
}

// One consuming system can use several providers. Only the edge traversed for
// this request is an approval basis; editing its other uses must not change it.
func TestReverseUseBasisBelongsToRequestedProvider(t *testing.T) {
	task := route.Task{ID: "t", PolicyTaskID: "t", PolicyID: "p", ApprovalResourceID: "system", Mode: "any_one", CandidateUserIDs: []string{"a"}}
	result := route.Result{Ready: []route.Stage{{Tasks: []route.Task{task}}}}
	graph := catalog.Graph{Policies: []catalog.Policy{{ID: "p", Tasks: []catalog.PolicyTask{{ID: "t", Source: "reverse_uses"}}}}, Uses: []catalog.Use{{ID: "requested", ConsumerID: "system", ProviderID: "db", Order: 1}, {ID: "other", ConsumerID: "system", ProviderID: "other-db", Order: 1}}}
	changed := graph
	changed.Uses = append([]catalog.Use{}, graph.Uses...)
	changed.Uses[1].Order = 2
	if d := ComparePrepared(&result, result, NewBasis(graph), NewBasis(changed), "db"); d.Structural {
		t.Fatalf("unrelated provider created false difference: %+v", d)
	}
	changed.Uses[0].Order = 2
	if d := ComparePrepared(&result, result, NewBasis(graph), NewBasis(changed), "db"); !d.Structural {
		t.Fatal("changed traversed edge lost its meaning")
	}
}
