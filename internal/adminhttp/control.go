package adminhttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"approvalrouter/internal/operation"
)

type Control struct {
	Timeout   time.Duration
	Limit     *operation.Limit
	ReadLimit *operation.Limit
	Lifecycle *operation.Lifecycle
	Metrics   *operation.Metrics
}

func (c Control) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/admin/") && !strings.HasPrefix(r.URL.Path, "/api/v1/") {
			next.ServeHTTP(w, r)
			return
		}
		started := time.Now()
		writer := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		metricName := "admin"
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			metricName = "integration_http"
		}
		defer func() { c.Metrics.Request(metricName, strconv.Itoa(writer.status), started) }()
		ctx, cancel := context.WithTimeout(r.Context(), c.Timeout)
		defer cancel()
		// Cancel a slow body read/write at the same budget. Context cancellation
		// alone does not interrupt reading an HTTP request body from a socket.
		deadline, _ := ctx.Deadline()
		readDeadline := time.Now().Add(10 * time.Second)
		if deadline.Before(readDeadline) {
			readDeadline = deadline
		}
		controller := http.NewResponseController(writer)
		_ = controller.SetReadDeadline(readDeadline)
		_ = controller.SetWriteDeadline(deadline)
		ctx, counter := operation.CountCalls(ctx)
		defer func() { c.Metrics.RequestCalls(metricName, counter.Load()) }()
		if c.Lifecycle != nil {
			if err := c.Lifecycle.Check(); err != nil {
				writeControlError(writer, r, err)
				return
			}
		}
		// UI loads independent read-only lists concurrently. Bound writes and
		// expensive calculations without rejecting those small navigation reads.
		limit := c.Limit
		if r.Method == http.MethodGet {
			limit = c.ReadLimit
		}
		if limit != nil {
			release, err := limit.TryAcquire(ctx)
			if err != nil {
				writeControlError(writer, r, err)
				return
			}
			defer release()
		}
		next.ServeHTTP(writer, r.WithContext(ctx))
	})
}

func writeControlError(w http.ResponseWriter, r *http.Request, err error) {
	if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
		writeError(w, err)
		return
	}
	status, code := http.StatusServiceUnavailable, "TEMPORARILY_UNAVAILABLE"
	if errors.Is(err, operation.ErrOverloaded) {
		status, code = http.StatusTooManyRequests, "RATE_LIMITED"
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Retry-After", "3")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "urn:catalog-integration:problem:admission", "title": http.StatusText(status), "status": status, "code": code, "detail": "Повторите запрос позже с тем же ключом", "retryable": true})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }
