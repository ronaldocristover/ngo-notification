package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"ngo-notification/internal/domain"
)

type IdempotencyRepo struct {
	db *sql.DB
}

func NewIdempotencyRepo(db *sql.DB) *IdempotencyRepo {
	return &IdempotencyRepo{db: db}
}

func (r *IdempotencyRepo) Claim(ctx context.Context, tenantID, key, requestHash string, expiresAt time.Time) (*domain.IdempotencyRecord, bool, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT IGNORE INTO idempotency_keys
			(tenant_id, idempotency_key, request_hash, status, expires_at)
		 VALUES (?, ?, ?, ?, ?)`,
		tenantID, key, requestHash, string(domain.IdempotencyInProgress), expiresAt,
	)
	if err != nil {
		return nil, false, fmt.Errorf("insert idempotency claim: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, false, fmt.Errorf("idempotency claim rows: %w", err)
	}
	if affected == 1 {
		return &domain.IdempotencyRecord{
			TenantID:    tenantID,
			Key:         key,
			RequestHash: requestHash,
			Status:      domain.IdempotencyInProgress,
			ExpiresAt:   expiresAt,
		}, true, nil
	}

	now := time.Now().UTC()
	takeover, err := r.db.ExecContext(ctx,
		`UPDATE idempotency_keys
		 SET request_hash = ?, status = ?, response_json = NULL, outbox_id = NULL,
		     expires_at = ?, updated_at = UTC_TIMESTAMP(6)
		 WHERE tenant_id = ? AND idempotency_key = ? AND expires_at <= ?`,
		requestHash, string(domain.IdempotencyInProgress), expiresAt,
		tenantID, key, now,
	)
	if err != nil {
		return nil, false, fmt.Errorf("takeover expired idempotency claim: %w", err)
	}
	affected, err = takeover.RowsAffected()
	if err != nil {
		return nil, false, fmt.Errorf("idempotency takeover rows: %w", err)
	}
	if affected == 1 {
		return &domain.IdempotencyRecord{
			TenantID:    tenantID,
			Key:         key,
			RequestHash: requestHash,
			Status:      domain.IdempotencyInProgress,
			ExpiresAt:   expiresAt,
		}, true, nil
	}

	rec, err := scanIdempotencyRecord(r.db.QueryRowContext(ctx,
		`SELECT tenant_id, idempotency_key, request_hash, status, response_json, outbox_id, expires_at
		 FROM idempotency_keys
		 WHERE tenant_id = ? AND idempotency_key = ?`, tenantID, key,
	))
	if err != nil {
		return nil, false, fmt.Errorf("select idempotency claim: %w", err)
	}
	return rec, false, nil
}

func (r *IdempotencyRepo) Complete(ctx context.Context, tenantID, key, outboxID string, responseJSON []byte) error {
	var outbox any
	if outboxID != "" {
		outbox = outboxID
	}
	var response any
	if len(responseJSON) > 0 {
		response = responseJSON
	}

	if _, err := r.db.ExecContext(ctx,
		`UPDATE idempotency_keys
		 SET status = ?, outbox_id = ?, response_json = ?, updated_at = UTC_TIMESTAMP(6)
		 WHERE tenant_id = ? AND idempotency_key = ?`,
		string(domain.IdempotencyCompleted), outbox, response, tenantID, key,
	); err != nil {
		return fmt.Errorf("complete idempotency: %w", err)
	}
	return nil
}

func (r *IdempotencyRepo) Release(ctx context.Context, tenantID, key string) error {
	if _, err := r.db.ExecContext(ctx,
		`DELETE FROM idempotency_keys
		 WHERE tenant_id = ? AND idempotency_key = ? AND status = ?`,
		tenantID, key, string(domain.IdempotencyInProgress),
	); err != nil {
		return fmt.Errorf("release idempotency: %w", err)
	}
	return nil
}

func (r *IdempotencyRepo) DeleteExpired(ctx context.Context, now time.Time, limit int) (int64, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM idempotency_keys WHERE expires_at <= ? LIMIT ?`,
		now, limit,
	)
	if err != nil {
		return 0, fmt.Errorf("delete expired idempotency keys: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete expired idempotency rows: %w", err)
	}
	return n, nil
}

type idempotencyScanner interface {
	Scan(dest ...any) error
}

func scanIdempotencyRecord(row idempotencyScanner) (*domain.IdempotencyRecord, error) {
	var rec domain.IdempotencyRecord
	var status string
	var response []byte
	var outboxID sql.NullString
	if err := row.Scan(
		&rec.TenantID, &rec.Key, &rec.RequestHash, &status,
		&response, &outboxID, &rec.ExpiresAt,
	); err != nil {
		return nil, err
	}
	rec.Status = domain.IdempotencyStatus(status)
	rec.ResponseJSON = response
	rec.OutboxID = outboxID.String
	return &rec, nil
}
