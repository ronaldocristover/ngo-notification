package provider_test

import (
	"context"
	"testing"

	"ngo-notification/internal/domain"
	"ngo-notification/internal/provider"
)

func TestMockProvider_NameAndSuccess(t *testing.T) {
	p := provider.NewMock()
	if p.Name() != "mock" {
		t.Fatalf("name: got %q", p.Name())
	}
	email := &domain.Email{To: []string{"a@test.com"}, Subject: "Hello"}
	cfg := domain.ProviderConfig{FromEmail: "noreply@test.com"}

	id, err := p.Send(context.Background(), email, cfg)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if id != "mock_msg_id" {
		t.Fatalf("message id: got %q", id)
	}
	if len(p.Sent) != 1 {
		t.Fatalf("expected 1 send, got %d", len(p.Sent))
	}
	if p.Sent[0].Email != email || p.Sent[0].Cfg.FromEmail != "noreply@test.com" {
		t.Fatalf("unexpected sent call: %+v", p.Sent[0])
	}
}

func TestMockProvider_Failure(t *testing.T) {
	p := provider.NewMock()
	p.ShouldFail = true

	if _, err := p.Send(context.Background(), &domain.Email{}, domain.ProviderConfig{}); err == nil {
		t.Fatal("expected failure")
	}
	if len(p.Sent) != 1 {
		t.Fatalf("expected failure call to be recorded, got %d", len(p.Sent))
	}
}
