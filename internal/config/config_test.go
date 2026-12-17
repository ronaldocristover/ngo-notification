package config_test

import (
	"strings"
	"testing"
	"time"

	"ngo-notification/internal/config"
)

func TestLoad_Defaults(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("DATABASE_URL", "")
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("ENCRYPTION_KEY", "")
	t.Setenv("NATS_URL", "")
	t.Setenv("APP_ENV", "")
	t.Setenv("IDEMPOTENCY_TTL", "")
	t.Setenv("RATE_LIMIT_ENABLED", "")
	t.Setenv("RATE_LIMIT_PER_MINUTE", "")
	t.Setenv("AUTH_FAILURE_LIMIT", "")
	t.Setenv("AUTH_FAILURE_WINDOW", "")
	t.Setenv("HTTP_READ_TIMEOUT", "")
	t.Setenv("HTTP_WRITE_TIMEOUT", "")
	t.Setenv("HTTP_BODY_LIMIT", "")
	t.Setenv("WORKER_CONCURRENCY", "")
	t.Setenv("WORKER_LEASE", "")
	t.Setenv("SENDGRID_WEBHOOK_PUBLIC_KEY", "")
	t.Setenv("SENDGRID_WEBHOOK_MAX_AGE", "")

	cfg := config.Load()
	if cfg.Port != 8080 {
		t.Fatalf("port: got %d want 8080", cfg.Port)
	}
	if !strings.Contains(cfg.DatabaseURL, "tcp(localhost:3306)") || !strings.Contains(cfg.DatabaseURL, "parseTime=true") {
		t.Fatalf("unexpected default DSN: %s", cfg.DatabaseURL)
	}
	if cfg.LogLevel != "info" {
		t.Fatalf("log level: got %q", cfg.LogLevel)
	}
	if cfg.EncryptionKey != "" || cfg.NATSURL != "" {
		t.Fatalf("expected empty encryption key and NATS URL")
	}
	if cfg.AppEnv != "production" || cfg.IdempotencyTTL != 7*24*time.Hour ||
		!cfg.RateLimitEnabled || cfg.RateLimitPerMinute != 120 ||
		cfg.AuthFailureLimit != 20 || cfg.AuthFailureWindow != 5*time.Minute ||
		cfg.HTTPReadTimeout != 10*time.Second || cfg.HTTPWriteTimeout != 30*time.Second ||
		cfg.HTTPBodyLimit != 1<<20 || cfg.WorkerConcurrency != 4 ||
		cfg.WorkerLease != 5*time.Minute || cfg.SendGridWebhookMaxAge != 5*time.Minute {
		t.Fatalf("unexpected hardening defaults: %+v", cfg)
	}
}

func TestLoad_HardeningOverrides(t *testing.T) {
	t.Setenv("APP_ENV", "dev")
	t.Setenv("IDEMPOTENCY_TTL", "2h")
	t.Setenv("RATE_LIMIT_ENABLED", "false")
	t.Setenv("RATE_LIMIT_PER_MINUTE", "10")
	t.Setenv("AUTH_FAILURE_LIMIT", "3")
	t.Setenv("AUTH_FAILURE_WINDOW", "30s")
	t.Setenv("HTTP_READ_TIMEOUT", "2s")
	t.Setenv("HTTP_WRITE_TIMEOUT", "4s")
	t.Setenv("HTTP_BODY_LIMIT", "4096")
	t.Setenv("WORKER_CONCURRENCY", "2")
	t.Setenv("WORKER_LEASE", "1m")
	t.Setenv("SENDGRID_WEBHOOK_PUBLIC_KEY", "key")
	t.Setenv("SENDGRID_WEBHOOK_MAX_AGE", "2m")

	cfg := config.Load()
	if cfg.AppEnv != "dev" || cfg.IdempotencyTTL != 2*time.Hour || cfg.RateLimitEnabled ||
		cfg.RateLimitPerMinute != 10 || cfg.AuthFailureLimit != 3 || cfg.AuthFailureWindow != 30*time.Second ||
		cfg.HTTPReadTimeout != 2*time.Second || cfg.HTTPWriteTimeout != 4*time.Second ||
		cfg.HTTPBodyLimit != 4096 || cfg.WorkerConcurrency != 2 || cfg.WorkerLease != time.Minute ||
		cfg.SendGridWebhookPublicKey != "key" || cfg.SendGridWebhookMaxAge != 2*time.Minute {
		t.Fatalf("unexpected overrides: %+v", cfg)
	}
}

func TestLoad_Overrides(t *testing.T) {
	t.Setenv("PORT", "9090")
	t.Setenv("DATABASE_URL", "user:pass@tcp(db:3306)/app?parseTime=true")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("ENCRYPTION_KEY", "deadbeef")
	t.Setenv("NATS_URL", "nats://localhost:4222")

	cfg := config.Load()
	if cfg.Port != 9090 {
		t.Fatalf("port: got %d want 9090", cfg.Port)
	}
	if cfg.DatabaseURL != "user:pass@tcp(db:3306)/app?parseTime=true" {
		t.Fatalf("database url: got %q", cfg.DatabaseURL)
	}
	if cfg.LogLevel != "debug" || cfg.EncryptionKey != "deadbeef" || cfg.NATSURL != "nats://localhost:4222" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoad_InvalidPortFallsBack(t *testing.T) {
	t.Setenv("PORT", "not-a-number")

	if got := config.Load().Port; got != 8080 {
		t.Fatalf("port: got %d want 8080", got)
	}
}
