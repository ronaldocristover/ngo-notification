package domain

import "time"

type OutboxStatus string

const (
    OutboxStatusPending  OutboxStatus = "pending"
    OutboxStatusRetrying OutboxStatus = "retrying"
    OutboxStatusSent     OutboxStatus = "sent"
    OutboxStatusFailed   OutboxStatus = "failed"
)

type Outbox struct {
    ID          string
    TenantID    string
    Email       Email
    Status      OutboxStatus
    RetryCount  int
    MaxRetries  int
	NextRetryAt *time.Time
	LastError   string
	LockedBy    string
	LockedUntil *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}
