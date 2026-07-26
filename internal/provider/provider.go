package provider

import (
    "context"
    "github.com/ronaldo/notification-svc/internal/domain"
)

type Provider interface {
    Name() string
    Send(ctx context.Context, email *domain.Email, cfg domain.ProviderConfig) (messageID string, err error)
}
