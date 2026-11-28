package openfga

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/catalogpg"
)

func candidatePinnedGraph(t *testing.T, people ...string) *PinnedGraph {
	t.Helper()
	graph := catalog.Graph{FormatVersion: catalog.GraphFormatVersion,
		Categories: []catalog.Category{{ID: "database", Name: "База данных"}},
		Resources:  []catalog.Resource{{ID: "pg143", Name: "PostgreSQL 143", CategoryID: "database"}},
		Roles:      []catalog.Named{{ID: "owner", Name: "Владелец"}}}
	for _, person := range people {
		graph.People = append(graph.People, catalog.Named{ID: person, Name: person})
		graph.Assignments = append(graph.Assignments, catalog.Assignment{ID: "assign-" + person,
			ResourceID: "pg143", RoleID: "owner", SubjectKind: "person", SubjectID: person})
	}
	return pinnedTestGraph(t, graph)
}

func pinnedTestGraph(t *testing.T, graph catalog.Graph) *PinnedGraph {
	t.Helper()
	encoded, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(encoded)
	pinned, err := NewPinnedGraph(catalogpg.Version{ID: "v1", SnapshotJSON: encoded,
		SnapshotSHA256: hex.EncodeToString(hash[:]), OpenFGAStoreID: "store-v1", OpenFGAModelID: "model-v1"})
	if err != nil {
		t.Fatal(err)
	}
	return pinned
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func checkResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

func TestCandidatesChecksWholePinnedPersonSet(t *testing.T) {
	requested := map[string]bool{}
	client := Client{BaseURL: "http://openfga.test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/stores/store-v1/check" {
			t.Errorf("unexpected path %s", r.URL.Path)
			return checkResponse(`{}`), nil
		}
		var query struct {
			ModelID     string `json:"authorization_model_id"`
			Consistency string `json:"consistency"`
			Tuple       Tuple  `json:"tuple_key"`
		}
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
			t.Error(err)
			return checkResponse(`{}`), nil
		}
		if query.ModelID != "model-v1" || query.Consistency != "HIGHER_CONSISTENCY" ||
			query.Tuple.Object != "role_binding:"+RoleBindingID("pg143", "owner") || query.Tuple.Relation != "assignee" {
			t.Errorf("query did not pin model and binding: %+v", query)
		}
		requested[query.Tuple.User] = true
		// All three are assigned, even if a ListUsers endpoint were limited to one.
		return checkResponse(`{"allowed":true}`), nil
	})}}

	got, err := client.Candidates(context.Background(),
		candidatePinnedGraph(t, "boris", "anna", "charlie"), "pg143", "owner")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"anna", "boris", "charlie"}) {
		t.Fatalf("candidates = %v", got)
	}
	if len(requested) != 3 || !requested["user:YW5uYQ"] || !requested["user:Ym9yaXM"] || !requested["user:Y2hhcmxpZQ"] {
		t.Fatalf("checked only %d of 3 catalog people", len(requested))
	}
}

func TestCandidatesNeverReturnsPartialResults(t *testing.T) {
	client := Client{BaseURL: "http://openfga.test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var query struct {
			Tuple Tuple `json:"tuple_key"`
		}
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
			t.Error(err)
		}
		if query.Tuple.User == "user:Ym9yaXM" {
			return checkResponse(`{}`), nil
		}
		return checkResponse(`{"allowed":true}`), nil
	})}}

	got, err := client.Candidates(context.Background(),
		candidatePinnedGraph(t, "anna", "boris"), "pg143", "owner")
	if err == nil || len(got) != 0 {
		t.Fatalf("partial result exposed: %v, %v", got, err)
	}
	if _, err := client.Candidates(context.Background(), nil, "pg143", "owner"); !errors.Is(err, ErrInvalidCandidateQuery) {
		t.Fatalf("nil catalog accepted: %v", err)
	}
}

func TestCandidatesFailsWhenAssignedPersonDisappears(t *testing.T) {
	client := Client{BaseURL: "http://openfga.test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return checkResponse(`{"allowed":false}`), nil
	})}}
	got, err := client.Candidates(context.Background(), candidatePinnedGraph(t, "anna"), "pg143", "owner")
	if !errors.Is(err, ErrProjectionMismatch) || got != nil {
		t.Fatalf("missing assigned person: candidates=%v err=%v", got, err)
	}
}

func TestCandidatesFailsWhenOpenFGAAddsUnassignedPerson(t *testing.T) {
	graph := catalog.Graph{FormatVersion: catalog.GraphFormatVersion,
		Categories: []catalog.Category{{ID: "database", Name: "Database"}},
		Resources:  []catalog.Resource{{ID: "pg143", Name: "PostgreSQL", CategoryID: "database"}},
		Roles:      []catalog.Named{{ID: "owner", Name: "Owner"}},
		People:     []catalog.Named{{ID: "anna", Name: "Anna"}}}
	client := Client{BaseURL: "http://openfga.test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return checkResponse(`{"allowed":true}`), nil
	})}}
	got, err := client.Candidates(context.Background(), pinnedTestGraph(t, graph), "pg143", "owner")
	if !errors.Is(err, ErrProjectionMismatch) || got != nil {
		t.Fatalf("unexpected unassigned person: candidates=%v err=%v", got, err)
	}
}

func TestCandidatesChecksGroupAndDirectAssignments(t *testing.T) {
	graph := catalog.Graph{FormatVersion: catalog.GraphFormatVersion,
		Categories:  []catalog.Category{{ID: "database", Name: "Database"}},
		Resources:   []catalog.Resource{{ID: "pg143", Name: "PostgreSQL", CategoryID: "database"}},
		Roles:       []catalog.Named{{ID: "owner", Name: "Owner"}},
		People:      []catalog.Named{{ID: "anna", Name: "Anna"}, {ID: "boris", Name: "Boris"}},
		Groups:      []catalog.Named{{ID: "dba", Name: "DBA"}},
		Memberships: []catalog.Membership{{ID: "m1", GroupID: "dba", PersonID: "anna"}},
		Assignments: []catalog.Assignment{
			{ID: "a1", ResourceID: "pg143", RoleID: "owner", SubjectKind: "person", SubjectID: "anna"},
			{ID: "a2", ResourceID: "pg143", RoleID: "owner", SubjectKind: "group", SubjectID: "dba"},
		}}
	client := Client{BaseURL: "http://openfga.test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var query struct {
			Tuple Tuple `json:"tuple_key"`
		}
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
			t.Error(err)
		}
		if query.Tuple.User == "user:YW5uYQ" {
			return checkResponse(`{"allowed":true}`), nil
		}
		return checkResponse(`{"allowed":false}`), nil
	})}}
	got, err := client.Candidates(context.Background(), pinnedTestGraph(t, graph), "pg143", "owner")
	if err != nil || !reflect.DeepEqual(got, []string{"anna"}) {
		t.Fatalf("group/direct candidate = %v, %v", got, err)
	}
}
