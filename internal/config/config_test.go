package config_test

import (
	"strings"
	"testing"

	"ngo-notification/internal/config"
)

func TestLoad_Defaults(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("DATABASE_URL", "")
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("ENCRYPTION_KEY", "")
	t.Setenv("NATS_URL", "")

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
