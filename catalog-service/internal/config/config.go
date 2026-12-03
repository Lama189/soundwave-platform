package config

import (
	"fmt"
	"os"
	"time"

	"github.com/ilyakaznacheev/cleanenv"
)

type Config struct {
	Env            string `env:"ENV" env-default:"local"`
	GRPC           GRPCConfig
	HTTP           HTTPConfig
	Log            LogConfig
	Tracing        TracingConfig
	Postgres       PostgresConfig
	Storage        StorageConfig
	RabbitMQ       RabbitMQConfig
	Relay          RelayConfig
	TrackStreaming TrackStreamingConfig
}

type TracingConfig struct {
	Enabled    bool    `env:"OTEL_ENABLED" env-default:"true"`
	Endpoint   string  `env:"OTEL_EXPORTER_OTLP_ENDPOINT" env-default:"tempo:4317"`
	SampleRate float64 `env:"OTEL_SAMPLE_RATE" env-default:"1.0"`
}

type HTTPConfig struct {
	Port string `env:"HTTP_PORT" env-default:":9090"`
}

type LogConfig struct {
	Level  string `env:"LOG_LEVEL" env-default:"info"`
	Format string `env:"LOG_FORMAT" env-default:"json"`
}

type TrackStreamingConfig struct {
	StreamURLExpiry time.Duration `env:"STREAM_URL_EXPIRY" env-default:"15m"`
}

type GRPCConfig struct {
	Port string `env:"GRPC_PORT" env-default:":50052"`
}

type PostgresConfig struct {
	URL string `env:"DATABASE_URL" env-required:"true"`
}

type RabbitMQConfig struct {
	URL string `env:"RABBITMQ_URL" env-default:"amqp://guest:guest@localhost:5672"`
}

type StorageConfig struct {
	Endpoint        string        `env:"MINIO_ENDPOINT" env-default:"localhost:9000"`
	PublicEndpoint  string        `env:"MINIO_PUBLIC_ENDPOINT" env-default:""`
	AccessKeyID     string        `env:"MINIO_ACCESS_KEY" env-default:"minioadmin"`
	SecretAccessKey string        `env:"MINIO_SECRET_KEY" env-default:"minioadmin"`
	UseSSL          bool          `env:"MINIO_USE_SSL" env-default:"false"`
	RawBucket       string        `env:"MINIO_RAW_BUCKET" env-default:"soundwave-raw"`
	AudioBucket     string        `env:"MINIO_AUDIO_BUCKET" env-default:"soundwave-audio"`
	CoversBucket    string        `env:"MINIO_COVERS_BUCKET" env-default:"soundwave-covers"`
	UploadExpiry    time.Duration `env:"MINIO_UPLOAD_EXPIRY" env-default:"15m"`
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
