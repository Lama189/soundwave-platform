package tracing_test

import (
	"context"
	"testing"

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
