package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	routev1 "approvalrouter/api/route/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type slowService struct {
	routev1.UnimplementedRouteServiceServer
	active, max, calls atomic.Int32
}

func (s *slowService) CalculateRoute(ctx context.Context, _ *routev1.AccessRequest) (*routev1.RouteCalculation, error) {
	active := s.active.Add(1)
	defer s.active.Add(-1)
	for {
		old := s.max.Load()
		if active <= old || s.max.CompareAndSwap(old, active) {
			break
		}
	}
	call := s.calls.Add(1)
	timer := time.NewTimer(25 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
	}
	if call%5 == 0 {
		return nil, status.Error(codes.Unavailable, "test outage")
	}
	return &routev1.RouteCalculation{Context: &routev1.CalculationContext{ConfigurationVersionId: "test", AvailabilityVersionId: "0", EvaluatedAt: timestamppb.Now(), AvailabilityDate: time.Now().UTC().Format(time.DateOnly)}, Result: &routev1.RouteCalculation_Ready{Ready: &routev1.ReadyRoute{Stages: []*routev1.ApprovalStage{{Tasks: []*routev1.ApprovalTask{{TaskId: "t", Name: "Approval", ApprovalResourceId: "r", ApprovalMode: routev1.ApprovalMode_APPROVAL_MODE_ANY_ONE, CandidateUserIds: []string{"p"}}}}}}}}, nil
}
func TestOpenLoopBoundsInflightAndReportsUnsentAndErrors(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	service := &slowService{}
	routev1.RegisterRouteServiceServer(server, service)
	go server.Serve(listener)
	defer server.Stop()
	metrics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("process_cpu_seconds_total 0\n")) }))
	defer metrics.Close()
	dir := t.TempDir()
	suite := filepath.Join(dir, "suite.json")
	output := filepath.Join(dir, "result.json")
	if err := os.WriteFile(suite, []byte(`{"checks":[{"id":"one","request":{"requester_id":"p","resource_id":"r","access_type_id":"read"},"expect":"ready"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := load(options{admin: metrics.URL, addr: listener.Addr().String(), suite: suite, output: output, rate: 100, cap: 1, duration: time.Second, timeout: time.Second}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var r report
	if err = json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, outcome := range r.Outcomes {
		total += outcome.Count
	}
	if total != r.Sent || r.Planned != r.Sent+r.GeneratorCapDrops+r.SchedulerDrops || r.GeneratorCapDrops == 0 || r.Outcomes["Unavailable"].Count == 0 || r.BadReplies != 0 {
		t.Fatalf("accounting: %+v", r)
	}
	if service.max.Load() != 1 || int(service.calls.Load()) != r.Sent+1 {
		t.Fatalf("unbounded or retried calls: max=%d calls=%d sent=%d", service.max.Load(), service.calls.Load(), r.Sent)
	}
}
