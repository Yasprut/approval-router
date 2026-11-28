package route

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"approvalrouter/internal/availability"
	"approvalrouter/internal/catalog"
	"approvalrouter/internal/rebac/openfga"
)

type countedRelations struct {
	catalogRelations
	calls    map[[2]string]int
	failOnce bool
}

type memoHTTPTransport func(*http.Request) (*http.Response, error)

func (f memoHTTPTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Uses the production OpenFGA adapter, with only its network transport replaced.
// This measures query count, not OpenFGA capacity or real network latency.
func TestMemoExperiment293PeopleThreeTasks(t *testing.T) {
	v := routeVersion(t)
	var g catalog.Graph
	if err := json.Unmarshal(v.SnapshotJSON, &g); err != nil {
		t.Fatal(err)
	}
	for len(g.People) < 293 {
		g.People = append(g.People, catalog.Named{ID: fmt.Sprintf("extra-%d", len(g.People)), Name: "Other person"})
	}
	owner := g.Policies[0]
	g.Policies = []catalog.Policy{owner}
	for i := 2; i <= 3; i++ {
		p := owner
		p.ID = fmt.Sprintf("owner-policy-%d", i)
		p.Tasks = append([]catalog.PolicyTask(nil), owner.Tasks...)
		p.Tasks[0].ID = fmt.Sprintf("owner-task-%d", i)
		g.Policies = append(g.Policies, p)
	}
	data, _ := json.Marshal(g)
	hash := sha256.Sum256(data)
	v.SnapshotJSON = data
	v.SnapshotSHA256 = hex.EncodeToString(hash[:])
	calls := 0
	client := openfga.Client{BaseURL: "http://openfga.test", HTTP: &http.Client{Transport: memoHTTPTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var query struct {
			Tuple openfga.Tuple `json:"tuple_key"`
		}
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
			t.Fatal(err)
		}
		allowed := query.Tuple.User == "user:"+base64.RawURLEncoding.EncodeToString([]byte("a")) || query.Tuple.User == "user:"+base64.RawURLEncoding.EncodeToString([]byte("b"))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"allowed":%t}`, allowed)))}, nil
	})}}
	c := testCalculator(t)
	c.Relations = client
	result, err := calculate(t, c, v, availability.NewStore().Pin(), Request{RequesterID: "requester", ResourceID: "pg143", AccessTypeID: "modify_data"})
	if err != nil || !result.IsReady() || len(result.Ready[0].Tasks) != 3 {
		t.Fatalf("experiment route: %+v %v", result, err)
	}
	if calls != 293 {
		t.Fatalf("Check calls %d, want 293", calls)
	}
	t.Log("293 people, three mandatory tasks for the same role: 293 Check calls instead of 879; all three tasks retained")
}

func (r *countedRelations) Candidates(ctx context.Context, p *openfga.PinnedGraph, resource, role string) ([]string, error) {
	r.calls[[2]string{resource, role}]++
	if r.failOnce {
		r.failOnce = false
		return nil, errors.New("failed check")
	}
	return r.catalogRelations.Candidates(ctx, p, resource, role)
}

func TestSameRoleTasksReuseFullResultsOnlyWithinCalculation(t *testing.T) {
	v := routeVersion(t)
	var g catalog.Graph
	if err := json.Unmarshal(v.SnapshotJSON, &g); err != nil {
		t.Fatal(err)
	}
	p := g.Policies[0]
	p.ID = "second-owner-policy"
	p.Tasks = append([]catalog.PolicyTask(nil), p.Tasks...)
	p.Tasks[0].ID = "second-owner-task"
	g.Policies = append(g.Policies, p)
	data, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(data)
	v.SnapshotJSON = data
	v.SnapshotSHA256 = hex.EncodeToString(hash[:])
	r := &countedRelations{calls: map[[2]string]int{}}
	c := testCalculator(t)
	c.Relations = r
	for i := 1; i <= 2; i++ {
		result, err := calculate(t, c, v, availability.NewStore().Pin(), Request{RequesterID: "requester", ResourceID: "pg143", AccessTypeID: "modify_data"})
		if err != nil || !result.IsReady() || len(result.Ready[0].Tasks) != 2 {
			t.Fatalf("separate tasks lost: %+v %v", result, err)
		}
		for _, task := range result.Ready[0].Tasks {
			if len(task.CandidateUserIDs) != 2 || len(task.Evidence) != 2 {
				t.Fatalf("candidate/evidence lost: %+v", task)
			}
		}
		if got := r.calls[[2]string{"pg143", "technical_owner"}]; got != i {
			t.Fatalf("duplicate search or cross-request cache: %d want %d", got, i)
		}
	}
}

func TestFailedCandidateResultIsNeverMemoized(t *testing.T) {
	p, err := openfga.NewPinnedGraph(routeVersion(t))
	if err != nil {
		t.Fatal(err)
	}
	r := &countedRelations{calls: map[[2]string]int{}, failOnce: true}
	m := newMemoRelations(r, p)
	if candidates, err := m.Candidates(context.Background(), p, "pg143", "technical_owner"); err == nil || len(candidates) != 0 {
		t.Fatal("failure returned candidates")
	}
	candidates, err := m.Candidates(context.Background(), p, "pg143", "technical_owner")
	if err != nil || len(candidates) != 2 {
		t.Fatal("failure poisoned cache")
	}
	candidates[0] = "changed"
	candidates, err = m.Candidates(context.Background(), p, "pg143", "technical_owner")
	if err != nil || candidates[0] == "changed" {
		t.Fatal("caller mutated memo")
	}
}
