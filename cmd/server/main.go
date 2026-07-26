package main

import (
    "context"
    "log/slog"
    "os"
    "os/signal"
    "strconv"
    "syscall"

    "github.com/joho/godotenv"
    "github.com/ronaldo/notification-svc/internal/api"
    "github.com/ronaldo/notification-svc/internal/config"
    "github.com/ronaldo/notification-svc/internal/crypto"
    "github.com/ronaldo/notification-svc/internal/engine"
    "github.com/ronaldo/notification-svc/internal/provider"
    "github.com/ronaldo/notification-svc/internal/repository/postgres"
    "github.com/ronaldo/notification-svc/internal/worker"
)

func main() {
    godotenv.Load()
    cfg := config.Load()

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
    wrk := worker.New(eng, outboxRepo)

    app := api.NewRouter(eng, tenantRepo, emailLogRepo)

    ctx, cancel := context.WithCancel(context.Background())
    defer cancel()

    go wrk.Start(ctx)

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
