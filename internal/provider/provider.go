package provider

import (
    "context"
    "ngo-notification/internal/domain"
)

type Provider interface {
    Name() string
    Send(ctx context.Context, email *domain.Email, cfg domain.ProviderConfig) (messageID string, err error)
}
