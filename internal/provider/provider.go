package provider

import (
    "context"
    "fmt"
    "time"

    "ngo-notification/internal/domain"
)

type Provider interface {
    Name() string
    Send(ctx context.Context, email *domain.Email, cfg domain.ProviderConfig) (messageID string, err error)
}

type RateLimitError struct {
    Provider   string
    RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
    return fmt.Sprintf("%s: rate limited", e.Provider)
}
