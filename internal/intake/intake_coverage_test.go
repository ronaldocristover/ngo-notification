package intake

import (
	"context"
	"errors"
	"testing"

	"ngo-notification/internal/domain"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/provider"
	"ngo-notification/internal/repository"
	"ngo-notification/pkg/errs"
)

type fixedTenantRepo struct {
	tenant  *domain.Tenant
	err     error
	configs []domain.TenantProviderConfig
	cfgErr  error
}

func (r *fixedTenantRepo) FindByAPIKey(context.Context, string) (*domain.Tenant, error) {
	return r.tenant, r.err
}

func (r *fixedTenantRepo) FindByID(context.Context, string) (*domain.Tenant, error) {
	return r.tenant, r.err
}

func (r *fixedTenantRepo) GetProviderConfigs(context.Context, string) ([]domain.TenantProviderConfig, error) {
	return r.configs, r.cfgErr
}

func newProcWithRepo(repo repository.TenantLookup) (*Processor, *provider.MockProvider) {
	mock := provider.NewMock()
	eng := engine.New(
		map[string]provider.Provider{"mock": mock},
		repo,
		&memOutbox{},
		&memLogs{},
	)
	return &Processor{Engine: eng, TenantRepo: repo}, mock
}

func TestProcess_InvalidJSON(t *testing.T) {
	p, _ := testProcessor()
	_, err := p.Process(context.Background(), "dev-key", "", []byte("{bad"))
	if !errors.Is(err, errs.ErrInvalidPayload) {
		t.Fatalf("expected invalid payload, got %v", err)
	}
}

func TestProcess_InactiveTenant(t *testing.T) {
	p, _ := newProcWithRepo(&fixedTenantRepo{
		tenant: &domain.Tenant{ID: "t1", IsActive: false},
	})
	_, err := p.Process(context.Background(), "key", "", []byte(`{"email":{"to":["a@b.c"],"template_id":"local-welcome-en"}}`))
	if !errors.Is(err, errs.ErrUnauthorized) {
		t.Fatalf("expected unauthorized, got %v", err)
	}
}

func TestProcess_NilTenant(t *testing.T) {
	p, _ := newProcWithRepo(&fixedTenantRepo{})
	_, err := p.Process(context.Background(), "key", "", []byte(`{"email":{"to":["a@b.c"],"template_id":"local-welcome-en"}}`))
	if !errors.Is(err, errs.ErrUnauthorized) {
		t.Fatalf("expected unauthorized, got %v", err)
	}
}

func TestProcess_NonLocalTemplate(t *testing.T) {
	p, mock := testProcessor()
	body := []byte(`{"email":{"to":["a@b.c"],"template_id":"d-abc","variables":{"first_name":"Ada"}}}`)
	res, err := p.Process(context.Background(), "dev-key", "", body)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.InboxID == "" {
		t.Fatal("expected inbox id")
	}
	if len(mock.Sent) != 1 {
		t.Fatalf("expected 1 send, got %d", len(mock.Sent))
	}
	if mock.Sent[0].Email.Subject != "(templated)" || mock.Sent[0].Email.TemplateID != "d-abc" {
		t.Fatalf("unexpected email: %+v", mock.Sent[0].Email)
	}
}

func TestProcess_ProviderFailure(t *testing.T) {
	p, mock := testProcessor()
	mock.ShouldFail = true
	body := []byte(`{"email":{"to":["a@b.c"],"template_id":"local-welcome-en"}}`)
	_, err := p.Process(context.Background(), "dev-key", "", body)
	if err == nil {
		t.Fatal("expected provider error")
	}
	if Permanent(err) {
		t.Fatal("provider failure should be transient")
	}
}

func TestEnqueue_TenantLookup(t *testing.T) {
	body := []byte(`{"email":{"to":["a@b.c"],"template_id":"local-welcome-en"}}`)
	for _, tt := range []struct {
		name     string
		tenantID string
		tenant   *domain.Tenant
	}{
		{name: "empty tenant", tenantID: ""},
		{name: "inactive tenant", tenantID: "t1", tenant: &domain.Tenant{ID: "t1", IsActive: false}},
		{name: "unknown tenant", tenantID: "missing"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p, _ := newProcWithRepo(&fixedTenantRepo{tenant: tt.tenant})
			if _, err := p.Enqueue(context.Background(), tt.tenantID, "", body); !errors.Is(err, errs.ErrUnauthorized) {
				t.Fatalf("expected unauthorized, got %v", err)
			}
		})
	}
}

func TestProcess_ConfigLookupError(t *testing.T) {
	repo := &fixedTenantRepo{
		tenant: &domain.Tenant{ID: "t1", IsActive: true},
		cfgErr: errors.New("config lookup failed"),
	}
	p, _ := newProcWithRepo(repo)
	body := []byte(`{"email":{"to":["a@b.c"],"template_id":"local-welcome-en"}}`)
	if _, err := p.Process(context.Background(), "key", "", body); err == nil {
		t.Fatal("expected config lookup error")
	}
}
