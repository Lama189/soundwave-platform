package tracing

import (
	"context"
	"encoding/json"

	"github.com/Lama189/soundwave-platform/pkg/logger"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

const requestIDCarrierKey = "x-request-id"

// MarshalTraceContext serializes the active OpenTelemetry trace context and
// request_id from ctx into JSON bytes suitable for outbox persistence.
// Returns nil when neither a valid trace context nor a request_id is present.
func MarshalTraceContext(ctx context.Context) []byte {
	if ctx == nil {
		return nil
	}

	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)

	if reqID := logger.RequestIDFromContext(ctx); reqID != "" {
		carrier[requestIDCarrierKey] = reqID
	}

	if len(carrier) == 0 {
		return nil
	}

	data, err := json.Marshal(carrier)
	if err != nil {
		return nil
	}
	return data
}

// UnmarshalTraceContext restores OpenTelemetry trace context and request_id
// from serialized JSON bytes onto ctx.
func UnmarshalTraceContext(ctx context.Context, raw []byte) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(raw) == 0 {
		return ctx
	}

	var carrier propagation.MapCarrier
	if err := json.Unmarshal(raw, &carrier); err != nil || len(carrier) == 0 {
		return ctx
	}

	if reqID := carrier[requestIDCarrierKey]; reqID != "" {
		ctx = logger.WithRequestID(ctx, reqID)
	}

	return otel.GetTextMapPropagator().Extract(ctx, carrier)
}
