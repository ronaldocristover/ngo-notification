package ratelimit

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type Limiter interface {
	Allow(ctx context.Context, bucket string, limit int, window time.Duration, now time.Time) (bool, time.Duration, error)
	Count(ctx context.Context, bucket string, window time.Duration, now time.Time) (int, error)
}

type MySQLLimiter struct {
	db *sql.DB
}

func NewMySQLLimiter(db *sql.DB) *MySQLLimiter {
	return &MySQLLimiter{db: db}
}

func (l *MySQLLimiter) Allow(ctx context.Context, bucket string, limit int, window time.Duration, now time.Time) (bool, time.Duration, error) {
	if limit <= 0 || window <= 0 {
		return true, 0, nil
	}
	now = now.UTC()
	windowStart := now.Truncate(window)

	conn, err := l.db.Conn(ctx)
	if err != nil {
		return false, 0, fmt.Errorf("acquire rate limit connection: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx,
		`INSERT INTO rate_limits (bucket, window_start, count)
		 VALUES (?, ?, LAST_INSERT_ID(1))
		 ON DUPLICATE KEY UPDATE
		   count = LAST_INSERT_ID(IF(window_start = VALUES(window_start), count + 1, 1)),
		   window_start = VALUES(window_start)`,
		bucket, windowStart,
	); err != nil {
		return false, 0, fmt.Errorf("update rate limit bucket: %w", err)
	}

	var count int
	if err := conn.QueryRowContext(ctx, `SELECT LAST_INSERT_ID()`).Scan(&count); err != nil {
		return false, 0, fmt.Errorf("read rate limit count: %w", err)
	}
	if count > limit {
		retryAfter := windowStart.Add(window).Sub(now)
		if retryAfter < 0 {
			retryAfter = 0
		}
		return false, retryAfter, nil
	}
	return true, 0, nil
}

func (l *MySQLLimiter) Count(ctx context.Context, bucket string, window time.Duration, now time.Time) (int, error) {
	if window <= 0 {
		return 0, nil
	}
	windowStart := now.UTC().Truncate(window)
	var count int
	var start time.Time
	err := l.db.QueryRowContext(ctx,
		`SELECT count, window_start FROM rate_limits WHERE bucket = ?`, bucket,
	).Scan(&count, &start)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("count rate limit bucket: %w", err)
	}
	if !start.Equal(windowStart) {
		return 0, nil
	}
	return count, nil
}
