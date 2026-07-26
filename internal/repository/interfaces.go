package repository

import (
    "context"
    "time"

    "github.com/ronaldo/notification-svc/internal/domain"
)

type TenantRepository interface {
    FindByAPIKey(ctx context.Context, apiKey string) (*domain.Tenant, error)
    GetProviderConfigs(ctx context.Context, tenantID string) ([]domain.TenantProviderConfig, error)
}

type OutboxRepository interface {
    Insert(ctx context.Context, outbox *domain.Outbox) error
    FetchForRetry(ctx context.Context, limit int, now time.Time) ([]domain.Outbox, error)
    UpdateStatus(ctx context.Context, id string, status domain.OutboxStatus, lastErr string) error
    IncrementRetry(ctx context.Context, id string, nextRetryAt time.Time) error
}

type EmailLogRepository interface {
    Insert(ctx context.Context, log *domain.EmailLog) error
    UpdateStatus(ctx context.Context, messageID string, status domain.EmailLogStatus, rawEvent map[string]interface{}) error
    FindByMessageID(ctx context.Context, messageID string) (*domain.EmailLog, error)
}
