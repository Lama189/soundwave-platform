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

	orderpb "github.com/Lama189/soundwave-platform/gen/go/order/v1"
	"github.com/Lama189/soundwave-platform/order-service/internal/config"
	deliveryAmqp "github.com/Lama189/soundwave-platform/order-service/internal/delivery/amqp"
	deliveryGrpc "github.com/Lama189/soundwave-platform/order-service/internal/delivery/grpc"
	"github.com/Lama189/soundwave-platform/order-service/internal/grpcclient"
	"github.com/Lama189/soundwave-platform/order-service/internal/repository/postgres"
	"github.com/Lama189/soundwave-platform/order-service/internal/service/order"
	"github.com/Lama189/soundwave-platform/order-service/internal/worker"
	pkglogger "github.com/Lama189/soundwave-platform/pkg/logger"
	"github.com/Lama189/soundwave-platform/pkg/tracing"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg := config.MustLoad()
	logger := pkglogger.New(cfg.Log.Level, cfg.Log.Format, "order-service")
	slog.SetDefault(logger)

	shutdownTracer, err := tracing.Init(ctx, tracing.Config{
		Enabled:     cfg.Tracing.Enabled,
		Endpoint:    cfg.Tracing.Endpoint,
		ServiceName: "order-service",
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

	amqpConn, err := amqp.Dial(cfg.RabbitMQ.URL)
	if err != nil {
		logger.Error("failed to connect to rabbitmq", slog.Any("error", err))
		os.Exit(1)
	}
	defer amqpConn.Close()

	orderRepo := postgres.NewOrderRepository(pgPool)
	outboxRepo := postgres.NewOutboxRepository(pgPool)
	uowManager := postgres.NewUnitOfWorkManager(pgPool)

	catalogConn, err := grpc.NewClient(
		cfg.Catalog.URL,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
	)
	if err != nil {
		logger.Error("failed to connect to catalog-service", slog.String("url", cfg.Catalog.URL), slog.Any("error", err))
		os.Exit(1)
	}
	defer catalogConn.Close()

	catalogClient := grpcclient.NewCatalogClient(catalogConn, cfg.Catalog.Timeout)

	orderService := order.NewService(
		uowManager,
		orderRepo,
		catalogClient,
		cfg.Saga.StepTimeout,
		cfg.Saga.MaxStepRetries,
		logger.With("component", "order_service"),
	)

	outboxRelay := worker.NewOutboxRelay(amqpConn, outboxRepo, logger.With("component", "outbox_relay"), cfg.Relay)
	if err := outboxRelay.Start(ctx); err != nil {
		logger.Error("failed to start outbox relay", slog.Any("error", err))
		os.Exit(1)
	}

	paymentConsumer := deliveryAmqp.NewPaymentConsumer(amqpConn, orderService, logger.With("component", "payment_consumer"))
	if err := paymentConsumer.Start(ctx); err != nil {
		logger.Error("failed to start payment consumer", slog.Any("error", err))
		os.Exit(1)
	}

	sagaReplyConsumer := deliveryAmqp.NewSagaReplyConsumer(amqpConn, orderService, logger.With("component", "saga_reply_consumer"))
	if err := sagaReplyConsumer.Start(ctx); err != nil {
		logger.Error("failed to start saga reply consumer", slog.Any("error", err))
		os.Exit(1)
	}

	sagaJanitor := worker.NewSagaJanitor(orderRepo, orderService, logger.With("component", "saga_janitor"), cfg.Saga)
	if err := sagaJanitor.Start(ctx); err != nil {
		logger.Error("failed to start saga janitor", slog.Any("error", err))
		os.Exit(1)
	}

	grpcServer := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.UnaryInterceptor(deliveryGrpc.UnaryServerInterceptor(logger.With("component", "grpc"))),
	)
	orderGrpcHandler := deliveryGrpc.NewOrderGRPCServer(orderService)
	orderpb.RegisterOrderServiceServer(grpcServer, orderGrpcHandler)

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
		if err := grpcServer.Serve(lis); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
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

	logger.Info("order-service exited properly")
}
