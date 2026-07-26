package postgres

import (
    "context"
    "encoding/json"
    "fmt"

    "github.com/jackc/pgx/v5/pgxpool"
    "github.com/ronaldo/notification-svc/internal/domain"
)

type EmailLogRepo struct {
    pool *pgxpool.Pool
}

func NewEmailLogRepo(pool *pgxpool.Pool) *EmailLogRepo {
    return &EmailLogRepo{pool: pool}
}

func (r *EmailLogRepo) Insert(ctx context.Context, elog *domain.EmailLog) error {
    raw, err := json.Marshal(elog.RawEvent)
    if err != nil {
        return fmt.Errorf("marshal raw event: %w", err)
    }

    _, err = r.pool.Exec(ctx,
        `INSERT INTO email_logs (id, tenant_id, message_id, to_email, status, raw_event, created_at, updated_at)
         VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`,
        elog.ID, elog.TenantID, elog.MessageID, elog.ToEmail, elog.Status, raw, elog.CreatedAt,
    )
    if err != nil {
        return fmt.Errorf("insert email log: %w", err)
    }
    return nil
}

func (r *EmailLogRepo) UpdateStatus(ctx context.Context, messageID string, status domain.EmailLogStatus, rawEvent map[string]interface{}) error {
    raw, err := json.Marshal(rawEvent)
    if err != nil {
        return fmt.Errorf("marshal raw event: %w", err)
    }

    _, err = r.pool.Exec(ctx,
        `UPDATE email_logs SET status = $1, raw_event = $2, updated_at = NOW() WHERE message_id = $3`,
        status, raw, messageID,
    )
    if err != nil {
        return fmt.Errorf("update email log status: %w", err)
    }
    return nil
}

func (r *EmailLogRepo) FindByMessageID(ctx context.Context, messageID string) (*domain.EmailLog, error) {
    var elog domain.EmailLog
    var raw []byte
    err := r.pool.QueryRow(ctx,
        `SELECT id, tenant_id, message_id, to_email, status, raw_event, created_at, updated_at
         FROM email_logs WHERE message_id = $1 LIMIT 1`, messageID,
    ).Scan(&elog.ID, &elog.TenantID, &elog.MessageID, &elog.ToEmail, &elog.Status, &raw, &elog.CreatedAt, &elog.UpdatedAt)
    if err != nil {
        return nil, fmt.Errorf("find email log: %w", err)
    }
    json.Unmarshal(raw, &elog.RawEvent)
    return &elog, nil
}
