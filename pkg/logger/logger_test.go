package logger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/Lama189/soundwave-platform/pkg/logger"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestRequestIDContext(t *testing.T) {
	if got := logger.RequestIDFromContext(nil); got != "" {
		t.Errorf("expected empty request id for nil ctx, got %q", got)
	}
	if got := logger.RequestIDFromContext(context.Background()); got != "" {
		t.Errorf("expected empty request id for empty ctx, got %q", got)
	}

	ctx := logger.WithRequestID(context.Background(), "req-123")
	if got := logger.RequestIDFromContext(ctx); got != "req-123" {
		t.Errorf("expected req-123, got %q", got)
	}
}

func TestContextHandler_InjectsRequestAndTraceIDs(t *testing.T) {
	var buf bytes.Buffer
	base := slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})
	log := slog.New(logger.NewContextHandler(base)).With(slog.String("service", "test-svc"))

	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()

	ctx, span := tp.Tracer("test").Start(context.Background(), "op")
	defer span.End()
	ctx = logger.WithRequestID(ctx, "req-42")

	log.InfoContext(ctx, "hello world")

	var decoded map[string]any
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("failed to decode log JSON: %v", err)
	}

	if decoded["request_id"] != "req-42" {
		t.Errorf("expected request_id=req-42, got %v", decoded["request_id"])
	}
	if decoded["trace_id"] != span.SpanContext().TraceID().String() {
		t.Errorf("expected trace_id=%s, got %v", span.SpanContext().TraceID(), decoded["trace_id"])
	}
	if decoded["span_id"] != span.SpanContext().SpanID().String() {
		t.Errorf("expected span_id=%s, got %v", span.SpanContext().SpanID(), decoded["span_id"])
	}
	if decoded["service"] != "test-svc" {
		t.Errorf("expected service=test-svc, got %v", decoded["service"])
	}
}

func TestNewLogger(t *testing.T) {
	jsonLog := logger.New("warn", "json", "svc-a")
	if jsonLog == nil {
		t.Fatal("expected non-nil json logger")
	}
	textLog := logger.New("debug", "text", "svc-b")
	if textLog == nil {
		t.Fatal("expected non-nil text logger")
	}
}
