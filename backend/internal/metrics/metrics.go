// Package metrics defines Watt's Prometheus metrics in one place.
//
// Labels never carry home or user IDs: that would leak identities to the
// monitoring system and create one time series per customer.
package metrics

import (
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	httpRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "watt_http_requests_total",
		Help: "HTTP requests by method, route pattern and status code.",
	}, []string{"method", "route", "status"})

	httpDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "watt_http_request_duration_seconds",
		Help:    "HTTP request duration by route pattern, without WebSocket connections.",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
	}, []string{"method", "route"})

	// LiveConnections counts open live-data WebSockets.
	LiveConnections = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "watt_live_connections",
		Help: "Open live-data WebSocket connections.",
	})

	// IngestMessages counts device messages by outcome: stored, rejected
	// (can never succeed) or retried (temporary failure, will be tried again).
	IngestMessages = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "watt_ingest_messages_total",
		Help: "Device messages by kind and result (stored, rejected, retried).",
	}, []string{"kind", "result"})

	// IngestSamples counts telemetry rows actually added.
	IngestSamples = promauto.NewCounter(prometheus.CounterOpts{
		Name: "watt_ingest_samples_total",
		Help: "New telemetry samples stored (duplicates are not counted).",
	})

	jobRuns = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "watt_job_runs_total",
		Help: "Background job runs by result (ok, error).",
	}, []string{"job", "result"})

	jobLastSuccess = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "watt_job_last_success_timestamp_seconds",
		Help: "When each background job last succeeded.",
	}, []string{"job"})

	// Commands counts inverter commands by what became of them.
	Commands = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "watt_commands_total",
		Help: "Inverter commands by status (sent, applied, rejected, failed, expired).",
	}, []string{"status"})
)

func init() {
	// Export zeroes from the start, so alerts on these see a value, not a gap.
	for _, kind := range []string{"telemetry", "status"} {
		for _, result := range []string{"stored", "rejected", "retried"} {
			IngestMessages.WithLabelValues(kind, result)
		}
	}
	for _, s := range []string{"sent", "applied", "rejected", "failed", "expired"} {
		Commands.WithLabelValues(s)
	}
}

// ObserveHTTP records one finished request. Long-lived WebSockets are counted
// but kept out of the duration histogram.
func ObserveHTTP(method, route, status string, d time.Duration, websocket bool) {
	httpRequests.WithLabelValues(method, route, status).Inc()
	if !websocket {
		httpDuration.WithLabelValues(method, route).Observe(d.Seconds())
	}
}

// ObserveJob records one background job run.
func ObserveJob(job string, err error) {
	if err != nil {
		jobRuns.WithLabelValues(job, "error").Inc()
		return
	}
	jobRuns.WithLabelValues(job, "ok").Inc()
	jobLastSuccess.WithLabelValues(job).SetToCurrentTime()
}

// RegisterDependencies exports the state of the broker, the ingest queue and
// the database pool, read at scrape time.
func RegisterDependencies(pool *pgxpool.Pool, mqttUp func() bool, queued func() int) {
	gauge := func(name, help string, f func() float64) {
		promauto.NewGaugeFunc(prometheus.GaugeOpts{Name: name, Help: help}, f)
	}
	gauge("watt_mqtt_connected", "1 while connected to the MQTT broker.", func() float64 {
		if mqttUp() {
			return 1
		}
		return 0
	})
	gauge("watt_ingest_queue_length", "Device messages waiting to be stored.", func() float64 { return float64(queued()) })
	gauge("watt_db_connections_in_use", "Database connections in use.", func() float64 { return float64(pool.Stat().AcquiredConns()) })
	gauge("watt_db_connections_max", "Database connection limit.", func() float64 { return float64(pool.Stat().MaxConns()) })
}

// Handler serves the metrics page.
func Handler() http.Handler { return promhttp.Handler() }
