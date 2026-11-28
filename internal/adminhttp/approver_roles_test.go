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

func TestApproverRoleResearchRequiresNoStoreAndValidatesInput(t *testing.T) {
	graph, err := os.ReadFile("../../examples/enterprise/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	e, err := pbac.NewEvaluator(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	server := Server{Review: review.Service{Calculator: route.Calculator{PBAC: e}}}.handler()
	body, _ := json.Marshal(map[string]any{"graph": json.RawMessage(graph), "policy": map[string]any{"conditions": []any{map[string]any{"kind": "resource_eq", "value": "redis-sessions"}}}, "source": "target"})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/admin/approver-roles", bytes.NewReader(body)))
	if response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	var value map[string]any
	json.Unmarshal(response.Body.Bytes(), &value)
	if value["exact_resource_id"] != "redis-sessions" {
		t.Fatal(value)
	}
	for _, data := range []string{`{"graph":{},"policy":{},"source":"other"}`, `{"graph":{},"policy":{"unexpected":true},"source":"target"}`} {
		r := httptest.NewRecorder()
		server.ServeHTTP(r, httptest.NewRequest(http.MethodPost, "/admin/approver-roles", bytes.NewBufferString(data)))
		if r.Code != http.StatusBadRequest {
			t.Fatal(r.Code, r.Body.String())
		}
	}
}
