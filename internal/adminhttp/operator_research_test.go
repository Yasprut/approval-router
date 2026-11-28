package adminhttp

import (
	"approvalrouter/internal/review"
	"approvalrouter/internal/route"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckSuiteIsReadOnlyAndKeepsHash(t *testing.T) {
	suite := review.Suite{Checks: []review.Check{{ID: "own-check", Request: route.Request{RequesterID: "person", ResourceID: "resource", AccessTypeID: "read"}, Expect: "ready"}}}
	server := Server{Review: review.Service{Suite: suite}}
	response := httptest.NewRecorder()
	server.handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/admin/check-suite", nil))
	if response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	var decoded struct {
		Hash   string         `json:"suite_sha256"`
		Checks []review.Check `json:"checks"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	hash, _ := suite.Hash()
	if decoded.Hash != hash || len(decoded.Checks) != 1 || decoded.Checks[0].Request.ResourceID != "resource" {
		t.Fatal("suite changed", decoded)
	}
	after, _ := server.Review.Suite.Hash()
	if after != hash {
		t.Fatal("read mutated suite")
	}
	mutation := httptest.NewRecorder()
	server.handler().ServeHTTP(mutation, httptest.NewRequest(http.MethodPut, "/admin/check-suite", nil))
	if mutation.Code != http.StatusMethodNotAllowed {
		t.Fatal("suite is writable", mutation.Code)
	}
}
