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

	UserOperationsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "user_operations_total",
			Help: "Total number of user service operations.",
		},
		[]string{"action", "status"},
	)

	UserOperationDurationSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "user_operation_duration_seconds",
			Help:    "User service operation duration in seconds.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"action"},
	)

	UserCacheOperationsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "user_cache_operations_total",
			Help: "Total number of user cache operations.",
		},
		[]string{"operation", "result"},
	)
)

func ObserveUserOperation(action string, start time.Time, err error) {
	status := "success"
	if err != nil {
		status = "error"
	}
	UserOperationsTotal.WithLabelValues(action, status).Inc()
	UserOperationDurationSeconds.WithLabelValues(action).Observe(time.Since(start).Seconds())
}

func RecordCacheOperation(operation, result string) {
	UserCacheOperationsTotal.WithLabelValues(operation, result).Inc()
}
