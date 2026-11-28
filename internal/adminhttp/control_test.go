package adminhttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/operation"
)

func TestReadinessIsSeparateFromLiveness(t *testing.T) {
	for _, readyErr := range []error{catalogpg.ErrNoActiveVersion, operation.ErrStopping, nil} {
		s := Server{Ready: func(context.Context) error { return readyErr }}
		for _, path := range []string{"/healthz", "/readyz"} {
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			want := http.StatusOK
			if path == "/readyz" && readyErr != nil {
				want = http.StatusServiceUnavailable
			}
			if w.Code != want {
				t.Fatalf("%s: got %d want %d", path, w.Code, want)
			}
		}
	}
}

func TestIntegrationUsesAdmissionAndProblemDetails(t *testing.T) {
	c := Control{Timeout: 20 * time.Millisecond, Limit: operation.NewLimit(1)}
	release, _ := c.Limit.TryAcquire(context.Background())
	defer release()
	called := false
	h := c.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(200) }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/resources", nil))
	var p map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	if called || w.Code != 429 || p["code"] != "RATE_LIMITED" || w.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("integration admission: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/operations/op", nil))
	if !called || w.Code != 200 {
		t.Fatal("status reads must remain available")
	}
}

func TestAdminControlRejectsExcessWritesButAllowsNavigation(t *testing.T) {
	c := Control{Timeout: 20 * time.Millisecond, Limit: operation.NewLimit(1)}
	release, _ := c.Limit.TryAcquire(context.Background())
	defer release()
	called := false
	handler := c.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if _, ok := r.Context().Deadline(); !ok {
			t.Fatal("missing admin deadline")
		}
		w.WriteHeader(200)
	}))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/admin/previews", nil))
	if called || w.Code != 429 {
		t.Fatalf("excess admin write: %d", w.Code)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/admin/drafts", nil))
	if !called || w.Code != 200 {
		t.Fatalf("navigation rejected: %d", w.Code)
	}
}
