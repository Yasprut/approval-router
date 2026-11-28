package grpcroute

import (
	"context"
	"time"

	routev1 "approvalrouter/api/route/v1"
	"approvalrouter/internal/operation"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Control struct {
	Timeout   time.Duration
	Limit     *operation.Limit
	Lifecycle *operation.Lifecycle
	Metrics   *operation.Metrics
}

func (c Control) Interceptor(ctx context.Context, input any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (output any, err error) {
	started := time.Now()
	ctx, counter := operation.CountCalls(ctx)
	defer func() {
		outcome := status.Code(err).String()
		if result, ok := output.(*routev1.RouteCalculation); ok && err == nil {
			if result.GetReady() != nil {
				outcome = "ready"
			} else {
				outcome = "unresolved"
			}
		}
		c.Metrics.Request("grpc_route", outcome, started)
		c.Metrics.RequestCalls("grpc_route", counter.Load())
	}()
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	if c.Lifecycle != nil {
		if err := c.Lifecycle.Check(); err != nil {
			return nil, status.Error(codes.Unavailable, err.Error())
		}
	}
	release, err := c.Limit.TryAcquire(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	defer release()
	output, err = handler(ctx, input)
	if ctx.Err() != nil {
		return nil, mapError(ctx.Err())
	}
	return output, err
}
