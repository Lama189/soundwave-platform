package http

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Lama189/soundwave-platform/payment-service/internal/metrics"
	pkglogger "github.com/Lama189/soundwave-platform/pkg/logger"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func NewRouter(webhookHandler *WebhookHandler, paymeClickHandler *PaymeClickHandler, logger *slog.Logger) *chi.Mux {
	if logger == nil {
		logger = slog.Default()
	}

	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(requestIDContextMiddleware)
	r.Use(middleware.RealIP)
	r.Use(observabilityMiddleware(logger))
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(10 * time.Second))

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		SendJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	if paymeClickHandler != nil {
		r.Post("/webhooks/payme", paymeClickHandler.PaymeRPC)
		r.Post("/webhooks/click/prepare", paymeClickHandler.ClickPrepare)
		r.Post("/webhooks/click/complete", paymeClickHandler.ClickComplete)
	}

	r.Post("/webhooks/{provider}", webhookHandler.HandleWebhook)

	return r
}

func requestIDContextMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reqID := middleware.GetReqID(r.Context()); reqID != "" {
			r = r.WithContext(pkglogger.WithRequestID(r.Context(), reqID))
		}
		next.ServeHTTP(w, r)
	})
}

func observabilityMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()

			next.ServeHTTP(ww, r)

			path := r.URL.Path
			if rctx := chi.RouteContext(r.Context()); rctx != nil && rctx.RoutePattern() != "" {
				path = rctx.RoutePattern()
			}

			statusCode := ww.Status()
			if statusCode == 0 {
				statusCode = http.StatusOK
			}

			duration := time.Since(start)
			metrics.HTTPRequestsTotal.WithLabelValues(r.Method, path, strconv.Itoa(statusCode)).Inc()
			metrics.HTTPRequestDurationSeconds.WithLabelValues(r.Method, path).Observe(duration.Seconds())

			logger.InfoContext(r.Context(), "http request completed",
				slog.String("method", r.Method),
				slog.String("path", path),
				slog.Int("status_code", statusCode),
				slog.Int64("duration_ms", duration.Milliseconds()),
			)
		})
	}
}
