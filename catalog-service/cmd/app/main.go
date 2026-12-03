package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Lama189/soundwave-platform/catalog-service/internal/config"
	deliveryAmqp "github.com/Lama189/soundwave-platform/catalog-service/internal/delivery/amqp"
	deliveryGrpc "github.com/Lama189/soundwave-platform/catalog-service/internal/delivery/grpc"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/infrastructure/storage"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/repository/postgres"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/service/album"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/service/artist"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/service/playlist"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/service/track"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/service/user_purchase"
	"github.com/Lama189/soundwave-platform/catalog-service/internal/worker"
	catalogpb "github.com/Lama189/soundwave-platform/gen/go/catalog/v1"
	pkglogger "github.com/Lama189/soundwave-platform/pkg/logger"
	"github.com/Lama189/soundwave-platform/pkg/tracing"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg := config.MustLoad()
	logger := pkglogger.New(cfg.Log.Level, cfg.Log.Format, "catalog-service")
	slog.SetDefault(logger)

	shutdownTracer, err := tracing.Init(ctx, tracing.Config{
		Enabled:     cfg.Tracing.Enabled,
		Endpoint:    cfg.Tracing.Endpoint,
		ServiceName: "catalog-service",
		SampleRate:  cfg.Tracing.SampleRate,
	})
	if err != nil {
		logger.Warn("failed to init tracer", slog.Any("error", err))
	}

	pgPool, err := postgres.NewPool(ctx, postgres.Config{
		DSN: cfg.Postgres.URL,
	})
	if err != nil {
		logger.Error("failed to init postgres", slog.Any("error", err))
		os.Exit(1)
	}
	defer pgPool.Close()

	if err := postgres.RunMigrations(ctx, pgPool); err != nil {
		logger.Error("failed to apply migrations", slog.Any("error", err))
		os.Exit(1)
	}

	logger.Info("database connection established and migrations applied")

	minioStorage, err := storage.NewMinioStorage(ctx, cfg.Storage)
	if err != nil {
		logger.Error("failed to init minio storage", slog.Any("error", err))
		os.Exit(1)
	}

	amqpConn, err := amqp.Dial(cfg.RabbitMQ.URL)
	if err != nil {
		logger.Error("failed to connect to rabbitmq", slog.Any("error", err))
		os.Exit(1)
	}
	defer amqpConn.Close()

	artistRepo := postgres.NewArtistRepository(pgPool)
	albumRepo := postgres.NewAlbumRepository(pgPool)
	trackRepo := postgres.NewTrackRepository(pgPool)
	playlistRepo := postgres.NewPlaylistRepository(pgPool)
	trackLikeRepo := postgres.NewTrackLikeRepository(pgPool)
	userPurchaseRepo := postgres.NewUserPurchaseRepository(pgPool)
	outboxRepo := postgres.NewOutboxRepository(pgPool)
	uowManager := postgres.NewUnitOfWorkManager(pgPool)

	artistService := artist.NewService(artistRepo, logger.With("component", "artist_service"))
	albumService := album.NewService(albumRepo, artistRepo, logger.With("component", "album_service"))
	userPurchaseService := user_purchase.NewService(uowManager, userPurchaseRepo, trackRepo, albumRepo, logger.With("component", "user_purchase_service"))
	trackService := track.NewTrackService(
		uowManager,
		trackRepo,
		trackLikeRepo,
		artistRepo,
		albumRepo,
		minioStorage,
		userPurchaseService,
		cfg.TrackStreaming.StreamURLExpiry,
		logger.With("component", "track_service"),
	)
	playlistService := playlist.NewService(playlistRepo, trackRepo, userPurchaseService, logger.With("component", "playlist_service"))

	rawAudioConsumer := deliveryAmqp.NewRawAudioConsumer(amqpConn, trackService, logger.With("component", "raw_audio_consumer"))
	if err := rawAudioConsumer.Start(ctx); err != nil {
		logger.Error("failed to start raw audio consumer", slog.Any("error", err))
		os.Exit(1)
	}

	trackProcessedConsumer := deliveryAmqp.NewTrackProcessedConsumer(amqpConn, trackService, logger.With("component", "track_processed_consumer"))
	if err := trackProcessedConsumer.Start(ctx); err != nil {
		logger.Error("failed to start track processed consumer", slog.Any("error", err))
		os.Exit(1)
	}

	orderPaidConsumer := deliveryAmqp.NewOrderPaidConsumer(amqpConn, userPurchaseService, logger.With("component", "order_paid_consumer"))
	if err := orderPaidConsumer.Start(ctx); err != nil {
		logger.Error("failed to start order paid consumer", slog.Any("error", err))
		os.Exit(1)
	}

	outboxRelay := worker.NewOutboxRelay(amqpConn, outboxRepo, logger.With("component", "outbox_relay"), cfg.Relay)
	if err := outboxRelay.Start(ctx); err != nil {
		logger.Error("failed to start outbox relay", slog.Any("error", err))
		os.Exit(1)
	}

	grpcServer := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.UnaryInterceptor(deliveryGrpc.UnaryServerInterceptor(logger.With("component", "grpc"))),
	)
	artistGrpcHandler := deliveryGrpc.NewArtistGRPCServer(artistService)
	trackGrpcHandler := deliveryGrpc.NewTrackGRPCServer(trackService)
	albumGRPCHandler := deliveryGrpc.NewAlbumGRPCServer(albumService)
	playlistGRPCHandler := deliveryGrpc.NewPlaylistGRPCServer(playlistService)

	catalogpb.RegisterArtistServiceServer(grpcServer, artistGrpcHandler)
	catalogpb.RegisterTrackServiceServer(grpcServer, trackGrpcHandler)
	catalogpb.RegisterAlbumServiceServer(grpcServer, albumGRPCHandler)
	catalogpb.RegisterPlaylistServiceServer(grpcServer, playlistGRPCHandler)

	lis, err := net.Listen("tcp", cfg.GRPC.Port)
	if err != nil {
		logger.Error("failed to listen gRPC", slog.String("port", cfg.GRPC.Port), slog.Any("error", err))
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		checkCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		w.Header().Set("Content-Type", "application/json")
		if err := pgPool.Ping(checkCtx); err != nil {
			logger.WarnContext(r.Context(), "healthz check failed: postgres", slog.Any("error", err))
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"unhealthy","dependency":"postgres"}`))
			return
		}
		if amqpConn.IsClosed() {
			logger.WarnContext(r.Context(), "healthz check failed: rabbitmq connection closed")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"unhealthy","dependency":"rabbitmq"}`))
			return
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	httpServer := &http.Server{
		Addr:              cfg.HTTP.Port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		logger.Info("starting gRPC server", slog.String("port", cfg.GRPC.Port))
		if err := grpcServer.Serve(lis); err != nil {
			logger.Error("gRPC server error", slog.Any("error", err))
			os.Exit(1)
		}
	}()

	go func() {
		logger.Info("starting HTTP observability server", slog.String("port", cfg.HTTP.Port))
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("HTTP server error", slog.Any("error", err))
			os.Exit(1)
		}
	}()

	<-ctx.Done()

	logger.Info("shutting down servers")
	grpcServer.GracefulStop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("failed to shutdown HTTP server gracefully", slog.Any("error", err))
	}
	if shutdownTracer != nil {
		if err := shutdownTracer(shutdownCtx); err != nil {
			logger.Error("failed to shutdown tracer", slog.Any("error", err))
		}
	}

	logger.Info("server exited properly")
}
