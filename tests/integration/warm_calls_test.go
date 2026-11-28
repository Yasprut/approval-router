package integration

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Run only against the final isolated server after smoke; the expected count
// is explicit so versioned mode can assert zero dependency calls.
func TestRuntimeWarmProjectionCalls(t *testing.T) {
	configured := os.Getenv("ROUTER_TEST_EXPECT_WARM_FGA_CALLS")
	if configured == "" || os.Getenv("ROUTER_TEST_OUTAGE") == "1" {
		t.Skip("enable expected warm call count in healthy isolated project")
	}
	expected, err := strconv.ParseFloat(configured, 64)
	if err != nil || expected < 0 {
		t.Fatal("invalid expected count")
	}
	client, admin := runtimeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if reply, err := client.CalculateRoute(ctx, request()); err != nil || reply.GetReady() == nil {
		t.Fatal(reply, err)
	}
	total := func() float64 {
		_, body := get(t, admin+"/metrics")
		prefix := `router_request_openfga_calls_sum{operation="grpc_route"} `
		for _, line := range strings.Split(body, "\n") {
			if strings.HasPrefix(line, prefix) {
				value, err := strconv.ParseFloat(strings.TrimPrefix(line, prefix), 64)
				if err != nil {
					t.Fatal(err)
				}
				return value
			}
		}
		t.Fatal("request call count metric missing")
		return 0
	}
	before := total()
	if reply, err := client.CalculateRoute(ctx, request()); err != nil || reply.GetReady() == nil {
		t.Fatal(reply, err)
	}
	calls := total() - before
	if calls != expected {
		t.Fatalf("warm calculation made %.0f HTTP calls, expected %.0f", calls, expected)
	}
	t.Logf("warm ready gRPC calculation: %.0f OpenFGA HTTP calls", calls)
}
