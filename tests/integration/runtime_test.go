package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	routev1 "approvalrouter/api/route/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

// These checks must target a separate Compose project after smoke.mjs publishes
// its demo fixture. They never prepare, publish or execute any approval.
func runtimeClient(t *testing.T) (routev1.RouteServiceClient, string) {
	t.Helper()
	address, admin := os.Getenv("ROUTER_TEST_GRPC_ADDR"), os.Getenv("ROUTER_TEST_ADMIN_URL")
	if address == "" || admin == "" {
		t.Skip("set ROUTER_TEST_GRPC_ADDR and ROUTER_TEST_ADMIN_URL in an isolated project")
	}
	if os.Getenv("SMOKE_ISOLATED") != "1" {
		t.Fatal("runtime probe requires SMOKE_ISOLATED=1")
	}
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDisableRetry())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return routev1.NewRouteServiceClient(conn), admin
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	client := http.Client{Timeout: 2 * time.Second}
	r, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return r.StatusCode, string(body)
}
func request() *routev1.AccessRequest {
	return &routev1.AccessRequest{RequesterId: "requester", ResourceId: "pg143", AccessTypeId: "modify"}
}

func TestRuntimeAdmissionAndReadyReply(t *testing.T) {
	if os.Getenv("ROUTER_TEST_OUTAGE") == "1" {
		t.Skip("healthy probe disabled during dependency outage")
	}
	client, admin := runtimeClient(t)
	if code, body := get(t, admin+"/readyz"); code != 200 {
		t.Fatalf("not ready: %d %s", code, body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if reply, err := client.CalculateRoute(ctx, request()); err != nil || reply.GetReady() == nil {
		t.Fatalf("warmup: %+v %v", reply, err)
	}
	const n = 128
	start := make(chan struct{})
	results := make(chan codes.Code, n)
	var wait sync.WaitGroup
	for i := 0; i < n; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			reply, err := client.CalculateRoute(ctx, request())
			if err == nil {
				if err := routev1.ValidateRouteCalculation(reply); err != nil || reply.GetReady() == nil {
					results <- codes.Internal
					return
				}
			}
			results <- status.Code(err)
		}()
	}
	close(start)
	wait.Wait()
	close(results)
	counts := map[codes.Code]int{}
	for code := range results {
		counts[code]++
	}
	if counts[codes.OK] == 0 || counts[codes.ResourceExhausted] == 0 || counts[codes.OK]+counts[codes.ResourceExhausted] != n {
		t.Fatalf("unexpected burst outcomes: %v", counts)
	}
	if reply, err := client.CalculateRoute(ctx, request()); err != nil || reply.GetReady() == nil {
		t.Fatalf("did not recover after burst: %v", err)
	}
	code, body := get(t, admin+"/metrics")
	if code != 200 || !strings.Contains(body, `router_requests_total{operation="grpc_route",outcome="ResourceExhausted"}`) || !strings.Contains(body, "router_request_openfga_calls_sum") {
		t.Fatalf("missing admission metrics: %d %s", code, body)
	}
	t.Logf("one burst of %d calls: %v; recovery and metrics passed (not a throughput benchmark)", n, counts)
}

func TestRuntimeDependencyOutage(t *testing.T) {
	if os.Getenv("ROUTER_TEST_OUTAGE") != "1" {
		t.Skip("enable only after stopping OpenFGA in the isolated project")
	}
	client, admin := runtimeClient(t)
	if code, _ := get(t, admin+"/healthz"); code != 200 {
		t.Fatal("dependency outage affected liveness")
	}
	if code, _ := get(t, admin+"/readyz"); code != 503 {
		t.Fatalf("dependency outage remained ready: %d", code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	reply, err := client.CalculateRoute(ctx, request())
	if os.Getenv("ROUTER_TEST_COLD_CACHE") == "1" {
		if reply != nil || status.Code(err) != codes.Unavailable {
			t.Fatalf("cold outage fabricated route: %v %v", reply, err)
		}
	} else if err != nil || reply.GetReady() == nil {
		t.Fatalf("warm version lost its cached route: %v %v", reply, err)
	}
}

// Research freshly verifies its projection even when working calculations have
// warm relationship answers. An outage must never produce a green report.
func TestRuntimeImpactDependencyOutage(t *testing.T) {
	if os.Getenv("ROUTER_TEST_OUTAGE") != "1" {
		t.Skip("enable only after stopping OpenFGA in the isolated project")
	}
	_, admin := runtimeClient(t)
	code, before := get(t, admin+"/admin/active")
	if code != 200 {
		t.Fatal("cannot pin active version")
	}
	var state struct {
		Active struct {
			VersionID string `json:"version_id"`
		} `json:"active"`
	}
	if err := json.Unmarshal([]byte(before), &state); err != nil || state.Active.VersionID == "" {
		t.Fatalf("active response: %s", before)
	}
	body, _ := json.Marshal(map[string]any{"candidate_version_id": state.Active.VersionID, "requester_id": "requester", "max_scenarios": 1})
	response, err := (&http.Client{Timeout: 5 * time.Second}).Post(admin+"/admin/impacts", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode < 500 || bytes.Contains(data, []byte(`"complete":true`)) {
		t.Fatalf("dependency failure presented as successful research: %d %s", response.StatusCode, data)
	}
	if code, after := get(t, admin+"/admin/active"); code != 200 || before != after {
		t.Fatal("failed research changed the active version")
	}
	t.Logf("failed research returned HTTP %d; active version unchanged", response.StatusCode)
}
