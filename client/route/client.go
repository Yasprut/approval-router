// Package route provides a bounded integration client for the route API.
package route

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"

	routev1 "approvalrouter/api/route/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Options struct {
	Timeout        time.Duration
	AttemptTimeout time.Duration
	MaxAttempts    int
	MaxConcurrent  int
	Backoff        time.Duration
}

func DefaultOptions() Options {
	return Options{Timeout: 15 * time.Second, AttemptTimeout: 5 * time.Second, MaxAttempts: 2, MaxConcurrent: 4, Backoff: 100 * time.Millisecond}
}

type Client struct {
	rpc     routev1.RouteServiceClient
	options Options
	slots   chan struct{}
}

// Disable configured gRPC/proxy retry layers when using this explicit retry
// budget. Slots cover the whole operation, including backoff between attempts.
func New(rpc routev1.RouteServiceClient, options Options) (*Client, error) {
	if rpc == nil || options.Timeout <= 0 || options.AttemptTimeout <= 0 || options.MaxAttempts < 1 || options.MaxAttempts > 5 || options.MaxConcurrent < 1 || options.Backoff <= 0 || options.Backoff > time.Minute {
		return nil, fmt.Errorf("invalid route client options")
	}
	return &Client{rpc: rpc, options: options, slots: make(chan struct{}, options.MaxConcurrent)}, nil
}

func (c *Client) CalculateRoute(ctx context.Context, request *routev1.AccessRequest) (*routev1.RouteCalculation, error) {
	if err := routev1.ValidateAccessRequest(request); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	ctx, cancel := context.WithTimeout(ctx, c.options.Timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	default:
		return nil, status.Error(codes.ResourceExhausted, "route client concurrency limit reached")
	}
	for attempt := 0; attempt < c.options.MaxAttempts; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, c.options.AttemptTimeout)
		result, err := c.rpc.CalculateRoute(attemptCtx, request)
		attemptErr := attemptCtx.Err()
		cancel()
		if attemptErr != nil {
			return nil, status.FromContextError(attemptErr).Err()
		}
		if err == nil {
			if err := routev1.ValidateRouteCalculation(result); err != nil {
				return nil, status.Error(codes.Internal, "invalid route reply: "+err.Error())
			}
			return result, nil
		}
		if ctx.Err() != nil {
			return nil, status.FromContextError(ctx.Err()).Err()
		}
		// Business unresolved is returned above, and overload/deadline/permanent
		// errors are never retried here. Only transient UNAVAILABLE is retried.
		if status.Code(err) != codes.Unavailable || attempt+1 == c.options.MaxAttempts {
			return nil, err
		}
		backoff := c.options.Backoff * time.Duration(1<<attempt)
		wait := backoff/2 + time.Duration(rand.Int64N(int64(backoff/2)+1))
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, status.FromContextError(ctx.Err()).Err()
		}
	}
	panic("unreachable retry loop")
}
