package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"ngo-notification/internal/domain"
)

type EmailLogRepo struct {
	db *sql.DB
}

func NewEmailLogRepo(db *sql.DB) *EmailLogRepo {
	return &EmailLogRepo{db: db}
}

func (r *EmailLogRepo) Insert(ctx context.Context, elog *domain.EmailLog) error {
	raw, err := json.Marshal(elog.RawEvent)
	if err != nil {
		return fmt.Errorf("marshal raw event: %w", err)
	}

	_, err = r.db.ExecContext(ctx,
		`INSERT INTO email_logs (id, tenant_id, message_id, to_email, status, raw_event, created_at, updated_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		elog.ID, elog.TenantID, elog.MessageID, elog.ToEmail, string(elog.Status), raw, elog.CreatedAt, elog.CreatedAt,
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

	_, err = r.db.ExecContext(ctx,
		`UPDATE email_logs SET status = ?, raw_event = ?, updated_at = UTC_TIMESTAMP(6) WHERE message_id = ?`,
		string(status), raw, messageID,
	)
	if err != nil {
		return fmt.Errorf("update email log status: %w", err)
	}
	return nil
}

func (r *EmailLogRepo) FindByMessageID(ctx context.Context, tenantID, messageID string) (*domain.EmailLog, error) {
	var elog domain.EmailLog
	var status string
	var raw []byte
	err := r.db.QueryRowContext(ctx,
		`SELECT id, tenant_id, message_id, to_email, status, raw_event, created_at, updated_at
         FROM email_logs WHERE tenant_id = ? AND message_id = ? LIMIT 1`, tenantID, messageID,
	).Scan(&elog.ID, &elog.TenantID, &elog.MessageID, &elog.ToEmail, &status, &raw, &elog.CreatedAt, &elog.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("find email log: %w", err)
	}
	elog.Status = domain.EmailLogStatus(status)
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &elog.RawEvent); err != nil {
			return nil, fmt.Errorf("unmarshal raw event: %w", err)
		}
	}
	return &elog, nil
}
