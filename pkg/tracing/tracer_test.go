package tracing_test

import (
	"context"
	"testing"

	"github.com/Lama189/soundwave-platform/pkg/logger"
	"github.com/Lama189/soundwave-platform/pkg/tracing"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

func TestInit_Disabled(t *testing.T) {
	shutdown, err := tracing.Init(context.Background(), tracing.Config{
		Enabled:     false,
		ServiceName: "test-svc",
	})
	if err != nil {
		t.Fatalf("Init(disabled) error = %v", err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown(disabled) error = %v", err)
	}
}

func TestAMQPHeadersPropagation(t *testing.T) {
	if _, err := tracing.Init(context.Background(), tracing.Config{Enabled: false}); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()

	ctx, span := tp.Tracer("test").Start(context.Background(), "publish")
	defer span.End()

	headers := tracing.InjectAMQPHeaders(ctx, nil)
	traceparent, ok := headers["traceparent"].(string)
	if !ok || traceparent == "" {
		t.Fatalf("expected traceparent header, got %+v", headers)
	}

	extracted := tracing.ExtractAMQPHeaders(context.Background(), map[string]any{
		"traceparent": []byte(traceparent),
	})
	sc := trace.SpanFromContext(extracted).SpanContext()
	if !sc.IsValid() {
		t.Fatal("expected valid extracted SpanContext")
	}
	if sc.TraceID() != span.SpanContext().TraceID() {
		t.Errorf("trace_id mismatch: got %s, want %s", sc.TraceID(), span.SpanContext().TraceID())
	}

	unchanged := tracing.ExtractAMQPHeaders(context.Background(), nil)
	if trace.SpanFromContext(unchanged).SpanContext().IsValid() {
		t.Error("expected invalid SpanContext for empty headers")
	}
}

func TestTraceContextSerialization(t *testing.T) {
	if _, err := tracing.Init(context.Background(), tracing.Config{Enabled: false}); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	if raw := tracing.MarshalTraceContext(context.Background()); raw != nil {
		t.Fatalf("expected nil for empty context, got %s", string(raw))
	}

	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()

	ctx, span := tp.Tracer("test").Start(context.Background(), "create-outbox")
	defer span.End()
	ctx = logger.WithRequestID(ctx, "req-12345")

	raw := tracing.MarshalTraceContext(ctx)
	if len(raw) == 0 {
		t.Fatal("expected non-empty serialized trace context")
	}

	restored := tracing.UnmarshalTraceContext(context.Background(), raw)
	sc := trace.SpanFromContext(restored).SpanContext()
	if !sc.IsValid() {
		t.Fatal("expected valid restored SpanContext")
	}
	if sc.TraceID() != span.SpanContext().TraceID() {
		t.Errorf("trace_id mismatch: got %s, want %s", sc.TraceID(), span.SpanContext().TraceID())
	}
	if gotReqID := logger.RequestIDFromContext(restored); gotReqID != "req-12345" {
		t.Errorf("request_id mismatch: got %q, want %q", gotReqID, "req-12345")
	}

	// Invalid JSON or empty bytes should safely return the input context.
	base := logger.WithRequestID(context.Background(), "base-req")
	if got := logger.RequestIDFromContext(tracing.UnmarshalTraceContext(base, []byte("not-json"))); got != "base-req" {
		t.Errorf("expected base request_id on invalid json, got %q", got)
	}
}
