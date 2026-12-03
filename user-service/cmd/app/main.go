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

	userpb "github.com/Lama189/soundwave-platform/gen/go/user/v1"
	"github.com/Lama189/soundwave-platform/pkg/logger"
	"github.com/Lama189/soundwave-platform/pkg/tracing"
	"github.com/Lama189/soundwave-platform/user-service/internal/config"
	deliveryGrpc "github.com/Lama189/soundwave-platform/user-service/internal/delivery/grpc/v1"
	"github.com/Lama189/soundwave-platform/user-service/internal/infrastructure/hasher"
	"github.com/Lama189/soundwave-platform/user-service/internal/infrastructure/jwt"
	"github.com/Lama189/soundwave-platform/user-service/internal/repository/postgres"
	"github.com/Lama189/soundwave-platform/user-service/internal/repository/redis"
	"github.com/Lama189/soundwave-platform/user-service/internal/service/user"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
)

func main() {
	ctx := context.Background()
	cfg := config.MustLoad()

	log := logger.New(cfg.Log.Level, cfg.Log.Format, "user-service")
	slog.SetDefault(log)

	shutdownTracer, err := tracing.Init(ctx, tracing.Config{
		Enabled:     cfg.Tracing.Enabled,
		Endpoint:    cfg.Tracing.Endpoint,
		ServiceName: "user-service",
		SampleRate:  cfg.Tracing.SampleRate,
	})
	if err != nil {
		log.Warn("failed to init tracer", slog.Any("error", err))
	}

	pgPool, err := postgres.NewPool(ctx, postgres.Config{
		DSN: cfg.Postgres.URL,
	})
	if err != nil {
		log.Error("failed to init postgres", slog.Any("error", err))
		os.Exit(1)
	}
	defer pgPool.Close()

	if err := postgres.RunMigrations(ctx, pgPool); err != nil {
		log.Error("failed to apply migrations", slog.Any("error", err))
		os.Exit(1)
	}

	redisClient, err := redis.NewClient(ctx, redis.Config{
		Host:     cfg.Redis.Host,
		Port:     cfg.Redis.Port,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})
	if err != nil {
		log.Error("failed to init redis", slog.Any("error", err))
		os.Exit(1)
	}
	defer redisClient.Close()

	log.Info("database and cache connections established")

	pwdHasher := hasher.NewBcryptHahser(0)
	jwtManager := jwt.NewJWTManager(cfg.JWT.SecretKey, cfg.JWT.AccessTTL, cfg.JWT.RefreshTTL)

	userRepo := postgres.NewUserRepository(pgPool)
	userCache := redis.NewCacheRepository(redisClient, cfg.Redis.UserTTL, cfg.JWT.RefreshTTL)

	userService := user.NewService(
		userRepo,
		userCache,
		pwdHasher,
		jwtManager,
		log.With("component", "user_service"),
	)

	grpcServer := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.UnaryInterceptor(deliveryGrpc.UnaryServerInterceptor(log.With("component", "grpc"))),
	)
	userGrpcHandler := deliveryGrpc.NewUserGRPCServer(userService)
	userpb.RegisterUserServiceServer(grpcServer, userGrpcHandler)

	lis, err := net.Listen("tcp", cfg.GRPC.Port)
	if err != nil {
		log.Error("failed to listen gRPC", slog.String("port", cfg.GRPC.Port), slog.Any("error", err))
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		checkCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		w.Header().Set("Content-Type", "application/json")
		if err := pgPool.Ping(checkCtx); err != nil {
			log.WarnContext(r.Context(), "healthz check failed: postgres", slog.Any("error", err))
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"unhealthy","dependency":"postgres"}`))
			return
		}
		if err := redisClient.Ping(checkCtx).Err(); err != nil {
			log.WarnContext(r.Context(), "healthz check failed: redis", slog.Any("error", err))
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"unhealthy","dependency":"redis"}`))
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
		log.Info("starting gRPC server", slog.String("port", cfg.GRPC.Port))
		if err := grpcServer.Serve(lis); err != nil {
			log.Error("gRPC server error", slog.Any("error", err))
			os.Exit(1)
		}
	}()

	go func() {
		log.Info("starting HTTP observability server", slog.String("port", cfg.HTTP.Port))
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("HTTP server error", slog.Any("error", err))
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Info("shutting down servers")
	grpcServer.GracefulStop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Error("failed to shutdown HTTP server gracefully", slog.Any("error", err))
	}
	if shutdownTracer != nil {
		if err := shutdownTracer(shutdownCtx); err != nil {
			log.Error("failed to shutdown tracer", slog.Any("error", err))
		}
	}

	log.Info("server exited properly")
}
