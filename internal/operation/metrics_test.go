package operation

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMetricsExposeOutcomesAndCallsWithoutUIDLabels(t *testing.T) {
	m := NewMetrics(nil, map[string]*Limit{"grpc_route": NewLimit(1)})
	ctx, counter := CountCalls(context.Background())
	DependencyCall(ctx)
	DependencyCall(ctx)
	m.Request("grpc_route", "ready", time.Now())
	m.RequestCalls("grpc_route", counter.Load())
	m.OpenFGA("success", time.Now())
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	for _, part := range []string{`router_requests_total{operation="grpc_route",outcome="ready"} 1`, `router_request_openfga_calls_sum{operation="grpc_route"} 2`, `router_openfga_calls_total{outcome="success"} 1`, `router_operations_active{operation="grpc_route"} 0`} {
		if !strings.Contains(w.Body.String(), part) {
			t.Fatalf("missing metric %s", part)
		}
	}
}
