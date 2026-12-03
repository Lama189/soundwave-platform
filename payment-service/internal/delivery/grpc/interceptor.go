package v1

import (
	"context"
	"log/slog"
	"time"

	applogger "github.com/Lama189/soundwave-platform/payment-service/internal/infrastructure/logger"
	"github.com/Lama189/soundwave-platform/payment-service/internal/metrics"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const requestIDMetadataKey = "x-request-id"

func UnaryServerInterceptor(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req any,
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (any, error) {
		reqID := extractOrGenerateRequestID(ctx)
		ctx = applogger.WithRequestID(ctx, reqID)

		metrics.GRPCRequestsInProgress.WithLabelValues(info.FullMethod).Inc()
		defer metrics.GRPCRequestsInProgress.WithLabelValues(info.FullMethod).Dec()

		start := time.Now()
		resp, err := handler(ctx, req)
		duration := time.Since(start)

		code := status.Code(err)
		metrics.GRPCRequestsTotal.WithLabelValues(info.FullMethod, code.String()).Inc()
		metrics.GRPCRequestDurationSeconds.WithLabelValues(info.FullMethod).Observe(duration.Seconds())

		attrs := []slog.Attr{
			slog.String("method", info.FullMethod),
			slog.String("grpc_code", code.String()),
			slog.Int64("duration_ms", duration.Milliseconds()),
		}

		switch {
		case code == codes.Internal || code == codes.Unknown:
			attrs = append(attrs, slog.Any("error", err))
			logger.LogAttrs(ctx, slog.LevelError, "grpc request failed", attrs...)
		case err != nil:
			attrs = append(attrs, slog.Any("error", err))
			logger.LogAttrs(ctx, slog.LevelWarn, "grpc request rejected", attrs...)
		default:
			logger.LogAttrs(ctx, slog.LevelInfo, "grpc request completed", attrs...)
		}

		return resp, err
	}
}

func extractOrGenerateRequestID(ctx context.Context) string {
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if vals := md.Get(requestIDMetadataKey); len(vals) > 0 && vals[0] != "" {
			return vals[0]
		}
	}
	return uuid.NewString()
}
