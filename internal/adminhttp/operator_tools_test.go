package adminhttp

import (
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/review"
	"approvalrouter/internal/route"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestApprovalProblemsHTTPReadOnlyAndStrictBodies(t *testing.T) {
	graph, err := os.ReadFile("../../examples/enterprise/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	e, err := pbac.NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	server := Server{Review: review.Service{Calculator: route.Calculator{PBAC: e}}}.handler()
	body, _ := json.Marshal(map[string]any{"graph": json.RawMessage(graph), "before": json.RawMessage(graph)})
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/approval-problems", bytes.NewReader(body)))
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	var report struct {
		ComparisonComplete bool  `json:"comparison_complete"`
		Added              []any `json:"added"`
		Resolved           []any `json:"resolved"`
	}
	if err = json.Unmarshal(rec.Body.Bytes(), &report); err != nil || !report.ComparisonComplete || len(report.Added) > 0 || len(report.Resolved) > 0 {
		t.Fatal(report, err)
	}
	for _, body := range []string{`{"graph":{},"extra":true}`, `{"graph":{},"graph":{}}`, `{"graph":{},"before":{}}`} {
		r := httptest.NewRecorder()
		server.ServeHTTP(r, httptest.NewRequest(http.MethodPost, "/admin/approval-problems", bytes.NewBufferString(body)))
		if r.Code != 400 {
			t.Fatal(r.Code, r.Body.String())
		}
	}
}
func TestSharedScenariosHTTPRejectsImplicitDeleteAndInvalidMetadata(t *testing.T) {
	server := Server{}.handler()
	for _, body := range []string{`{}`, `{"expected_revision":0}`, `{"scenarios":[]}`, `{"expected_revision":0,"scenarios":null}`, `{"expected_revision":0,"expected_revision":1,"scenarios":[]}`, `{"expected_revision":-1,"scenarios":[]}`, `{"expected_revision":0,"scenarios":[{"id":"bad"}]}`, `{"expected_revision":0,"scenarios":[],"unknown":true}`} {
		r := httptest.NewRecorder()
		server.ServeHTTP(r, httptest.NewRequest(http.MethodPut, "/admin/research-scenarios", bytes.NewBufferString(body)))
		if r.Code != 400 {
			t.Fatal(body, r.Code, r.Body.String())
		}
	}
}
