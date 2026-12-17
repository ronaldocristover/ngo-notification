package repository

import (
    "context"
    "time"

    "ngo-notification/internal/domain"
)

type TenantRepository interface {
    FindByAPIKey(ctx context.Context, apiKey string) (*domain.Tenant, error)
    GetProviderConfigs(ctx context.Context, tenantID string) ([]domain.TenantProviderConfig, error)
}

type OutboxRepository interface {
    Insert(ctx context.Context, outbox *domain.Outbox) error
    FetchForRetry(ctx context.Context, limit int, now time.Time) ([]domain.Outbox, error)
    ClaimForRetry(ctx context.Context, workerID string, limit int, now time.Time, lease time.Duration) ([]domain.Outbox, error)
    UpdateStatus(ctx context.Context, id string, status domain.OutboxStatus, lastErr string) error
    UpdateStatusClaimed(ctx context.Context, id, workerID string, status domain.OutboxStatus, lastErr string) error
    IncrementRetry(ctx context.Context, id string, nextRetryAt time.Time) error
    IncrementRetryClaimed(ctx context.Context, id, workerID string, nextRetryAt time.Time, lastErr string) error
}

type EmailLogRepository interface {
    Insert(ctx context.Context, log *domain.EmailLog) error
    UpdateStatus(ctx context.Context, messageID string, status domain.EmailLogStatus, rawEvent map[string]interface{}) error
    FindByMessageID(ctx context.Context, tenantID, messageID string) (*domain.EmailLog, error)
}

type IdempotencyRepository interface {
    Claim(ctx context.Context, tenantID, key, requestHash string, expiresAt time.Time) (*domain.IdempotencyRecord, bool, error)
    Complete(ctx context.Context, tenantID, key, outboxID string, responseJSON []byte) error
    Release(ctx context.Context, tenantID, key string) error
    DeleteExpired(ctx context.Context, now time.Time, limit int) (int64, error)
}
