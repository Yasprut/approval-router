package openfga

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"approvalrouter/internal/operation"
)

func TestDependencyLimitBoundsWorkAndWaitUsesDeadline(t *testing.T) {
	limit := operation.NewLimit(1)
	release, _ := limit.TryAcquire(context.Background())
	calls := 0
	c := Client{BaseURL: "http://openfga.test", Limit: limit, HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { calls++; return checkResponse(`{"allowed":true}`), nil })}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := c.check(ctx, "store", "model", Tuple{User: "user:a", Relation: "owner", Object: "resource:x"})
	if !errors.Is(err, context.DeadlineExceeded) || calls != 0 {
		t.Fatalf("dependency started after budget expired: %v %d", err, calls)
	}
	release()
	if _, err := c.check(context.Background(), "store", "model", Tuple{}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || limit.Active() != 0 {
		t.Fatal("dependency did not recover")
	}
}

func TestInvalidOpenFGAResponsesArePermanent(t *testing.T) {
	for _, response := range []struct {
		code int
		body string
	}{{400, `{}`}, {200, `not JSON`}, {200, `{}`}, {200, strings.Repeat("x", (4<<20)+1)}} {
		c := Client{BaseURL: "http://openfga.test", HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			r := checkResponse(response.body)
			r.StatusCode = response.code
			return r, nil
		})}}
		if _, err := c.check(context.Background(), "s", "m", Tuple{}); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("response %d treated as retryable: %v", response.code, err)
		}
	}
}
