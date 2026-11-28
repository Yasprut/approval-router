package route

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	routev1 "approvalrouter/api/route/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type rpcFunc func(context.Context, *routev1.AccessRequest) (*routev1.RouteCalculation, error)

func (f rpcFunc) CalculateRoute(ctx context.Context, r *routev1.AccessRequest, _ ...grpc.CallOption) (*routev1.RouteCalculation, error) {
	return f(ctx, r)
}
func testRequest() *routev1.AccessRequest {
	return &routev1.AccessRequest{RequesterId: "r", ResourceId: "x", AccessTypeId: "read"}
}
func unresolved() *routev1.RouteCalculation {
	return &routev1.RouteCalculation{Context: &routev1.CalculationContext{ConfigurationVersionId: "v1", AvailabilityVersionId: "1", EvaluatedAt: timestamppb.Now(), AvailabilityDate: "2026-10-05"}, Result: &routev1.RouteCalculation_Unresolved{Unresolved: &routev1.UnresolvedRoute{Reasons: []*routev1.UnresolvedReason{{Code: "NO_MATCHING_POLICY", Message: "No policy"}}}}}
}
func options() Options {
	o := DefaultOptions()
	o.Backoff = time.Millisecond
	o.AttemptTimeout = 50 * time.Millisecond
	o.Timeout = 150 * time.Millisecond
	o.MaxConcurrent = 1
	return o
}

func TestOnlyUnavailableIsRetriedAndUnresolvedIsReturned(t *testing.T) {
	for _, code := range []codes.Code{codes.Unavailable, codes.ResourceExhausted, codes.Internal, codes.DeadlineExceeded, codes.InvalidArgument, codes.FailedPrecondition} {
		t.Run(code.String(), func(t *testing.T) {
			calls := 0
			c, err := New(rpcFunc(func(context.Context, *routev1.AccessRequest) (*routev1.RouteCalculation, error) {
				calls++
				if calls == 1 {
					return nil, status.Error(code, "failure")
				}
				return unresolved(), nil
			}), options())
			if err != nil {
				t.Fatal(err)
			}
			result, err := c.CalculateRoute(context.Background(), testRequest())
			if code == codes.Unavailable {
				if err != nil || calls != 2 || result.GetUnresolved() == nil {
					t.Fatalf("retry %v %v %d", result, err, calls)
				}
			} else if status.Code(err) != code || calls != 1 || result != nil {
				t.Fatalf("unexpected retry %v %v %d", result, err, calls)
			}
		})
	}
	var calls atomic.Int64
	c, _ := New(rpcFunc(func(context.Context, *routev1.AccessRequest) (*routev1.RouteCalculation, error) {
		calls.Add(1)
		return unresolved(), nil
	}), options())
	if _, err := c.CalculateRoute(context.Background(), testRequest()); err != nil || calls.Load() != 1 {
		t.Fatal("unresolved retried")
	}
}

func TestClientConcurrencyCancellationAndRetryBudget(t *testing.T) {
	entered := make(chan struct{}, 1)
	var calls atomic.Int64
	c, _ := New(rpcFunc(func(ctx context.Context, _ *routev1.AccessRequest) (*routev1.RouteCalculation, error) {
		calls.Add(1)
		entered <- struct{}{}
		<-ctx.Done()
		return nil, status.FromContextError(ctx.Err()).Err()
	}), options())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := c.CalculateRoute(ctx, testRequest()); done <- err }()
	<-entered
	if _, err := c.CalculateRoute(context.Background(), testRequest()); status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("unbounded concurrency: %v", err)
	}
	cancel()
	if err := <-done; status.Code(err) != codes.Canceled {
		t.Fatalf("cancel: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatal("cancelled attempt retried")
	}
	c, _ = New(rpcFunc(func(context.Context, *routev1.AccessRequest) (*routev1.RouteCalculation, error) {
		return nil, status.Error(codes.Unavailable, "down")
	}), options())
	if _, err := c.CalculateRoute(context.Background(), testRequest()); status.Code(err) != codes.Unavailable {
		t.Fatal(err)
	}
}

func TestClientRejectsInvalidReply(t *testing.T) {
	c, _ := New(rpcFunc(func(context.Context, *routev1.AccessRequest) (*routev1.RouteCalculation, error) {
		return &routev1.RouteCalculation{}, nil
	}), options())
	if result, err := c.CalculateRoute(context.Background(), testRequest()); result != nil || status.Code(err) != codes.Internal {
		t.Fatalf("invalid result accepted: %v %v", result, err)
	}
}
