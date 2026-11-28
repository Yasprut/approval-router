package openfga

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"approvalrouter/internal/catalog"
)

func warmFixture(t *testing.T, roles int) (*PinnedGraph, *projectionServer, *VerifiedRelations) {
	t.Helper()
	g := catalog.Graph{FormatVersion: 1, PolicySemanticsVersion: 1,
		Categories:           []catalog.Category{{ID: "db", Name: "DB", AccessTypes: []catalog.Named{{ID: "read", Name: "Read"}}}},
		Resources:            []catalog.Resource{{ID: "pg143", Name: "DB", CategoryID: "db", Requestable: true}, {ID: "root", Name: "Root", CategoryID: "db"}},
		People:               []catalog.Named{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}},
		ReplacementTemplates: []catalog.ReplacementTemplate{{ID: "sub", Name: "Sub", Kinds: []string{"delegate"}}},
		Replacements:         []catalog.Replacement{{ID: "ab", PersonID: "a", ReplacementPersonID: "b", Kind: "delegate"}, {ID: "ba", PersonID: "b", ReplacementPersonID: "a", Kind: "delegate"}},
		Layouts:              []catalog.Layout{{ID: "row", Name: "Row", Conditions: []catalog.Condition{{Kind: "category_eq", Value: json.RawMessage(`"db"`)}}, Positions: []catalog.Position{{ID: "one", Kind: "parallel"}}}},
	}
	policy := catalog.Policy{ID: "policy", Name: "Policy", Conditions: []catalog.Condition{{Kind: "category_eq", Value: json.RawMessage(`"db"`)}}}
	for i := 0; i < roles; i++ {
		id := fmt.Sprintf("role-%d", i)
		g.Roles = append(g.Roles, catalog.Named{ID: id, Name: id})
		policy.Tasks = append(policy.Tasks, catalog.PolicyTask{ID: id, Position: "one", Source: "target", RoleID: id, Mode: "all", ReplacementTemplateID: "sub"})
	}
	g.Policies = []catalog.Policy{policy}
	g.Assignments = []catalog.Assignment{{ID: "owner", ResourceID: "pg143", RoleID: "role-0", SubjectKind: "person", SubjectID: "a"}, {ID: "root-owner", ResourceID: "root", RoleID: "role-0", SubjectKind: "person", SubjectID: "b"}}
	p := pinnedTestGraph(t, g)
	projection, _ := BuildGraphProjection("warm", p.Catalog())
	s := &projectionServer{tuples: projection.Tuples, model: projection.Model}
	r := NewVersionedRelations(Client{BaseURL: "http://fga.test", HTTP: &http.Client{Transport: roundTripFunc(s.transport)}})
	return p, s, r
}

func TestWarmIncludesReplacementCyclesButSkipsUnrequestableRoots(t *testing.T) {
	p, server, r := warmFixture(t, 1)
	report, err := r.Warm(context.Background(), p)
	if err != nil || report.Truncated || report.Queries != 3 || server.checks != 3 {
		t.Fatal(report, server.checks, err)
	}
	server.outage = true
	// All substitute paths are warm even though no absence was evaluated.
	for _, person := range []string{"a", "b"} {
		ids, err := r.Replacements(context.Background(), p, person, "delegate")
		if err != nil || len(ids) != 1 {
			t.Fatal(ids, err)
		}
	}
	if _, err := r.Candidates(context.Background(), p, "root", "role-0"); err == nil {
		t.Fatal("unrequestable root was scanned")
	}
}

func TestWarmBudgetDoesNotChangeConfigurationSemantics(t *testing.T) {
	p, _, r := warmFixture(t, 2049)
	report, err := r.Warm(context.Background(), p)
	if err != nil || !report.Truncated || report.Queries != 2048 {
		t.Fatal(report, err)
	}
	// Exceeding the warming budget leaves an ordinary cold query; it does not
	// reject publication, truncate its candidates, or hide a required task.
	ids, err := r.Candidates(context.Background(), p, "pg143", "role-2048")
	if err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
}
