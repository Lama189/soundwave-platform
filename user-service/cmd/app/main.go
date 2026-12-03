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
	"github.com/Lama189/soundwave-platform/user-service/internal/config"
	deliveryGrpc "github.com/Lama189/soundwave-platform/user-service/internal/delivery/grpc/v1"
	"github.com/Lama189/soundwave-platform/user-service/internal/infrastructure/hasher"
	"github.com/Lama189/soundwave-platform/user-service/internal/infrastructure/jwt"
	applogger "github.com/Lama189/soundwave-platform/user-service/internal/infrastructure/logger"
	"github.com/Lama189/soundwave-platform/user-service/internal/repository/postgres"
	"github.com/Lama189/soundwave-platform/user-service/internal/repository/redis"
	"github.com/Lama189/soundwave-platform/user-service/internal/service/user"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"google.golang.org/grpc"
)

func main() {
	ctx := context.Background()
	cfg := config.MustLoad()

	logger := applogger.New(cfg.Log.Level, cfg.Log.Format, "user-service")
	slog.SetDefault(logger)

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

	redisClient, err := redis.NewClient(ctx, redis.Config{
		Host:     cfg.Redis.Host,
		Port:     cfg.Redis.Port,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})
	if err != nil {
		logger.Error("failed to init redis", slog.Any("error", err))
		os.Exit(1)
	}
	defer redisClient.Close()

	logger.Info("database and cache connections established")

	pwdHasher := hasher.NewBcryptHahser(0)
	jwtManager := jwt.NewJWTManager(cfg.JWT.SecretKey, cfg.JWT.AccessTTL, cfg.JWT.RefreshTTL)

	userRepo := postgres.NewUserRepository(pgPool)
	userCache := redis.NewCacheRepository(redisClient, cfg.Redis.UserTTL, cfg.JWT.RefreshTTL)

	userService := user.NewService(
		userRepo,
		userCache,
		pwdHasher,
		jwtManager,
		logger.With("component", "user_service"),
	)

	grpcServer := grpc.NewServer(
		grpc.UnaryInterceptor(deliveryGrpc.UnaryServerInterceptor(logger.With("component", "grpc"))),
	)
	userGrpcHandler := deliveryGrpc.NewUserGRPCServer(userService)
	userpb.RegisterUserServiceServer(grpcServer, userGrpcHandler)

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
		if err := redisClient.Ping(checkCtx).Err(); err != nil {
			logger.WarnContext(r.Context(), "healthz check failed: redis", slog.Any("error", err))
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

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("shutting down servers")
	grpcServer.GracefulStop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("failed to shutdown HTTP server gracefully", slog.Any("error", err))
	}

	logger.Info("server exited properly")
}
