// Package metrics exposes the runtime's Prometheus surface.
package metrics

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics owns the runtime registry. It is intentionally separate from the
// shared observability registry (which is package-private) so this service can
// be scraped independently.
type Metrics struct {
	registry *prometheus.Registry
	runs     *prometheus.CounterVec
	duration *prometheus.HistogramVec
	skipped  *prometheus.CounterVec
}

// New builds the registry and registers the runtime metrics.
func New() *Metrics {
	registry := prometheus.NewRegistry()
	runs := prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "agents_im",
		Subsystem: "agent_runtime",
		Name:      "runs_total",
		Help:      "Agent runs by terminal status.",
	}, []string{"status"})
	duration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "agents_im",
		Subsystem: "agent_runtime",
		Name:      "run_duration_seconds",
		Help:      "Time from trigger claim to reply/settlement.",
		Buckets:   []float64{0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60},
	}, []string{"status"})
	skipped := prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "agents_im",
		Subsystem: "agent_runtime",
		Name:      "runs_skipped_total",
		Help:      "Triggers skipped before a model call, by reason.",
	}, []string{"reason"})
	registry.MustRegister(runs, duration, skipped)
	return &Metrics{registry: registry, runs: runs, duration: duration, skipped: skipped}
}

// RunFinished records a terminal run.
func (m *Metrics) RunFinished(status string, elapsed time.Duration) {
	if m == nil {
		return
	}
	m.runs.WithLabelValues(status).Inc()
	m.duration.WithLabelValues(status).Observe(elapsed.Seconds())
}

// RunSkipped records an idempotency/recursion skip.
func (m *Metrics) RunSkipped(reason string) {
	if m == nil {
		return
	}
	m.skipped.WithLabelValues(reason).Inc()
}

// Handler returns the /metrics handler.
func (m *Metrics) Handler() http.Handler {
	if m == nil {
		return http.NotFoundHandler()
	}
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}
