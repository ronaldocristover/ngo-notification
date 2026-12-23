package intake

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"ngo-notification/internal/domain"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/provider"
	"ngo-notification/pkg/errs"
)

func TestProcessLocalWelcome(t *testing.T) {
	p, mock := testProcessor()
	body := []byte(`{
		"idempotency_key":"k1",
		"channel":"email",
		"email":{"to":["ana@test.com"],"template_id":"local-welcome-en","variables":{"first_name":"Ana","portal_url":"http://localhost:3000"}}
	}`)
	res, err := p.Process(context.Background(), "dev-key", "", body)
	if err != nil || res.InboxID == "" {
		t.Fatalf("%+v %v", res, err)
	}
	if len(mock.Sent) != 1 || mock.Sent[0].Email.Subject != "Welcome" {
		t.Fatalf("%+v", mock.Sent)
	}
	if !strings.Contains(mock.Sent[0].Email.HTMLBody, "localhost:3000") {
		t.Fatalf("html %s", mock.Sent[0].Email.HTMLBody)
	}
}

func TestProcessMissingFields(t *testing.T) {
	p, _ := testProcessor()
	_, err := p.Process(context.Background(), "dev-key", "", []byte(`{"email":{"to":["a@b.c"]}}`))
	if !errors.Is(err, errs.ErrInvalidPayload) {
		t.Fatalf("%v", err)
	}
}

func TestProcessBadAPIKey(t *testing.T) {
	p, _ := testProcessor()
	p.TenantRepo = &denyTenant{}
	_, err := p.Process(context.Background(), "bad", "", []byte(`{"email":{"to":["a@b.c"],"template_id":"local-welcome-en"}}`))
	if !errors.Is(err, errs.ErrUnauthorized) || !Permanent(err) {
		t.Fatalf("%v", err)
	}
}

func TestProcessUnknownLocalTemplate(t *testing.T) {
	p, _ := testProcessor()
	_, err := p.Process(context.Background(), "dev-key", "", []byte(`{"email":{"to":["a@b.c"],"template_id":"local-nope"}}`))
	if !errors.Is(err, errs.ErrInvalidPayload) {
		t.Fatalf("%v", err)
	}
}

func testProcessor() (*Processor, *provider.MockProvider) {
	mock := provider.NewMock()
	tenants := &memTenant{key: "dev-key"}
	eng := engine.New(
		map[string]provider.Provider{"mock": mock},
		tenants,
		&memOutbox{},
		&memLogs{},
	)
	return &Processor{Engine: eng, TenantRepo: tenants}, mock
}

type memTenant struct {
	key string
	mu  sync.Mutex
}

func (r *memTenant) FindByAPIKey(_ context.Context, apiKey string) (*domain.Tenant, error) {
	if apiKey != r.key {
		return nil, errors.New("not found")
	}
	return &domain.Tenant{ID: "t1", Name: "NGO", IsActive: true}, nil
}

func (r *memTenant) FindByID(_ context.Context, id string) (*domain.Tenant, error) {
	if id != "t1" {
		return nil, errors.New("not found")
	}
	return &domain.Tenant{ID: "t1", Name: "NGO", IsActive: true}, nil
}

func (r *memTenant) GetProviderConfigs(_ context.Context, _ string) ([]domain.TenantProviderConfig, error) {
	return []domain.TenantProviderConfig{{
		ID: "c1", TenantID: "t1", Provider: "mock", IsDefault: true,
		Config: domain.ProviderConfig{FromEmail: "noreply@test.com", FromName: "NGO"},
	}}, nil
}

type denyTenant struct{}

func (denyTenant) FindByAPIKey(context.Context, string) (*domain.Tenant, error) {
	return nil, errors.New("nope")
}
func (denyTenant) FindByID(context.Context, string) (*domain.Tenant, error) {
	return nil, errors.New("nope")
}
func (denyTenant) GetProviderConfigs(context.Context, string) ([]domain.TenantProviderConfig, error) {
	return nil, nil
}

type memOutbox struct{ mu sync.Mutex }

func (m *memOutbox) Insert(context.Context, *domain.Outbox) error { return nil }
func (m *memOutbox) FetchForRetry(context.Context, int, time.Time) ([]domain.Outbox, error) {
	return nil, nil
}
func (m *memOutbox) ClaimForRetry(context.Context, string, int, time.Time, time.Duration) ([]domain.Outbox, error) {
	return nil, nil
}
func (m *memOutbox) UpdateStatus(context.Context, string, domain.OutboxStatus, string) error {
	return nil
}
func (m *memOutbox) UpdateStatusClaimed(context.Context, string, string, domain.OutboxStatus, string) error {
	return nil
}
func (m *memOutbox) IncrementRetry(context.Context, string, time.Time) error { return nil }
func (m *memOutbox) IncrementRetryClaimed(context.Context, string, string, time.Time, string) error {
	return nil
}

type memLogs struct{}

func (memLogs) Insert(context.Context, *domain.EmailLog) error { return nil }
func (memLogs) UpdateStatus(context.Context, string, domain.EmailLogStatus, map[string]interface{}) error {
	return nil
}
func (memLogs) FindByMessageID(context.Context, string, string) (*domain.EmailLog, error) {
	return nil, errors.New("not found")
}
