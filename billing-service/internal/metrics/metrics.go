package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	BillingOperationsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "billing_operations_total",
			Help: "Total number of billing service operations.",
		},
		[]string{"entity", "action", "status"},
	)

	BillingOperationDurationSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "billing_operation_duration_seconds",
			Help:    "Billing service operation duration in seconds.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"entity", "action"},
	)

	BillingFXCacheOperationsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "billing_fx_cache_operations_total",
			Help: "Total number of FX rate cache operations.",
		},
		[]string{"operation", "result"},
	)
)

func ObserveBillingOperation(entity, action string, start time.Time, err error) {
	status := "success"
	if err != nil {
		status = "error"
	}
	BillingOperationsTotal.WithLabelValues(entity, action, status).Inc()
	BillingOperationDurationSeconds.WithLabelValues(entity, action).Observe(time.Since(start).Seconds())
}

func RecordFXCacheOperation(operation, result string) {
	BillingFXCacheOperationsTotal.WithLabelValues(operation, result).Inc()
}
