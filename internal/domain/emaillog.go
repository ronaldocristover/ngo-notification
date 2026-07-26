package domain

import "time"

type EmailLogStatus string

const (
    EmailLogAccepted  EmailLogStatus = "accepted"
    EmailLogDelivered EmailLogStatus = "delivered"
    EmailLogBounce    EmailLogStatus = "bounce"
    EmailLogDrop      EmailLogStatus = "drop"
    EmailLogDeferred  EmailLogStatus = "deferred"
    EmailLogOpen      EmailLogStatus = "open"
    EmailLogClick     EmailLogStatus = "click"
    EmailLogSpam      EmailLogStatus = "spam_report"
)

type EmailLog struct {
    ID        string
    TenantID  string
    MessageID string
    ToEmail   string
    Status    EmailLogStatus
    RawEvent  map[string]interface{}
    CreatedAt time.Time
    UpdatedAt time.Time
}
