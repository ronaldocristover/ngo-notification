package config

import (
	"os"
	"strconv"
	"time"
)

type Config struct {
	Port                      int
	DatabaseURL               string
	LogLevel                  string
	EncryptionKey             string
	NATSURL                   string
	AppEnv                    string
	IdempotencyTTL            time.Duration
	RateLimitEnabled          bool
	RateLimitPerMinute        int
	AuthFailureLimit          int
	AuthFailureWindow         time.Duration
	HTTPReadTimeout           time.Duration
	HTTPWriteTimeout          time.Duration
	HTTPBodyLimit             int
	WorkerConcurrency         int
	WorkerLease               time.Duration
	SendGridWebhookPublicKey  string
	SendGridWebhookMaxAge     time.Duration
}

func Load() Config {
	return Config{
		Port:                     getEnvInt("PORT", 8080),
		DatabaseURL:              getEnv("DATABASE_URL", "notification:notification@tcp(localhost:3306)/ngo_notification?parseTime=true&loc=UTC&timeTruncate=1us&charset=utf8mb4&tinyInt1IsBool=true&time_zone=%27%2B00%3A00%27"),
		LogLevel:                 getEnv("LOG_LEVEL", "info"),
		EncryptionKey:            getEnv("ENCRYPTION_KEY", ""),
		NATSURL:                  getEnv("NATS_URL", ""),
		AppEnv:                   getEnv("APP_ENV", "production"),
		IdempotencyTTL:           getEnvDuration("IDEMPOTENCY_TTL", 7*24*time.Hour),
		RateLimitEnabled:         getEnvBool("RATE_LIMIT_ENABLED", true),
		RateLimitPerMinute:       getEnvInt("RATE_LIMIT_PER_MINUTE", 120),
		AuthFailureLimit:         getEnvInt("AUTH_FAILURE_LIMIT", 20),
		AuthFailureWindow:        getEnvDuration("AUTH_FAILURE_WINDOW", 5*time.Minute),
		HTTPReadTimeout:          getEnvDuration("HTTP_READ_TIMEOUT", 10*time.Second),
		HTTPWriteTimeout:         getEnvDuration("HTTP_WRITE_TIMEOUT", 30*time.Second),
		HTTPBodyLimit:            getEnvInt("HTTP_BODY_LIMIT", 1<<20),
		WorkerConcurrency:        getEnvInt("WORKER_CONCURRENCY", 4),
		WorkerLease:              getEnvDuration("WORKER_LEASE", 5*time.Minute),
		SendGridWebhookPublicKey: getEnv("SENDGRID_WEBHOOK_PUBLIC_KEY", ""),
		SendGridWebhookMaxAge:    getEnvDuration("SENDGRID_WEBHOOK_MAX_AGE", 5*time.Minute),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return fallback
}
