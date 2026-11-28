package grpcroute

import (
	"context"
	"errors"
	"testing"
	"time"

	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/operation"
	"approvalrouter/internal/route"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type blockingCalculator struct{ seen chan context.Context }

func (b blockingCalculator) Calculate(ctx context.Context, _ route.Request) (route.Result, error) {
	b.seen <- ctx
	<-ctx.Done()
	return route.Result{}, ctx.Err()
}

func TestWireServerDeadlineAndCancellation(t *testing.T) {
	c := Control{Timeout: 30 * time.Millisecond, Limit: operation.NewLimit(1)}
	seen := make(chan context.Context, 1)
	result, err := callWireOptions(t, blockingCalculator{seen}, request(), grpc.UnaryInterceptor(c.Interceptor))
	if result != nil || status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("deadline reply: %v %v", result, err)
	}
	if ctx := <-seen; ctx.Err() == nil {
		t.Fatal("downstream context still active")
	}
	if c.Limit.Active() != 0 {
		t.Fatal("cancelled calculation retained slot")
	}
}

func TestControlRejectsOverloadAndPreservesShortClientDeadline(t *testing.T) {
	c := Control{Timeout: time.Second, Limit: operation.NewLimit(1), Lifecycle: &operation.Lifecycle{}}
	release, err := c.Limit.TryAcquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	called := false
	handler := func(ctx context.Context, input any) (any, error) { called = true; return nil, nil }
	if _, err := c.Interceptor(context.Background(), nil, nil, handler); status.Code(err) != codes.ResourceExhausted || called {
		t.Fatalf("overload: %v", err)
	}
	release()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	expected, _ := ctx.Deadline()
	_, err = c.Interceptor(ctx, nil, nil, func(ctx context.Context, input any) (any, error) {
		got, _ := ctx.Deadline()
		if !got.Equal(expected) {
			t.Fatal("client deadline extended")
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c.Lifecycle.Stop()
	if _, err := c.Interceptor(context.Background(), nil, nil, handler); status.Code(err) != codes.Unavailable {
		t.Fatalf("stopping: %v", err)
	}
}

func TestPermanentDatabaseAndSnapshotFailuresAreNotRetryable(t *testing.T) {
	for _, err := range []error{catalogpg.ErrInvalidSnapshot, &pgconn.PgError{Code: "42P01", Message: "missing table"}, &pgconn.PgError{Code: "22000", Message: "invalid stored data"}} {
		if code := status.Code(mapError(err)); code != codes.Internal {
			t.Fatalf("permanent %v mapped to %s", err, code)
		}
	}
	if status.Code(mapError(&pgconn.PgError{Code: "57P01"})) != codes.Unavailable {
		t.Fatal("database shutdown should be transient")
	}
	if status.Code(mapError(errors.New("unexpected calculator bug"))) != codes.Internal {
		t.Fatal("unknown failure is retryable")
	}
}

func TestComplexityLimitIsNonRetryableExhaustion(t *testing.T) {
	if code := status.Code(mapError(route.ErrCalculationLimit)); code != codes.ResourceExhausted {
		t.Fatal(code)
	}
}
