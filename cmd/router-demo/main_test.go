package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureDraftImportsOnceWithoutPreparingOrPublishing(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(filename, []byte(`{"format_version":1,"resources":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	created := false
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /admin/drafts/enterprise-demo":
			if !created {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Write([]byte(`{"id":"enterprise-demo","revision":4}`))
		case "POST /admin/drafts":
			var input struct {
				ID    string          `json:"id"`
				Graph json.RawMessage `json:"graph"`
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.ID != "enterprise-demo" || !json.Valid(input.Graph) {
				t.Errorf("invalid import: %+v, %v", input, err)
			}
			posts++
			created = true
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"id":"enterprise-demo","revision":1}`))
		default:
			t.Errorf("seed must not prepare, publish or overwrite: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	if err := ensureDraft(server.URL, filename, "enterprise-demo"); err != nil {
		t.Fatal(err)
	}
	// Even a missing source cannot cause an existing operator draft to be replaced.
	if err := ensureDraft(server.URL, "missing-file", "enterprise-demo"); err != nil {
		t.Fatal(err)
	}
	if posts != 1 {
		t.Fatalf("created %d times", posts)
	}
}

func TestEnsureDraftDoesNotImportWhenLookupFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Error("unexpected mutation after lookup failure")
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	if err := ensureDraft(server.URL, "missing-file", "enterprise-demo"); err == nil {
		t.Fatal("failed lookup was treated as absence")
	}
}
