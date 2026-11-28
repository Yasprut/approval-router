package openfga

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"approvalrouter/internal/catalog"
)

type projectionServer struct {
	mu            sync.Mutex
	tuples        []Tuple
	model         json.RawMessage
	checks, reads int
	outage        bool
	condition     bool
}

func (s *projectionServer) transport(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.outage {
		response := checkResponse(`{}`)
		response.StatusCode = 503
		return response, nil
	}
	if strings.Contains(r.URL.Path, "/authorization-models/") {
		var model map[string]any
		json.Unmarshal(s.model, &model)
		parts := strings.Split(r.URL.Path, "/")
		model["id"] = parts[len(parts)-1]
		body, _ := json.Marshal(map[string]any{"authorization_model": model})
		return checkResponse(string(body)), nil
	}
	if strings.HasSuffix(r.URL.Path, "/read") {
		s.reads++
		var q struct {
			Token       string `json:"continuation_token"`
			Consistency string `json:"consistency"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		if q.Consistency != "HIGHER_CONSISTENCY" {
			return nil, fmt.Errorf("projection read did not request higher consistency")
		}
		offset, _ := strconv.Atoi(q.Token)
		end := min(offset+100, len(s.tuples))
		var items []any
		for _, tuple := range s.tuples[offset:end] {
			key := map[string]any{"user": tuple.User, "relation": tuple.Relation, "object": tuple.Object}
			if s.condition {
				key["condition"] = map[string]any{"name": "hidden"}
			}
			items = append(items, map[string]any{"key": key})
		}
		token := ""
		if end < len(s.tuples) {
			token = strconv.Itoa(end)
		}
		body, _ := json.Marshal(map[string]any{"tuples": items, "continuation_token": token})
		return checkResponse(string(body)), nil
	}
	if strings.HasSuffix(r.URL.Path, "/check") {
		s.checks++
		var q struct {
			Tuple Tuple `json:"tuple_key"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		allowed := false
		for _, tuple := range s.tuples {
			if tuple == q.Tuple {
				allowed = true
			}
		}
		body, _ := json.Marshal(map[string]bool{"allowed": allowed})
		return checkResponse(string(body)), nil
	}
	return nil, fmt.Errorf("unexpected endpoint %s", r.URL.Path)
}
func verifiedFixture(t *testing.T) (*PinnedGraph, *projectionServer, *VerifiedRelations) {
	t.Helper()
	g := catalog.Graph{FormatVersion: 1, Categories: []catalog.Category{{ID: "db", Name: "Database"}}, Resources: []catalog.Resource{{ID: "pg143", Name: "Postgres", CategoryID: "db"}}, Roles: []catalog.Named{{ID: "owner", Name: "Owner"}}}
	for i := 0; i < 293; i++ {
		g.People = append(g.People, catalog.Named{ID: fmt.Sprintf("p%03d", i), Name: "Person"})
	}
	g.Assignments = []catalog.Assignment{{ID: "a", ResourceID: "pg143", RoleID: "owner", SubjectKind: "person", SubjectID: "p000"}}
	p := pinnedTestGraph(t, g)
	projection, _ := BuildGraphProjection("test", p.Catalog())
	server := &projectionServer{tuples: projection.Tuples, model: projection.Model}
	r := NewVerifiedRelations(Client{BaseURL: "http://fga.test", HTTP: &http.Client{Transport: roundTripFunc(server.transport)}})
	return p, server, r
}
func TestVerifiedRelationsReusesFullResultAndChecksEveryCalculation(t *testing.T) {
	p, s, r := verifiedFixture(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		guard, err := r.PinRelations(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		got, err := guard.Candidates(ctx, p, "pg143", "owner")
		if err != nil || !reflect.DeepEqual(got, []string{"p000"}) {
			t.Fatal(got, err)
		}
		got[0] = "corrupted"
	}
	if s.checks != 1 || s.reads != 4 {
		t.Fatalf("cold and two warm calculations: checks=%d reads=%d", s.checks, s.reads)
	}
	t.Log("293 people: first pair checked its full assigned set once; warm calculation uses one model read and one tuple page, zero Check")
	// Even an extra person outside the catalog must be detected on a warm cache.
	s.tuples = append(s.tuples, Tuple{User: "user:outside", Relation: "assignee", Object: "role_binding:" + RoleBindingID("pg143", "owner")})
	got, err := r.Candidates(ctx, p, "pg143", "owner")
	if got != nil || !errors.Is(err, ErrProjectionMismatch) {
		t.Fatal(got, err)
	}
	s.tuples = s.tuples[:1]
	s.outage = true
	if _, err := r.Candidates(ctx, p, "pg143", "owner"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	s.outage = false
	got, err = r.Candidates(ctx, p, "pg143", "owner")
	if err != nil || len(got) != 1 || s.checks != 1 {
		t.Fatal(got, err, s.checks)
	}
	s.tuples = nil
	if _, err := r.Candidates(ctx, p, "pg143", "owner"); !errors.Is(err, ErrProjectionMismatch) {
		t.Fatal(err)
	}
}
func TestVerifiedRelationsConcurrentMissAndStoreIsolation(t *testing.T) {
	p, s, r := verifiedFixture(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := r.Candidates(context.Background(), p, "pg143", "owner")
			if err != nil || len(got) != 1 {
				t.Errorf("%v %v", got, err)
			}
		}()
	}
	wg.Wait()
	if s.checks != 1 {
		t.Fatal(s.checks)
	}
	other := *p
	other.storeID = "another-store"
	other.key.store = other.storeID
	if _, err := r.Candidates(context.Background(), &other, "pg143", "owner"); err != nil {
		t.Fatal(err)
	}
	if s.checks != 2 {
		t.Fatal("cross-store result reused", s.checks)
	}
	guard, err := r.PinRelations(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := guard.Candidates(context.Background(), &other, "pg143", "owner"); !errors.Is(err, ErrInvalidPinnedGraph) {
		t.Fatal(err)
	}
}
func TestVerifiedRelationsRejectsConditionalTuples(t *testing.T) {
	p, s, r := verifiedFixture(t)
	s.condition = true
	if _, err := r.Candidates(context.Background(), p, "pg143", "owner"); !errors.Is(err, ErrProjectionMismatch) {
		t.Fatal(err)
	}
}
func TestVerifiedRelationsReadsAllPagesAndDetectsModelChange(t *testing.T) {
	ids := make([]string, 201)
	for i := range ids {
		ids[i] = fmt.Sprintf("p%03d", i)
	}
	p := candidatePinnedGraph(t, ids...)
	projection, _ := BuildGraphProjection("test", p.Catalog())
	s := &projectionServer{tuples: projection.Tuples, model: projection.Model}
	r := NewVerifiedRelations(Client{BaseURL: "http://fga.test", HTTP: &http.Client{Transport: roundTripFunc(s.transport)}})
	if _, err := r.Candidates(context.Background(), p, "pg143", "owner"); err != nil {
		t.Fatal(err)
	}
	if s.reads != 6 {
		t.Fatal("not all pages read", s.reads)
	}
	s.model = json.RawMessage(`{"schema_version":"1.1","type_definitions":[{"type":"user"}]}`)
	if _, err := r.Candidates(context.Background(), p, "pg143", "owner"); !errors.Is(err, ErrProjectionMismatch) {
		t.Fatal(err)
	}
}
