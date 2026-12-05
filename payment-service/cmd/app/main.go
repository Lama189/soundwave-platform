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

	paymentpb "github.com/Lama189/soundwave-platform/gen/go/payment/v1"
	"github.com/Lama189/soundwave-platform/payment-service/internal/config"
	deliveryAmqp "github.com/Lama189/soundwave-platform/payment-service/internal/delivery/amqp"
	deliveryGrpc "github.com/Lama189/soundwave-platform/payment-service/internal/delivery/grpc"
	deliveryHttp "github.com/Lama189/soundwave-platform/payment-service/internal/delivery/http"
	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/grpcclient"
	"github.com/Lama189/soundwave-platform/payment-service/internal/infrastructure/adapter/click"
	"github.com/Lama189/soundwave-platform/payment-service/internal/infrastructure/adapter/mock"
	"github.com/Lama189/soundwave-platform/payment-service/internal/infrastructure/adapter/payme"
	"github.com/Lama189/soundwave-platform/payment-service/internal/repository/postgres"
	"github.com/Lama189/soundwave-platform/payment-service/internal/service/payment"
	"github.com/Lama189/soundwave-platform/payment-service/internal/worker"
	pkglogger "github.com/Lama189/soundwave-platform/pkg/logger"
	"github.com/Lama189/soundwave-platform/pkg/tracing"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg := config.MustLoad()

	logger := pkglogger.New(cfg.Log.Level, cfg.Log.Format, "payment-service")
	slog.SetDefault(logger)

	shutdownTracer, err := tracing.Init(ctx, tracing.Config{
		Enabled:     cfg.Tracing.Enabled,
		Endpoint:    cfg.Tracing.Endpoint,
		ServiceName: "payment-service",
		SampleRate:  cfg.Tracing.SampleRate,
	})
	if err != nil {
		logger.Warn("failed to init tracer", slog.Any("error", err))
	}

	logger.Info("starting payment-service", slog.String("env", cfg.Env))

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

	amqpConn, err := amqp.Dial(cfg.RabbitMQ.URL)
	if err != nil {
		logger.Error("failed to connect to rabbitmq", slog.Any("error", err))
		os.Exit(1)
	}
	defer amqpConn.Close()

	orderConn, err := grpc.NewClient(
		cfg.Order.URL,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
	)
	if err != nil {
		logger.Error("failed to connect to order-service", slog.String("url", cfg.Order.URL), slog.Any("error", err))
		os.Exit(1)
	}
	defer orderConn.Close()

	orderClient := grpcclient.NewOrderClient(orderConn, cfg.Order.Timeout)

	mockGateway := mock.NewAdapter(cfg.MockAdapter)
	paymeGateway := payme.NewAdapter(cfg.Payme)
	clickGateway := click.NewAdapter(cfg.Click)
	gateways := map[domain.PaymentProvider]payment.PaymentGateway{
		domain.PaymentProviderMock:  mockGateway,
		domain.PaymentProviderPayme: paymeGateway,
		domain.PaymentProviderClick: clickGateway,
	}

	uowManager := postgres.NewUnitOfWorkManager(pgPool)
	clickFiscal := click.NewFiscalClient(cfg.Click, cfg.Fiscal, uowManager, logger.With("component", "click_fiscal"))
	paymentService := payment.NewService(uowManager, orderClient, gateways, logger.With("component", "payment_service"))
	paymentService.ConfigurePaymeClick(cfg.Payme, cfg.Click, cfg.Fiscal, clickFiscal)

	outboxRepo := postgres.NewOutboxRepository(pgPool)
	outboxRelay := worker.NewOutboxRelay(amqpConn, outboxRepo, logger.With("component", "outbox_relay"), cfg.Relay)
	if err := outboxRelay.Start(ctx); err != nil {
		logger.Error("failed to start outbox relay", slog.Any("error", err))
		os.Exit(1)
	}
	logger.Info("outbox relay worker started successfully")

	fiscalRepo := postgres.NewFiscalTaskRepository(pgPool)
	fiscalWorker := worker.NewFiscalWorker(fiscalRepo, orderClient, clickFiscal, logger.With("component", "fiscal_worker"))
	fiscalWorker.Start(ctx)
	logger.Info("fiscal worker started successfully")

	orderCommandConsumer := deliveryAmqp.NewOrderCommandConsumer(amqpConn, paymentService, logger.With("component", "order_command_consumer"))
	if err := orderCommandConsumer.Start(ctx); err != nil {
		logger.Error("failed to start payment saga command consumer", slog.Any("error", err))
		os.Exit(1)
	}
	logger.Info("payment saga command consumer started successfully")

	grpcServer := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.UnaryInterceptor(deliveryGrpc.UnaryServerInterceptor(logger.With("component", "grpc"))),
	)
	paymentGrpcHandler := deliveryGrpc.NewPaymentGRPCServer(paymentService)
	paymentpb.RegisterPaymentServiceServer(grpcServer, paymentGrpcHandler)

	grpcLis, err := net.Listen("tcp", cfg.GRPC.Port)
	if err != nil {
		logger.Error("failed to listen on gRPC port", slog.String("port", cfg.GRPC.Port), slog.Any("error", err))
		os.Exit(1)
	}

	go func() {
		logger.Info("payment-service gRPC server listening", slog.String("port", cfg.GRPC.Port))
		if err := grpcServer.Serve(grpcLis); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			logger.Error("gRPC server failed", slog.Any("error", err))
			stop()
		}
	}()

	webhookHandler := deliveryHttp.NewWebhookHandler(paymentService, cfg.Webhook.MaxWebhookBodySize)
	paymeClickHandler := deliveryHttp.NewPaymeClickHandler(paymentService, cfg.Webhook.MaxWebhookBodySize)
	httpRouter := deliveryHttp.NewRouter(webhookHandler, paymeClickHandler, logger.With("component", "http"))

	httpServer := &http.Server{
		Addr:         cfg.HTTP.Port,
		Handler:      otelhttp.NewHandler(httpRouter, "payment-service"),
		ReadTimeout:  cfg.HTTP.ReadTimeout,
		WriteTimeout: cfg.HTTP.WriteTimeout,
		IdleTimeout:  cfg.HTTP.IdleTimeout,
	}

	go func() {
		logger.Info("payment-service HTTP server listening", slog.String("port", cfg.HTTP.Port))
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("HTTP server failed", slog.Any("error", err))
			stop()
		}
	}()

	metricsMux := http.NewServeMux()
	metricsMux.Handle("/metrics", promhttp.Handler())
	metricsMux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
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

	metricsServer := &http.Server{
		Addr:              cfg.Metrics.Port,
		Handler:           metricsMux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		logger.Info("starting HTTP observability server", slog.String("port", cfg.Metrics.Port))
		if err := metricsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("observability HTTP server failed", slog.Any("error", err))
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down payment-service...")

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("HTTP server forced to shutdown", slog.Any("error", err))
	}
	if err := metricsServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("observability HTTP server forced to shutdown", slog.Any("error", err))
	}
	if shutdownTracer != nil {
		if err := shutdownTracer(shutdownCtx); err != nil {
			logger.Error("failed to shutdown tracer", slog.Any("error", err))
		}
	}

	grpcServer.GracefulStop()
	outboxRelay.Wait()
	orderCommandConsumer.Wait()
	fiscalWorker.Wait()
	logger.Info("payment-service stopped gracefully")
}
