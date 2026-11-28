package operation

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Labels are bounded operation names/statuses, never catalog IDs or requests.
type Metrics struct {
	Registry      *prometheus.Registry
	requests      *prometheus.CounterVec
	duration      *prometheus.HistogramVec
	fgaCalls      *prometheus.CounterVec
	fgaDuration   *prometheus.HistogramVec
	fgaPerRequest *prometheus.HistogramVec
}

func NewMetrics(pool *pgxpool.Pool, limits map[string]*Limit) *Metrics {
	m := &Metrics{Registry: prometheus.NewRegistry(),
		requests:      prometheus.NewCounterVec(prometheus.CounterOpts{Name: "router_requests_total", Help: "Completed or rejected requests."}, []string{"operation", "outcome"}),
		duration:      prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "router_request_seconds", Help: "Request time including admission.", Buckets: []float64{.001, .005, .01, .05, .1, .25, .5, 1, 2, 5, 10, 30, 60}}, []string{"operation", "outcome"}),
		fgaCalls:      prometheus.NewCounterVec(prometheus.CounterOpts{Name: "router_openfga_calls_total", Help: "OpenFGA HTTP calls."}, []string{"outcome"}),
		fgaDuration:   prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "router_openfga_call_seconds", Help: "OpenFGA time including admission."}, nil),
		fgaPerRequest: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "router_request_openfga_calls", Help: "OpenFGA HTTP calls per request.", Buckets: []float64{0, 1, 5, 10, 50, 100, 300, 1000, 3000, 10000}}, []string{"operation"}),
	}
	m.Registry.MustRegister(m.requests, m.duration, m.fgaCalls, m.fgaDuration, m.fgaPerRequest, prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))
	for name, limit := range limits {
		m.Registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "router_operations_active", Help: "Admitted operations.", ConstLabels: prometheus.Labels{"operation": name}}, func() float64 { return float64(limit.Active()) }))
		m.Registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "router_operations_waiting", Help: "Dependency callers awaiting admission.", ConstLabels: prometheus.Labels{"operation": name}}, func() float64 { return float64(limit.Waiting()) }))
	}
	if pool != nil {
		m.Registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "router_db_connections_acquired", Help: "Acquired catalog connections."}, func() float64 { return float64(pool.Stat().AcquiredConns()) }))
		m.Registry.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{Name: "router_db_acquire_seconds_total", Help: "Cumulative pool acquisition duration."}, func() float64 { return pool.Stat().AcquireDuration().Seconds() }))
		m.Registry.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{Name: "router_db_acquire_waits_total", Help: "Pool acquisitions that waited for a connection."}, func() float64 { return float64(pool.Stat().EmptyAcquireCount()) }))
		m.Registry.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{Name: "router_db_acquire_canceled_total", Help: "Cancelled pool acquisitions."}, func() float64 { return float64(pool.Stat().CanceledAcquireCount()) }))
	}
	return m
}

func (m *Metrics) Request(operation, outcome string, started time.Time) {
	if m == nil {
		return
	}
	m.requests.WithLabelValues(operation, outcome).Inc()
	m.duration.WithLabelValues(operation, outcome).Observe(time.Since(started).Seconds())
}
func (m *Metrics) OpenFGA(outcome string, started time.Time) {
	if m == nil {
		return
	}
	m.fgaCalls.WithLabelValues(outcome).Inc()
	m.fgaDuration.WithLabelValues().Observe(time.Since(started).Seconds())
}
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{})
}

type callCounterKey struct{}

func CountCalls(ctx context.Context) (context.Context, *atomic.Int64) {
	counter := &atomic.Int64{}
	return context.WithValue(ctx, callCounterKey{}, counter), counter
}
func DependencyCall(ctx context.Context) {
	if counter, ok := ctx.Value(callCounterKey{}).(*atomic.Int64); ok {
		counter.Add(1)
	}
}
func (m *Metrics) RequestCalls(operation string, count int64) {
	if m != nil {
		m.fgaPerRequest.WithLabelValues(operation).Observe(float64(count))
	}
}
