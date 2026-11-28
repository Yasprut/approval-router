package grpcroute

import (
	"context"
	"net"
	"testing"
	"time"

	routev1 "approvalrouter/api/route/v1"
	"approvalrouter/internal/availability"
	"approvalrouter/internal/rebac/openfga"
	"approvalrouter/internal/route"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type fakeCalculator struct {
	result route.Result
	err    error
}

func (f fakeCalculator) Calculate(context.Context, route.Request) (route.Result, error) {
	return f.result, f.err
}

func resultContext() route.Context {
	return route.Context{ConfigurationVersionID: "v1", AvailabilityVersionID: "2",
		EvaluatedAt: time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC), AvailabilityDate: availability.Date("2026-10-04")}
}

func callWire(t *testing.T, calculator Calculator, request *routev1.AccessRequest) (*routev1.RouteCalculation, error) {
	return callWireOptions(t, calculator, request)
}

func callWireOptions(t *testing.T, calculator Calculator, request *routev1.AccessRequest, options ...grpc.ServerOption) (*routev1.RouteCalculation, error) {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(options...)
	routev1.RegisterRouteServiceServer(server, Server{Calculator: calculator})
	go server.Serve(listener)
	defer server.Stop()
	connection, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return routev1.NewRouteServiceClient(connection).CalculateRoute(ctx, request)
}

func request() *routev1.AccessRequest {
	return &routev1.AccessRequest{RequesterId: "requester", ResourceId: "pg143", AccessTypeId: "read"}
}

func TestGRPCWireReadyAndUnresolved(t *testing.T) {
	ready := route.Result{Context: resultContext(), Ready: []route.Stage{{Tasks: []route.Task{{ID: "task-1", Name: "Owner", ApprovalResourceID: "pg143", Mode: "any_one", CandidateUserIDs: []string{"anna"}}}}}}
	output, err := callWire(t, fakeCalculator{result: ready}, request())
	if err != nil || output.GetReady() == nil || len(output.GetReady().Stages) != 1 || output.GetReady().Stages[0].Tasks[0].ApprovalMode != routev1.ApprovalMode_APPROVAL_MODE_ANY_ONE {
		t.Fatalf("ready wire = %+v, %v", output, err)
	}
	unresolved := route.Result{Context: resultContext(), Reasons: []route.Reason{{Code: "NO_MATCHING_POLICY", Message: "No policy", ResourceID: "pg143"}}}
	output, err = callWire(t, fakeCalculator{result: unresolved}, request())
	if err != nil || output.GetUnresolved() == nil || output.GetReady() != nil || output.GetUnresolved().Reasons[0].Code != "NO_MATCHING_POLICY" {
		t.Fatalf("unresolved wire = %+v, %v", output, err)
	}
}

func TestGRPCRejectsInvalidInputsAndNeverSendsInvalidPlan(t *testing.T) {
	checks := []struct {
		name       string
		calculator Calculator
		input      *routev1.AccessRequest
		code       codes.Code
	}{
		{"bad request", fakeCalculator{}, &routev1.AccessRequest{}, codes.InvalidArgument},
		{"unknown requester", fakeCalculator{err: route.ErrUnknownRequester}, request(), codes.NotFound},
		{"dependency failure", fakeCalculator{err: openfga.ErrUnavailable}, request(), codes.Unavailable},
		{"empty ready task", fakeCalculator{result: route.Result{Context: resultContext(), Ready: []route.Stage{{Tasks: []route.Task{{ID: "task-1", Name: "Owner", ApprovalResourceID: "pg143", Mode: "all"}}}}}}, request(), codes.Internal},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			output, err := callWire(t, check.calculator, check.input)
			if output != nil || status.Code(err) != check.code {
				t.Fatalf("response = %+v, error = %v, want %s", output, err, check.code)
			}
		})
	}
}

func TestGRPCMixedParallelStageKeepsIndependentTasksForSamePerson(t *testing.T) {
	r := route.Result{Context: resultContext(), Ready: []route.Stage{{Tasks: []route.Task{
		{ID: "protected-task", Name: "Security", ApprovalResourceID: "pg143", Mode: "any_one", CandidateUserIDs: []string{"anna"}},
		{ID: "ordinary-task", Name: "Private check", ApprovalResourceID: "pg143", Mode: "all", CandidateUserIDs: []string{"anna"}},
	}}, {Tasks: []route.Task{{ID: "next-task", Name: "Final", ApprovalResourceID: "pg143", Mode: "any_one", CandidateUserIDs: []string{"anna"}}}}}}
	out, err := callWire(t, fakeCalculator{result: r}, request())
	if err != nil || out.GetReady() == nil || len(out.GetReady().Stages) != 2 || len(out.GetReady().Stages[0].Tasks) != 2 {
		t.Fatalf("parallel wire: %+v %v", out, err)
	}
	tasks := out.GetReady().Stages[0].Tasks
	if tasks[0].TaskId == tasks[1].TaskId || tasks[0].ApprovalMode != routev1.ApprovalMode_APPROVAL_MODE_ANY_ONE || tasks[1].ApprovalMode != routev1.ApprovalMode_APPROVAL_MODE_ALL {
		t.Fatal(tasks)
	}
}
