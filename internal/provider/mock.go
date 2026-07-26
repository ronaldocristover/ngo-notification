package provider

import (
    "context"
    "fmt"

    "github.com/ronaldo/notification-svc/internal/domain"
)

type MockProvider struct {
    ShouldFail bool
    Sent       []mockSendCall
}

type mockSendCall struct {
    Email *domain.Email
    Cfg   domain.ProviderConfig
}

func NewMock() *MockProvider {
    return &MockProvider{}
}

func (p *MockProvider) Name() string {
    return "mock"
}

func (p *MockProvider) Send(ctx context.Context, email *domain.Email, cfg domain.ProviderConfig) (string, error) {
    p.Sent = append(p.Sent, mockSendCall{Email: email, Cfg: cfg})

    if p.ShouldFail {
        return "", fmt.Errorf("mock: forced failure")
    }

    return "mock_msg_id", nil
}
