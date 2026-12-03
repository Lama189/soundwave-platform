package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	GRPCRequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "grpc_requests_total",
			Help: "Total number of gRPC requests.",
		},
		[]string{"method", "code"},
	)

	GRPCRequestDurationSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "grpc_request_duration_seconds",
			Help:    "gRPC request duration in seconds.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"method"},
	)

	GRPCRequestsInProgress = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "grpc_requests_in_progress",
			Help: "Current gRPC requests in progress.",
		},
		[]string{"method"},
	)

	CatalogOperationsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "catalog_operations_total",
			Help: "Total number of catalog service operations.",
		},
		[]string{"entity", "action", "status"},
	)

	CatalogOperationDurationSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "catalog_operation_duration_seconds",
			Help:    "Catalog service operation duration in seconds.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"entity", "action"},
	)
)

func ObserveCatalogOperation(entity, action string, start time.Time, err error) {
	status := "success"
	if err != nil {
		status = "error"
	}
	CatalogOperationsTotal.WithLabelValues(entity, action, status).Inc()
	CatalogOperationDurationSeconds.WithLabelValues(entity, action).Observe(time.Since(start).Seconds())
}
