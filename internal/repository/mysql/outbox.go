package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"ngo-notification/internal/domain"
)

type OutboxRepo struct {
	db *sql.DB
}

func NewOutboxRepo(db *sql.DB) *OutboxRepo {
	return &OutboxRepo{db: db}
}

func (r *OutboxRepo) Insert(ctx context.Context, outbox *domain.Outbox) error {
	payload, err := json.Marshal(outbox.Email)
	if err != nil {
		return fmt.Errorf("marshal email payload: %w", err)
	}

	_, err = r.db.ExecContext(ctx,
		`INSERT INTO outbox (id, tenant_id, email_payload, status, retry_count, max_retries, created_at, updated_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		outbox.ID, outbox.TenantID, payload, string(outbox.Status), outbox.RetryCount, outbox.MaxRetries, outbox.CreatedAt, outbox.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("insert outbox: %w", err)
	}
	return nil
}

func (r *OutboxRepo) FetchForRetry(ctx context.Context, limit int, now time.Time) ([]domain.Outbox, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, tenant_id, email_payload, status, retry_count, max_retries,
                next_retry_at, COALESCE(last_error, '') AS last_error,
                COALESCE(locked_by, '') AS locked_by, locked_until, created_at, updated_at
         FROM outbox
         WHERE status = 'retrying' AND next_retry_at <= ?
         ORDER BY next_retry_at ASC
         LIMIT ?`, now, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("fetch for retry: %w", err)
	}
	defer rows.Close()

	outboxes, err := scanOutboxes(rows)
	if err != nil {
		return nil, fmt.Errorf("fetch for retry: %w", err)
	}
	return outboxes, nil
}

func (r *OutboxRepo) ClaimForRetry(ctx context.Context, workerID string, limit int, now time.Time, lease time.Duration) ([]domain.Outbox, error) {
	claimToken := workerID
	if claimToken == "" {
		claimToken = uuid.NewString()
	}
	if len(claimToken) > 64 {
		claimToken = claimToken[:64]
	}
	now = now.UTC().Truncate(time.Microsecond)
	leaseUntil := now.Add(lease).Truncate(time.Microsecond)

	_, err := r.db.ExecContext(ctx,
		`UPDATE outbox
         SET locked_by = ?, locked_until = ?, updated_at = UTC_TIMESTAMP(6)
         WHERE status IN ('pending', 'retrying')
           AND (next_retry_at IS NULL OR next_retry_at <= ?)
           AND (locked_until IS NULL OR locked_until < ?)
         ORDER BY next_retry_at IS NULL DESC, next_retry_at ASC, created_at ASC
         LIMIT ?`,
		claimToken, leaseUntil, now, now, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("claim outbox: %w", err)
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT id, tenant_id, email_payload, status, retry_count, max_retries,
                next_retry_at, COALESCE(last_error, '') AS last_error,
                COALESCE(locked_by, '') AS locked_by, locked_until, created_at, updated_at
         FROM outbox
         WHERE locked_by = ? AND locked_until = ?
         ORDER BY created_at ASC`,
		claimToken, leaseUntil,
	)
	if err != nil {
		return nil, fmt.Errorf("select claimed outbox: %w", err)
	}
	defer rows.Close()

	outboxes, err := scanOutboxes(rows)
	if err != nil {
		return nil, fmt.Errorf("select claimed outbox: %w", err)
	}
	return outboxes, nil
}

func scanOutboxes(rows *sql.Rows) ([]domain.Outbox, error) {
	var outboxes []domain.Outbox
	for rows.Next() {
		var ob domain.Outbox
		var payload []byte
		var status string
		var nextRetry sql.NullTime
		var lockedUntil sql.NullTime
		if err := rows.Scan(&ob.ID, &ob.TenantID, &payload, &status,
			&ob.RetryCount, &ob.MaxRetries, &nextRetry, &ob.LastError,
			&ob.LockedBy, &lockedUntil, &ob.CreatedAt, &ob.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan outbox: %w", err)
		}
		ob.Status = domain.OutboxStatus(status)
		if err := json.Unmarshal(payload, &ob.Email); err != nil {
			return nil, fmt.Errorf("unmarshal email payload: %w", err)
		}
		if nextRetry.Valid {
			t := nextRetry.Time
			ob.NextRetryAt = &t
		}
		if lockedUntil.Valid {
			t := lockedUntil.Time
			ob.LockedUntil = &t
		}
		outboxes = append(outboxes, ob)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("scan outbox rows: %w", err)
	}
	return outboxes, nil
}

func (r *OutboxRepo) UpdateStatus(ctx context.Context, id string, status domain.OutboxStatus, lastErr string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE outbox SET status = ?, last_error = ?, updated_at = UTC_TIMESTAMP(6) WHERE id = ?`,
		string(status), lastErr, id,
	)
	if err != nil {
		return fmt.Errorf("update outbox status: %w", err)
	}
	return nil
}

func (r *OutboxRepo) UpdateStatusClaimed(ctx context.Context, id, workerID string, status domain.OutboxStatus, lastErr string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE outbox
         SET status = ?, last_error = ?, locked_by = NULL, locked_until = NULL, updated_at = UTC_TIMESTAMP(6)
         WHERE id = ? AND locked_by = ?`,
		string(status), lastErr, id, workerID,
	)
	if err != nil {
		return fmt.Errorf("update claimed outbox status: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("update claimed outbox rows: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("outbox claim lost: %s", id)
	}
	return nil
}

func (r *OutboxRepo) IncrementRetry(ctx context.Context, id string, nextRetryAt time.Time) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE outbox
         SET status = 'retrying', retry_count = retry_count + 1, next_retry_at = ?, updated_at = UTC_TIMESTAMP(6)
         WHERE id = ?`,
		nextRetryAt, id,
	)
	if err != nil {
		return fmt.Errorf("increment retry: %w", err)
	}
	return nil
}

func (r *OutboxRepo) IncrementRetryClaimed(ctx context.Context, id, workerID string, nextRetryAt time.Time, lastErr string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE outbox
         SET status = 'retrying', retry_count = retry_count + 1, next_retry_at = ?, last_error = ?,
             locked_by = NULL, locked_until = NULL, updated_at = UTC_TIMESTAMP(6)
         WHERE id = ? AND locked_by = ?`,
		nextRetryAt, lastErr, id, workerID,
	)
	if err != nil {
		return fmt.Errorf("increment claimed retry: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("increment claimed retry rows: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("outbox claim lost: %s", id)
	}
	return nil
}
