package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Lama189/soundwave-platform/billing-service/internal/config"
	deliveryAmqp "github.com/Lama189/soundwave-platform/billing-service/internal/delivery/amqp"
	fxInfra "github.com/Lama189/soundwave-platform/billing-service/internal/infrastructure/fx"
	"github.com/Lama189/soundwave-platform/billing-service/internal/repository/postgres"
	redisRepo "github.com/Lama189/soundwave-platform/billing-service/internal/repository/redis"
	fxService "github.com/Lama189/soundwave-platform/billing-service/internal/service/fx"
	"github.com/Lama189/soundwave-platform/billing-service/internal/service/payout"
	"github.com/Lama189/soundwave-platform/billing-service/internal/service/settlement"
	"github.com/Lama189/soundwave-platform/billing-service/internal/service/wallet"
	"github.com/Lama189/soundwave-platform/billing-service/internal/worker"
	pkglogger "github.com/Lama189/soundwave-platform/pkg/logger"
	"github.com/Lama189/soundwave-platform/pkg/tracing"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	amqp "github.com/rabbitmq/amqp091-go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg := config.MustLoad()

	logger := pkglogger.New(cfg.Log.Level, cfg.Log.Format, "billing-service")
	slog.SetDefault(logger)

	shutdownTracer, err := tracing.Init(ctx, tracing.Config{
		Enabled:     cfg.Tracing.Enabled,
		Endpoint:    cfg.Tracing.Endpoint,
		ServiceName: "billing-service",
		SampleRate:  cfg.Tracing.SampleRate,
	})
	if err != nil {
		logger.Warn("failed to init tracer", slog.Any("error", err))
	}

	logger.Info("starting billing-service", slog.String("env", cfg.Env))

	pgPool, err := postgres.NewPool(ctx, postgres.Config{
		DSN: cfg.Postgres.URL,
	})
	if err != nil {
		logger.Error("failed to init postgres pool", slog.Any("error", err))
		os.Exit(1)
	}
	defer pgPool.Close()

	if err := postgres.RunMigrations(ctx, pgPool); err != nil {
		logger.Error("failed to apply migrations", slog.Any("error", err))
		os.Exit(1)
	}
	logger.Info("database migrations applied successfully")

	redisClient, err := redisRepo.NewClient(ctx, cfg.Redis)
	if err != nil {
		logger.Error("failed to connect to redis", slog.Any("error", err))
		os.Exit(1)
	}
	defer redisClient.Close()
	logger.Info("connected to redis", slog.String("addr", fmt.Sprintf("%s:%s", cfg.Redis.Host, cfg.Redis.Port)))

	rateCache := redisRepo.NewRateCacheRepository(redisClient, cfg.Redis.FXTTL)

	fxProvider := fxInfra.NewOpenERAdapter(nil, "")
	currencyConverter := fxService.NewFXService(rateCache, fxProvider, cfg.FX, logger.With("component", "fx_service"))

	uowManager := postgres.NewUnitOfWorkManager(pgPool)
	walletRepo := postgres.NewWalletRepository(pgPool)
	ledgerRepo := postgres.NewLedgerRepository(pgPool)
	payoutRepo := postgres.NewPayoutRepository(pgPool)
	outboxRepo := postgres.NewOutboxRepository(pgPool)

	settlementService := settlement.NewService(uowManager, cfg.Billing.PlatformFeePercent, logger.With("component", "settlement_service"))
	walletService, err := wallet.NewWalletService(uowManager, currencyConverter, walletRepo, ledgerRepo, logger.With("component", "wallet_service"))
	if err != nil {
		logger.Error("failed to init wallet service", slog.Any("error", err))
		os.Exit(1)
	}
	payoutService := payout.NewPayoutService(uowManager, payoutRepo, walletRepo, logger.With("component", "payout_service"))

	_ = walletService
	_ = payoutService
	logger.Info("billing settlement, wallet and payout services initialized")

	amqpConn, err := amqp.Dial(cfg.RabbitMQ.URL)
	if err != nil {
		logger.Error("failed to connect to rabbitmq", slog.Any("error", err))
		os.Exit(1)
	}
	defer amqpConn.Close()
	logger.Info("connected to rabbitmq")

	orderPaidConsumer := deliveryAmqp.NewOrderPaidConsumer(amqpConn, settlementService, logger.With("component", "order_paid_consumer"))
	if err := orderPaidConsumer.Start(ctx); err != nil {
		logger.Error("failed to start saga order consumer", slog.Any("error", err))
		os.Exit(1)
	}

	outboxRelay := worker.NewOutboxRelay(amqpConn, outboxRepo, logger.With("component", "outbox_relay"), cfg.Relay)
	if err := outboxRelay.Start(ctx); err != nil {
		logger.Error("failed to start outbox relay", slog.Any("error", err))
		os.Exit(1)
	}

	grpcServer := grpc.NewServer()
	healthServer := health.NewServer()
	grpc_health_v1.RegisterHealthServer(grpcServer, healthServer)
	healthServer.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)
	reflection.Register(grpcServer)

	lis, err := net.Listen("tcp", cfg.GRPC.Port)
	if err != nil {
		logger.Error("failed to listen on gRPC port", slog.String("port", cfg.GRPC.Port), slog.Any("error", err))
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
		if err := redisClient.Ping(checkCtx).Err(); err != nil {
			logger.WarnContext(r.Context(), "healthz check failed: redis", slog.Any("error", err))
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"unhealthy","dependency":"redis"}`))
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
		logger.Info("starting billing-service gRPC server", slog.String("port", cfg.GRPC.Port))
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

	logger.Info("billing-service exited properly")
}
