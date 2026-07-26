package postgres

import (
    "context"
    "encoding/json"
    "fmt"
    "time"

    "github.com/jackc/pgx/v5/pgxpool"
    "github.com/ronaldo/notification-svc/internal/domain"
)

type OutboxRepo struct {
    pool *pgxpool.Pool
}

func NewOutboxRepo(pool *pgxpool.Pool) *OutboxRepo {
    return &OutboxRepo{pool: pool}
}

func (r *OutboxRepo) Insert(ctx context.Context, outbox *domain.Outbox) error {
    payload, err := json.Marshal(outbox.Email)
    if err != nil {
        return fmt.Errorf("marshal email payload: %w", err)
    }

    _, err = r.pool.Exec(ctx,
        `INSERT INTO outbox (id, tenant_id, email_payload, status, retry_count, max_retries, created_at, updated_at)
         VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`,
        outbox.ID, outbox.TenantID, payload, outbox.Status, outbox.RetryCount, outbox.MaxRetries, outbox.CreatedAt,
    )
    if err != nil {
        return fmt.Errorf("insert outbox: %w", err)
    }
    return nil
}

func (r *OutboxRepo) FetchForRetry(ctx context.Context, limit int, now time.Time) ([]domain.Outbox, error) {
    rows, err := r.pool.Query(ctx,
        `SELECT id, tenant_id, email_payload, status, retry_count, max_retries, next_retry_at, last_error, created_at, updated_at
         FROM outbox
         WHERE status = 'retrying' AND next_retry_at <= $1
         ORDER BY next_retry_at ASC
         LIMIT $2`, now, limit,
    )
    if err != nil {
        return nil, fmt.Errorf("fetch for retry: %w", err)
    }
    defer rows.Close()

    var outboxes []domain.Outbox
    for rows.Next() {
        var ob domain.Outbox
        var payload []byte
        var nextRetry *time.Time
        if err := rows.Scan(&ob.ID, &ob.TenantID, &payload, &ob.Status,
            &ob.RetryCount, &ob.MaxRetries, &nextRetry, &ob.LastError,
            &ob.CreatedAt, &ob.UpdatedAt); err != nil {
            return nil, fmt.Errorf("scan outbox: %w", err)
        }
        if err := json.Unmarshal(payload, &ob.Email); err != nil {
            return nil, fmt.Errorf("unmarshal email payload: %w", err)
        }
        ob.NextRetryAt = nextRetry
        outboxes = append(outboxes, ob)
    }

    return outboxes, nil
}

func (r *OutboxRepo) UpdateStatus(ctx context.Context, id string, status domain.OutboxStatus, lastErr string) error {
    _, err := r.pool.Exec(ctx,
        `UPDATE outbox SET status = $1, last_error = $2, updated_at = NOW() WHERE id = $3`,
        status, lastErr, id,
    )
    if err != nil {
        return fmt.Errorf("update outbox status: %w", err)
    }
    return nil
}

func (r *OutboxRepo) IncrementRetry(ctx context.Context, id string, nextRetryAt time.Time) error {
    _, err := r.pool.Exec(ctx,
        `UPDATE outbox
         SET status = 'retrying', retry_count = retry_count + 1, next_retry_at = $1, updated_at = NOW()
         WHERE id = $2`,
        nextRetryAt, id,
    )
    if err != nil {
        return fmt.Errorf("increment retry: %w", err)
    }
    return nil
}
