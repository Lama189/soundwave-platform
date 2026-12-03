package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Lama189/soundwave-platform/api-gateway/internal/config"
	deliveryHttp "github.com/Lama189/soundwave-platform/api-gateway/internal/delivery/http"
	"github.com/Lama189/soundwave-platform/api-gateway/internal/grpcclient"
	"github.com/Lama189/soundwave-platform/api-gateway/internal/infrastructure/jwt"
	artistUsecase "github.com/Lama189/soundwave-platform/api-gateway/internal/usecase/artist"
	orderUsecase "github.com/Lama189/soundwave-platform/api-gateway/internal/usecase/order"
	trackUsecase "github.com/Lama189/soundwave-platform/api-gateway/internal/usecase/track"
	"github.com/Lama189/soundwave-platform/pkg/logger"
	"github.com/Lama189/soundwave-platform/pkg/tracing"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc/connectivity"
)

func main() {
	cfg := config.MustLoad()

	log := logger.New(cfg.Log.Level, cfg.Log.Format, "api-gateway")
	slog.SetDefault(log)

	shutdownTracer, err := tracing.Init(context.Background(), tracing.Config{
		Enabled:     cfg.Tracing.Enabled,
		Endpoint:    cfg.Tracing.Endpoint,
		ServiceName: "api-gateway",
		SampleRate:  cfg.Tracing.SampleRate,
	})
	if err != nil {
		log.Warn("failed to init tracer", slog.String("error", err.Error()))
	}
	log.Info(
		"starting API Gateway",
		slog.String("env", cfg.Env),
		slog.String("port", cfg.HTTP.Port),
	)

	jwtValidator := jwt.NewValidator(cfg.JWT.SecretKey)

	clientMgr := grpcclient.NewManager(log)

	initCtx, cancelInit := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelInit()

	userConn, err := clientMgr.GetConn(initCtx, cfg.Services.User.Addr)
	if err != nil {
		log.Error(
			"failed to connect to user-service",
			slog.String("addr", cfg.Services.User.Addr),
			slog.String("error", err.Error()),
		)
		os.Exit(1)
	}

	catalogConn, err := clientMgr.GetConn(initCtx, cfg.Services.Catalog.Addr)
	if err != nil {
		log.Error(
			"failed to connect to catalog-service",
			slog.String("addr", cfg.Services.Catalog.Addr),
			slog.String("error", err.Error()),
		)
		os.Exit(1)
	}

	orderConn, err := clientMgr.GetConn(initCtx, cfg.Services.Order.Addr)
	if err != nil {
		log.Error(
			"failed to connect to order-service",
			slog.String("addr", cfg.Services.Order.Addr),
			slog.String("error", err.Error()),
		)
		os.Exit(1)
	}

	userSvcClient := grpcclient.NewUserClient(userConn, cfg.Services.User.Timeout)
	catalogSvcClient := grpcclient.NewArtistClient(catalogConn, cfg.Services.Catalog.Timeout)
	trackSvcClient := grpcclient.NewTrackClient(catalogConn, cfg.Services.Catalog.Timeout)
	albumSvcClient := grpcclient.NewAlbumClient(catalogConn, cfg.Services.Catalog.Timeout)
	playlistSvcClient := grpcclient.NewPlaylistClient(catalogConn, cfg.Services.Catalog.Timeout)
	orderSvcClient := grpcclient.NewOrderClient(orderConn, cfg.Services.Order.Timeout)

	becomeArtistUseCase := artistUsecase.NewBecomeArtistUseCase(catalogSvcClient, userSvcClient, log)
	uploadTrackUseCase := trackUsecase.NewUploadTrackUseCase(trackSvcClient, log)
	confirmUploadUseCase := trackUsecase.NewConfirmUploadUseCase(trackSvcClient, log)
	completeProcessingUseCase := trackUsecase.NewCompleteProcessingUseCase(trackSvcClient, log)
	failProcessingUseCase := trackUsecase.NewFailProcessingUseCase(trackSvcClient, log)
	getTrackStreamUseCase := trackUsecase.NewGetTrackStreamUseCase(trackSvcClient, log)
	getTrackUseCase := trackUsecase.NewGetTrackUseCase(trackSvcClient, log)
	likeTrackUseCase := trackUsecase.NewLikeTrackUseCase(trackSvcClient, log)
	unlikeTrackUseCase := trackUsecase.NewUnlikeTrackUseCase(trackSvcClient, log)
	createOrderUseCase := orderUsecase.NewCreateOrderUseCase(orderSvcClient, log)

	userHandler := deliveryHttp.NewUserHandler(userSvcClient)
	artistHandler := deliveryHttp.NewArtistHandler(catalogSvcClient, becomeArtistUseCase)
	albumHandler := deliveryHttp.NewAlbumHandler(albumSvcClient)
	playlistHandler := deliveryHttp.NewPlaylistHandler(playlistSvcClient)
	trackHandler := deliveryHttp.NewTrackHandler(
		uploadTrackUseCase,
		confirmUploadUseCase,
		completeProcessingUseCase,
		failProcessingUseCase,
		getTrackStreamUseCase,
		getTrackUseCase,
		likeTrackUseCase,
		unlikeTrackUseCase,
	)
	orderHandler := deliveryHttp.NewOrderHandler(createOrderUseCase)

	router := deliveryHttp.NewRouter(userHandler, artistHandler, trackHandler, albumHandler, playlistHandler, orderHandler, jwtValidator, log.With("component", "http"))

	srv := &http.Server{
		Addr:         cfg.HTTP.Port,
		Handler:      otelhttp.NewHandler(router, "api-gateway"),
		ReadTimeout:  cfg.HTTP.ReadTimeout,
		WriteTimeout: cfg.HTTP.WriteTimeout,
		IdleTimeout:  cfg.HTTP.IdleTimeout,
	}

	metricsMux := http.NewServeMux()
	metricsMux.Handle("/metrics", promhttp.Handler())
	metricsMux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		deps := map[string]connectivity.State{
			"user-service":    userConn.GetState(),
			"catalog-service": catalogConn.GetState(),
			"order-service":   orderConn.GetState(),
		}
		for name, state := range deps {
			if state == connectivity.Shutdown || state == connectivity.TransientFailure {
				log.WarnContext(r.Context(), "healthz check failed", slog.String("dependency", name), slog.String("state", state.String()))
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"status":"unhealthy","dependency":"` + name + `"}`))
				return
			}
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	metricsSrv := &http.Server{
		Addr:              cfg.Metrics.Port,
		Handler:           metricsMux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Info("HTTP server listening", slog.String("addr", cfg.HTTP.Port))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("HTTP server failed", slog.String("error", err.Error()))
			os.Exit(1)
		}
	}()

	go func() {
		log.Info("starting HTTP observability server", slog.String("addr", cfg.Metrics.Port))
		if err := metricsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("observability HTTP server failed", slog.String("error", err.Error()))
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Info("shutting down API Gateway...")

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("HTTP server forced to shutdown", slog.String("error", err.Error()))
	}
	if err := metricsSrv.Shutdown(shutdownCtx); err != nil {
		log.Error("observability HTTP server forced to shutdown", slog.String("error", err.Error()))
	}

	if err := clientMgr.Close(); err != nil {
		log.Error("failed to close gRPC connections", slog.String("error", err.Error()))
	}
	if shutdownTracer != nil {
		if err := shutdownTracer(shutdownCtx); err != nil {
			log.Error("failed to shutdown tracer", slog.String("error", err.Error()))
		}
	}

	log.Info("API Gateway stopped gracefully")
}
