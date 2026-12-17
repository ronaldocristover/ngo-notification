package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/joho/godotenv"
	"ngo-notification/internal/api"
	"ngo-notification/internal/config"
	"ngo-notification/internal/crypto"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/intake"
	"ngo-notification/internal/natsjs"
	"ngo-notification/internal/provider"
	"ngo-notification/internal/repository/postgres"
	"ngo-notification/internal/worker"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe /health and exit")
	flag.Parse()

	godotenv.Load()
	cfg := config.Load()

	if *healthcheck {
		if err := probeHealth(cfg.Port); err != nil {
			fmt.Fprintln(os.Stderr, "healthcheck:", err)
			os.Exit(1)
		}
		return
	}

	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	encKey, err := crypto.ParseEncryptionKey(cfg.EncryptionKey)
	if err != nil {
		slog.Error("invalid encryption key", "error", err)
		os.Exit(1)
	}
	if encKey == nil {
		slog.Warn("encryption key not set — provider configs stored in plaintext")
	}

	pg, err := postgres.Connect(cfg.DatabaseURL)
	if err != nil {
		slog.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer pg.Close()

	tenantRepo := postgres.NewTenantRepo(pg, encKey)
	outboxRepo := postgres.NewOutboxRepo(pg)
	emailLogRepo := postgres.NewEmailLogRepo(pg)

	providers := map[string]provider.Provider{
		"sendgrid": provider.NewSendGrid(),
		"smtp":     provider.NewSMTP(),
		"mock":     provider.NewMock(),
	}

	eng := engine.New(providers, tenantRepo, outboxRepo, emailLogRepo)
	proc := &intake.Processor{Engine: eng, TenantRepo: tenantRepo}
	wrk := worker.New(eng, outboxRepo)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go wrk.Start(ctx)

	var natsClient *natsjs.Client
	if cfg.NATSURL != "" {
		nc, err := natsjs.Connect(cfg.NATSURL, "ngo-notification")
		if err != nil {
			slog.Error("nats connection failed", "error", err)
			os.Exit(1)
		}
		natsClient = nc
		defer nc.Close()
		if err := nc.EnsureStream(ctx); err != nil {
			slog.Error("ensure notifications stream failed", "error", err)
			os.Exit(1)
		}
		go func() {
			slog.Info("nats inbound consumer starting", "url", cfg.NATSURL)
			err := natsjs.Consume(ctx, nc.JS, slog.Default(), func(c context.Context, apiKey string, body []byte) error {
				_, err := proc.Process(c, apiKey, body)
				return err
			})
			if err != nil && ctx.Err() == nil {
				slog.Error("nats consumer stopped", "error", err)
				cancel()
			}
		}()
	} else {
		slog.Warn("NATS_URL not set — inbound JetStream consumer disabled; HTTP /v1/notifications still available")
	}

	healthChecks := api.HealthChecks{
		Database: pg.Ping,
	}
	if natsClient != nil {
		healthChecks.NATS = func(context.Context) error {
			if !natsClient.NC.IsConnected() {
				return errors.New("nats not connected")
			}
			return nil
		}
	}

	app := api.NewRouter(eng, tenantRepo, emailLogRepo, proc, healthChecks)

	go func() {
		slog.Info("server starting", "port", cfg.Port)
		if err := app.Listen(":" + strconv.Itoa(cfg.Port)); err != nil {
			slog.Error("server error", "error", err)
			cancel()
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	slog.Info("shutting down server")
	cancel()
	app.Shutdown()
}
