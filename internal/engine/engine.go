package engine

import (
    "context"
    "fmt"
    "log/slog"
    "time"

    "github.com/google/uuid"
    "github.com/ronaldo/notification-svc/internal/domain"
    "github.com/ronaldo/notification-svc/internal/provider"
    "github.com/ronaldo/notification-svc/internal/repository"
)

type Engine struct {
    providers      map[string]provider.Provider
    tenantRepo     repository.TenantRepository
    outboxRepo     repository.OutboxRepository
    emailLogRepo   repository.EmailLogRepository
    defaultTimeout time.Duration
}

func New(
    providers map[string]provider.Provider,
    tenantRepo repository.TenantRepository,
    outboxRepo repository.OutboxRepository,
    emailLogRepo repository.EmailLogRepository,
    opts ...Option,
) *Engine {
    e := &Engine{
        providers:      providers,
        tenantRepo:     tenantRepo,
        outboxRepo:     outboxRepo,
        emailLogRepo:   emailLogRepo,
        defaultTimeout: 30 * time.Second,
    }
    for _, opt := range opts {
        opt(e)
    }
    return e
}

type Option func(*Engine)

func WithTimeout(d time.Duration) Option {
    return func(e *Engine) {
        e.defaultTimeout = d
    }
}

type SendResult struct {
    MessageID string
    Provider  string
}

func (e *Engine) Send(ctx context.Context, email *domain.Email) (*SendResult, error) {
    log := slog.With("tenant_id", email.TenantID)

    configs, err := e.tenantRepo.GetProviderConfigs(ctx, email.TenantID)
    if err != nil {
        return nil, fmt.Errorf("get provider configs: %w", err)
    }
    if len(configs) == 0 {
        return nil, fmt.Errorf("no provider configured for tenant %s", email.TenantID)
    }

    var cfg domain.TenantProviderConfig
    if email.Provider != "" {
        for _, c := range configs {
            if c.Provider == email.Provider {
                cfg = c
                break
            }
        }
        if cfg.Provider == "" {
            return nil, fmt.Errorf("provider %s not found for tenant", email.Provider)
        }
    } else {
        for _, c := range configs {
            if c.IsDefault {
                cfg = c
                break
            }
        }
        if cfg.Provider == "" {
            cfg = configs[0]
        }
    }

    prov, ok := e.providers[cfg.Provider]
    if !ok {
        return nil, fmt.Errorf("provider %s not registered", cfg.Provider)
    }

    outbox := &domain.Outbox{
        ID:         uuid.New().String(),
        TenantID:   email.TenantID,
        Email:      *email,
        Status:     domain.OutboxStatusPending,
        MaxRetries: 3,
        CreatedAt:  time.Now(),
    }

    if err := e.outboxRepo.Insert(ctx, outbox); err != nil {
        return nil, fmt.Errorf("insert outbox: %w", err)
    }

    sendCtx, cancel := context.WithTimeout(ctx, e.defaultTimeout)
    defer cancel()

    messageID, err := prov.Send(sendCtx, email, cfg.Config)
    if err != nil {
        log.ErrorContext(ctx, "provider send failed", "provider", cfg.Provider, "error", err)
        nextRetry := time.Now().Add(30 * time.Second)
        if uErr := e.outboxRepo.IncrementRetry(ctx, outbox.ID, nextRetry); uErr != nil {
            log.ErrorContext(ctx, "update outbox retry failed", "error", uErr)
        }
        return nil, fmt.Errorf("send via %s: %w", cfg.Provider, err)
    }

    if err := e.outboxRepo.UpdateStatus(ctx, outbox.ID, domain.OutboxStatusSent, ""); err != nil {
        log.ErrorContext(ctx, "update outbox status failed", "error", err)
    }

    for _, to := range email.To {
        elog := &domain.EmailLog{
            ID:        uuid.New().String(),
            TenantID:  email.TenantID,
            MessageID: messageID,
            ToEmail:   to,
            Status:    domain.EmailLogAccepted,
            CreatedAt: time.Now(),
        }
        if err := e.emailLogRepo.Insert(ctx, elog); err != nil {
            log.ErrorContext(ctx, "insert email log failed", "error", err)
        }
    }

    log.InfoContext(ctx, "email accepted",
        "provider", cfg.Provider,
        "message_id", messageID,
    )

    return &SendResult{
        MessageID: messageID,
        Provider:  cfg.Provider,
    }, nil
}

func (e *Engine) RetryOutbox(ctx context.Context, outbox domain.Outbox) error {
    log := slog.With("outbox_id", outbox.ID, "tenant_id", outbox.TenantID)

    configs, err := e.tenantRepo.GetProviderConfigs(ctx, outbox.TenantID)
    if err != nil {
        return fmt.Errorf("get provider configs: %w", err)
    }

    email := outbox.Email
    var cfg domain.TenantProviderConfig
    if email.Provider != "" {
        for _, c := range configs {
            if c.Provider == email.Provider {
                cfg = c
                break
            }
        }
    } else {
        for _, c := range configs {
            if c.IsDefault {
                cfg = c
                break
            }
        }
    }
    if cfg.Provider == "" && len(configs) > 0 {
        cfg = configs[0]
    }
    if cfg.Provider == "" {
        return fmt.Errorf("no provider config for tenant %s", outbox.TenantID)
    }

    prov, ok := e.providers[cfg.Provider]
    if !ok {
        return fmt.Errorf("provider %s not registered", cfg.Provider)
    }

    sendCtx, cancel := context.WithTimeout(ctx, e.defaultTimeout)
    defer cancel()

    messageID, err := prov.Send(sendCtx, &email, cfg.Config)
    if err != nil {
        nextRetry := nextBackoff(outbox.RetryCount + 1)
        log.ErrorContext(ctx, "retry failed",
            "error", err,
            "retry_count", outbox.RetryCount+1,
            "next_retry_in", nextRetry,
        )

        if outbox.RetryCount+1 >= outbox.MaxRetries {
            if uErr := e.outboxRepo.UpdateStatus(ctx, outbox.ID, domain.OutboxStatusFailed, err.Error()); uErr != nil {
                log.ErrorContext(ctx, "update outbox failed", "error", uErr)
            }
            return fmt.Errorf("max retries reached: %w", err)
        }

        nextAt := time.Now().Add(nextRetry)
        if uErr := e.outboxRepo.IncrementRetry(ctx, outbox.ID, nextAt); uErr != nil {
            log.ErrorContext(ctx, "increment retry failed", "error", uErr)
        }
        return fmt.Errorf("retry %d/%d failed: %w", outbox.RetryCount+1, outbox.MaxRetries, err)
    }

    if err := e.outboxRepo.UpdateStatus(ctx, outbox.ID, domain.OutboxStatusSent, ""); err != nil {
        log.ErrorContext(ctx, "update outbox status failed", "error", err)
    }

    for _, to := range email.To {
        elog := &domain.EmailLog{
            ID:        uuid.New().String(),
            TenantID:  outbox.TenantID,
            MessageID: messageID,
            ToEmail:   to,
            Status:    domain.EmailLogAccepted,
            CreatedAt: time.Now(),
        }
        if err := e.emailLogRepo.Insert(ctx, elog); err != nil {
            log.ErrorContext(ctx, "insert email log failed", "error", err)
        }
    }

    log.InfoContext(ctx, "email delivered after retry",
        "provider", cfg.Provider,
        "message_id", messageID,
    )
    return nil
}

func nextBackoff(retry int) time.Duration {
    switch retry {
    case 1:
        return 30 * time.Second
    case 2:
        return 5 * time.Minute
    default:
        return 1 * time.Hour
    }
}
