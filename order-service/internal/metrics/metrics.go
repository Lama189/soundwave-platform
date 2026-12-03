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

	OrderOperationsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "order_operations_total",
			Help: "Total number of order service operations.",
		},
		[]string{"action", "status"},
	)

	OrderOperationDurationSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "order_operation_duration_seconds",
			Help:    "Order service operation duration in seconds.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"action"},
	)
)

func ObserveOrderOperation(action string, start time.Time, err error) {
	status := "success"
	if err != nil {
		status = "error"
	}
	OrderOperationsTotal.WithLabelValues(action, status).Inc()
	OrderOperationDurationSeconds.WithLabelValues(action).Observe(time.Since(start).Seconds())
}
