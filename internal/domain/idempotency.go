package domain

import "time"

type IdempotencyStatus string

const (
	IdempotencyInProgress IdempotencyStatus = "in_progress"
	IdempotencyCompleted  IdempotencyStatus = "completed"
)

type IdempotencyRecord struct {
	TenantID     string
	Key          string
	RequestHash  string
	Status       IdempotencyStatus
	ResponseJSON []byte
	OutboxID     string
	ExpiresAt    time.Time
}
