package config

import (
	"fmt"
	"os"
	"time"

	"github.com/ilyakaznacheev/cleanenv"
)

type Config struct {
	Env         string `env:"ENV" env-default:"local"`
	GRPC        GRPCConfig
	HTTP        HTTPConfig
	Metrics     MetricsConfig
	Log         LogConfig
	Tracing     TracingConfig
	Webhook     WebhookConfig
	Postgres    PostgresConfig
	RabbitMQ    RabbitMQConfig
	Relay       RelayConfig
	Order       OrderServiceConfig
	MockAdapter MockAdapterConfig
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

type GRPCConfig struct {
	Port string `env:"GRPC_PORT" env-default:":50055"`
}

type HTTPConfig struct {
	Port         string        `env:"HTTP_PORT" env-default:":8085"`
	ReadTimeout  time.Duration `env:"HTTP_READ_TIMEOUT" env-default:"5s"`
	WriteTimeout time.Duration `env:"HTTP_WRITE_TIMEOUT" env-default:"10s"`
	IdleTimeout  time.Duration `env:"HTTP_IDLE_TIMEOUT" env-default:"60s"`
}

type WebhookConfig struct {
	MaxWebhookBodySize int64 `env:"WEBHOOK_MAX_BODY_SIZE" env-default:"1048576"`
}

type PostgresConfig struct {
	URL string `env:"DATABASE_URL" env-required:"true"`
}

type RabbitMQConfig struct {
	URL string `env:"RABBITMQ_URL" env-default:"amqp://guest:guest@localhost:5672"`
}

type OrderServiceConfig struct {
	URL     string        `env:"ORDER_SERVICE_URL" env-default:"localhost:50054"`
	Timeout time.Duration `env:"ORDER_SERVICE_TIMEOUT" env-default:"5s"`
}

type MockAdapterConfig struct {
	WebhookSecret string `env:"MOCK_WEBHOOK_SECRET" env-default:"test_mock_secret"`
}

type RelayConfig struct {
	PollInterval  time.Duration `env:"OUTBOX_RELAY_POLL_INTERVAL" env-default:"1s"`
	BatchSize     int           `env:"OUTBOX_RELAY_BATCH_SIZE" env-default:"50"`
	LockDuration  time.Duration `env:"OUTBOX_RELAY_LOCK_DURATION" env-default:"30s"`
	MaxRetries    int           `env:"OUTBOX_RELAY_MAX_RETRIES" env-default:"5"`
	RetentionDays int           `env:"OUTBOX_RELAY_RETENTION_DAYS" env-default:"7"`
}

func DefaultRelayConfig() RelayConfig {
	return RelayConfig{
		PollInterval:  1 * time.Second,
		BatchSize:     50,
		LockDuration:  30 * time.Second,
		MaxRetries:    5,
		RetentionDays: 7,
	}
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
