package config

import (
	"fmt"
	"os"
	"time"

	"github.com/ilyakaznacheev/cleanenv"
)

type Config struct {
	Env      string `env:"ENV" env-default:"local"`
	HTTP     HTTPConfig
	Metrics  MetricsConfig
	Log      LogConfig
	Tracing  TracingConfig
	JWT      JWTConfig
	Services ServicesConfig
}

type TracingConfig struct {
	Enabled    bool    `env:"OTEL_ENABLED" env-default:"true"`
	Endpoint   string  `env:"OTEL_EXPORTER_OTLP_ENDPOINT" env-default:"tempo:4317"`
	SampleRate float64 `env:"OTEL_SAMPLE_RATE" env-default:"1.0"`
}

type MetricsConfig struct {
	Port string `env:"METRICS_PORT" env-default:":9090"`
}

type LogConfig struct {
	Level  string `env:"LOG_LEVEL" env-default:"info"`
	Format string `env:"LOG_FORMAT" env-default:"json"`
}

type HTTPConfig struct {
	Port         string        `env:"HTTP_PORT" env-default:":8080"`
	ReadTimeout  time.Duration `env:"HTTP_READ_TIMEOUT" env-default:"5s"`
	WriteTimeout time.Duration `env:"HTTP_WRITE_TIMEOUT" env-default:"10s"`
	IdleTimeout  time.Duration `env:"HTTP_IDLE_TIMEOUT" env-default:"60s"`
}

type JWTConfig struct {
	SecretKey string `env:"JWT_SECRET" env-required:"true"`
}

type ServicesConfig struct {
	User    UserServiceConfig
	Catalog CatalogServiceConfig
	Order   OrderServiceConfig
}

type UserServiceConfig struct {
	Addr    string        `env:"USER_SERVICE_GRPC_ADDR" env-default:"localhost:50051"`
	Timeout time.Duration `env:"USER_SERVICE_TIMEOUT" env-default:"5s"`
}

type CatalogServiceConfig struct {
	Addr    string        `env:"CATALOG_SERVICE_GRPC_ADDR" env-default:"localhost:50052"`
	Timeout time.Duration `env:"CATALOG_SERVICE_TIMEOUT" env-default:"5s"`
}

type OrderServiceConfig struct {
	Addr    string        `env:"ORDER_SERVICE_GRPC_ADDR" env-default:"localhost:50054"`
	Timeout time.Duration `env:"ORDER_SERVICE_TIMEOUT" env-default:"5s"`
}

func Load() (*Config, error) {
	var cfg Config

	if _, err := os.Stat(".env"); err == nil {
		if err := cleanenv.ReadConfig(".env", &cfg); err != nil {
			return nil, fmt.Errorf("failed to read .env file: %w", err)
		}

		return &cfg, nil
	}

	if err := cleanenv.ReadEnv(&cfg); err != nil {
		return nil, fmt.Errorf("failed to read env variables: %w", err)
	}

	return &cfg, nil
}

func MustLoad() *Config {
	cfg, err := Load()
	if err != nil {
		panic(fmt.Sprintf("config error: %s", err))
	}

	return cfg
}
