package engine_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"ngo-notification/internal/domain"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/provider"
)

type stubTenantRepo struct {
	configs    []domain.TenantProviderConfig
	configsErr error
	tenant     *domain.Tenant
	apiErr     error
}

func (r *stubTenantRepo) FindByAPIKey(context.Context, string) (*domain.Tenant, error) {
	return r.tenant, r.apiErr
}

func (r *stubTenantRepo) GetProviderConfigs(context.Context, string) ([]domain.TenantProviderConfig, error) {
	return r.configs, r.configsErr
}

type stubOutboxRepo struct {
	insertErr   error
	updateErr   error
	incErr      error
	inserted    []domain.Outbox
	updated     map[string]domain.OutboxStatus
	incremented map[string]time.Time
}

func (r *stubOutboxRepo) Insert(_ context.Context, outbox *domain.Outbox) error {
	if r.insertErr != nil {
		return r.insertErr
	}
	r.inserted = append(r.inserted, *outbox)
	return nil
}

func (r *stubOutboxRepo) FetchForRetry(context.Context, int, time.Time) ([]domain.Outbox, error) {
	return nil, nil
}

func (r *stubOutboxRepo) ClaimForRetry(context.Context, string, int, time.Time, time.Duration) ([]domain.Outbox, error) {
	return nil, nil
}

func (r *stubOutboxRepo) UpdateStatus(_ context.Context, id string, status domain.OutboxStatus, _ string) error {
	if r.updateErr != nil {
		return r.updateErr
	}
	if r.updated == nil {
		r.updated = make(map[string]domain.OutboxStatus)
	}
	r.updated[id] = status
	return nil
}

func (r *stubOutboxRepo) UpdateStatusClaimed(ctx context.Context, id, _ string, status domain.OutboxStatus, lastErr string) error {
	return r.UpdateStatus(ctx, id, status, lastErr)
}

func (r *stubOutboxRepo) IncrementRetry(_ context.Context, id string, next time.Time) error {
	if r.incErr != nil {
		return r.incErr
	}
	if r.incremented == nil {
		r.incremented = make(map[string]time.Time)
	}
	r.incremented[id] = next
	return nil
}

func (r *stubOutboxRepo) IncrementRetryClaimed(ctx context.Context, id, _ string, next time.Time, _ string) error {
	return r.IncrementRetry(ctx, id, next)
}

type stubEmailLogRepo struct {
	insertErr error
	inserts   []domain.EmailLog
}

func (r *stubEmailLogRepo) Insert(_ context.Context, log *domain.EmailLog) error {
	if r.insertErr != nil {
		return r.insertErr
	}
	r.inserts = append(r.inserts, *log)
	return nil
}

func (r *stubEmailLogRepo) UpdateStatus(context.Context, string, domain.EmailLogStatus, map[string]interface{}) error {
	return nil
}

func (r *stubEmailLogRepo) FindByMessageID(context.Context, string, string) (*domain.EmailLog, error) {
	return nil, nil
}

func stubConfig(providerName string, isDefault bool) domain.TenantProviderConfig {
	return domain.TenantProviderConfig{
		ID:        "cfg-" + providerName,
		TenantID:  "t1",
		Provider:  providerName,
		IsDefault: isDefault,
		Config:    domain.ProviderConfig{FromEmail: "noreply@test.com", FromName: "Test"},
	}
}

func stubEngine(tenantRepo *stubTenantRepo, outboxRepo *stubOutboxRepo, emailLogRepo *stubEmailLogRepo, providers map[string]provider.Provider) *engine.Engine {
	if outboxRepo == nil {
		outboxRepo = &stubOutboxRepo{}
	}
	if emailLogRepo == nil {
		emailLogRepo = &stubEmailLogRepo{}
	}
	if providers == nil {
		providers = map[string]provider.Provider{"mock": provider.NewMock()}
	}
	return engine.New(providers, tenantRepo, outboxRepo, emailLogRepo)
}

func TestSend_ConfigLookupError(t *testing.T) {
	eng := stubEngine(&stubTenantRepo{configsErr: errors.New("db down")}, nil, nil, nil)
	if _, err := eng.Send(context.Background(), &domain.Email{TenantID: "t1", To: []string{"a@b.c"}, Subject: "s"}); err == nil {
		t.Fatal("expected config lookup error")
	}
}

func TestSend_NoProviderConfigs(t *testing.T) {
	eng := stubEngine(&stubTenantRepo{}, nil, nil, nil)
	if _, err := eng.Send(context.Background(), &domain.Email{TenantID: "t1", To: []string{"a@b.c"}, Subject: "s"}); err == nil {
		t.Fatal("expected no provider config error")
	}
}

func TestSend_ExplicitProviderSelected(t *testing.T) {
	mock := provider.NewMock()
	other := provider.NewMock()
	tenantRepo := &stubTenantRepo{configs: []domain.TenantProviderConfig{
		stubConfig("smtp", true),
		stubConfig("mock", false),
	}}
	eng := stubEngine(tenantRepo, nil, nil, map[string]provider.Provider{
		"mock": mock,
		"smtp": other,
	})

	res, err := eng.Send(context.Background(), &domain.Email{
		TenantID: "t1", To: []string{"a@b.c"}, Subject: "s", Provider: "mock", CreatedAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Provider != "mock" || len(mock.Sent) != 1 || len(other.Sent) != 0 {
		t.Fatalf("explicit provider not used: res=%+v mock=%d other=%d", res, len(mock.Sent), len(other.Sent))
	}
}

func TestSend_ExplicitProviderMissing(t *testing.T) {
	eng := stubEngine(&stubTenantRepo{configs: []domain.TenantProviderConfig{stubConfig("mock", true)}}, nil, nil, nil)
	if _, err := eng.Send(context.Background(), &domain.Email{
		TenantID: "t1", To: []string{"a@b.c"}, Subject: "s", Provider: "sendgrid",
	}); err == nil {
		t.Fatal("expected missing explicit provider error")
	}
}

func TestSend_DefaultAndFirstProviderSelection(t *testing.T) {
	mock := provider.NewMock()
	tenantRepo := &stubTenantRepo{configs: []domain.TenantProviderConfig{stubConfig("mock", false)}}
	eng := stubEngine(tenantRepo, nil, nil, map[string]provider.Provider{"mock": mock})

	if _, err := eng.Send(context.Background(), &domain.Email{
		TenantID: "t1", To: []string{"a@b.c"}, Subject: "s",
	}); err != nil {
		t.Fatalf("Send fallback first: %v", err)
	}
	if len(mock.Sent) != 1 {
		t.Fatalf("expected provider call, got %d", len(mock.Sent))
	}
}

func TestSend_ProviderNotRegistered(t *testing.T) {
	eng := stubEngine(&stubTenantRepo{configs: []domain.TenantProviderConfig{stubConfig("unknown", true)}}, nil, nil, nil)
	if _, err := eng.Send(context.Background(), &domain.Email{TenantID: "t1", To: []string{"a@b.c"}, Subject: "s"}); err == nil {
		t.Fatal("expected provider not registered error")
	}
}

func TestSend_OutboxInsertError(t *testing.T) {
	outboxRepo := &stubOutboxRepo{insertErr: errors.New("insert failed")}
	eng := stubEngine(&stubTenantRepo{configs: []domain.TenantProviderConfig{stubConfig("mock", true)}}, outboxRepo, nil, nil)
	if _, err := eng.Send(context.Background(), &domain.Email{TenantID: "t1", To: []string{"a@b.c"}, Subject: "s"}); err == nil {
		t.Fatal("expected outbox insert error")
	}
}

func TestSend_ProviderFailureIncrementRetryError(t *testing.T) {
	mock := provider.NewMock()
	mock.ShouldFail = true
	outboxRepo := &stubOutboxRepo{incErr: errors.New("increment failed")}
	tenantRepo := &stubTenantRepo{configs: []domain.TenantProviderConfig{stubConfig("mock", true)}}
	eng := stubEngine(tenantRepo, outboxRepo, nil, map[string]provider.Provider{"mock": mock})

	if _, err := eng.Send(context.Background(), &domain.Email{TenantID: "t1", To: []string{"a@b.c"}, Subject: "s"}); err == nil {
		t.Fatal("expected provider failure")
	}
}

func TestSend_NonFatalUpdateErrors(t *testing.T) {
	outboxRepo := &stubOutboxRepo{updateErr: errors.New("update failed")}
	emailLogRepo := &stubEmailLogRepo{insertErr: errors.New("log failed")}
	tenantRepo := &stubTenantRepo{configs: []domain.TenantProviderConfig{stubConfig("mock", true)}}
	eng := stubEngine(tenantRepo, outboxRepo, emailLogRepo, nil)

	res, err := eng.Send(context.Background(), &domain.Email{TenantID: "t1", To: []string{"a@b.c"}, Subject: "s", CreatedAt: time.Now()})
	if err != nil {
		t.Fatalf("expected success despite non-fatal update errors: %v", err)
	}
	if res.MessageID == "" {
		t.Fatal("expected message id")
	}
}

func TestRetryOutbox_ConfigLookupError(t *testing.T) {
	eng := stubEngine(&stubTenantRepo{configsErr: errors.New("db down")}, nil, nil, nil)
	if err := eng.RetryOutbox(context.Background(), domain.Outbox{ID: "o1", TenantID: "t1"}); err == nil {
		t.Fatal("expected config lookup error")
	}
}

func TestRetryOutbox_ExplicitProviderSelected(t *testing.T) {
	mock := provider.NewMock()
	other := provider.NewMock()
	tenantRepo := &stubTenantRepo{configs: []domain.TenantProviderConfig{
		stubConfig("smtp", true),
		stubConfig("mock", false),
	}}
	outboxRepo := &stubOutboxRepo{}
	eng := stubEngine(tenantRepo, outboxRepo, nil, map[string]provider.Provider{"mock": mock, "smtp": other})

	outbox := domain.Outbox{
		ID:       "o1",
		TenantID: "t1",
		Email:    domain.Email{TenantID: "t1", To: []string{"a@b.c"}, Subject: "s", Provider: "mock"},
		Status:   domain.OutboxStatusRetrying,
	}
	if err := eng.RetryOutbox(context.Background(), outbox); err != nil {
		t.Fatalf("RetryOutbox: %v", err)
	}
	if len(mock.Sent) != 1 || len(other.Sent) != 0 {
		t.Fatalf("explicit provider not used: mock=%d other=%d", len(mock.Sent), len(other.Sent))
	}
}

func TestRetryOutbox_ExplicitProviderMissingFallsBackToFirst(t *testing.T) {
	mock := provider.NewMock()
	tenantRepo := &stubTenantRepo{configs: []domain.TenantProviderConfig{stubConfig("mock", false)}}
	eng := stubEngine(tenantRepo, &stubOutboxRepo{}, nil, map[string]provider.Provider{"mock": mock})

	outbox := domain.Outbox{
		ID:       "o1",
		TenantID: "t1",
		Email:    domain.Email{TenantID: "t1", To: []string{"a@b.c"}, Subject: "s", Provider: "missing"},
		Status:   domain.OutboxStatusRetrying,
	}
	if err := eng.RetryOutbox(context.Background(), outbox); err != nil {
		t.Fatalf("RetryOutbox fallback: %v", err)
	}
	if len(mock.Sent) != 1 {
		t.Fatalf("expected backend fallback call, got %d", len(mock.Sent))
	}
}

func TestRetryOutbox_NoProviderConfigs(t *testing.T) {
	eng := stubEngine(&stubTenantRepo{}, nil, nil, nil)
	if err := eng.RetryOutbox(context.Background(), domain.Outbox{ID: "o1", TenantID: "t1"}); err == nil {
		t.Fatal("expected no provider config error")
	}
}

func TestRetryOutbox_ProviderNotRegistered(t *testing.T) {
	tenantRepo := &stubTenantRepo{configs: []domain.TenantProviderConfig{stubConfig("unknown", true)}}
	eng := stubEngine(tenantRepo, nil, nil, map[string]provider.Provider{})
	if err := eng.RetryOutbox(context.Background(), domain.Outbox{ID: "o1", TenantID: "t1"}); err == nil {
		t.Fatal("expected provider not registered error")
	}
}

func TestRetryOutbox_FailureNonMaxRetry(t *testing.T) {
	mock := provider.NewMock()
	mock.ShouldFail = true
	outboxRepo := &stubOutboxRepo{}
	tenantRepo := &stubTenantRepo{configs: []domain.TenantProviderConfig{stubConfig("mock", true)}}
	eng := stubEngine(tenantRepo, outboxRepo, nil, map[string]provider.Provider{"mock": mock})

	outbox := domain.Outbox{
		ID:         "o1",
		TenantID:   "t1",
		Email:      domain.Email{TenantID: "t1", To: []string{"a@b.c"}, Subject: "s"},
		Status:     domain.OutboxStatusRetrying,
		RetryCount: 0,
		MaxRetries: 3,
	}
	if err := eng.RetryOutbox(context.Background(), outbox); err == nil {
		t.Fatal("expected retry failure")
	}
	if _, ok := outboxRepo.incremented["o1"]; !ok {
		t.Fatal("expected IncrementRetry call")
	}
}

func TestRetryOutbox_FailureMaxRetriesUpdateStatusError(t *testing.T) {
	mock := provider.NewMock()
	mock.ShouldFail = true
	outboxRepo := &stubOutboxRepo{updateErr: errors.New("update failed")}
	tenantRepo := &stubTenantRepo{configs: []domain.TenantProviderConfig{stubConfig("mock", true)}}
	eng := stubEngine(tenantRepo, outboxRepo, nil, map[string]provider.Provider{"mock": mock})

	outbox := domain.Outbox{
		ID:         "o1",
		TenantID:   "t1",
		Email:      domain.Email{TenantID: "t1", To: []string{"a@b.c"}, Subject: "s"},
		Status:     domain.OutboxStatusRetrying,
		RetryCount: 2,
		MaxRetries: 3,
	}
	if err := eng.RetryOutbox(context.Background(), outbox); err == nil {
		t.Fatal("expected max retries error")
	}
}

func TestRetryOutbox_FailureIncrementRetryError(t *testing.T) {
	mock := provider.NewMock()
	mock.ShouldFail = true
	outboxRepo := &stubOutboxRepo{incErr: errors.New("increment failed")}
	tenantRepo := &stubTenantRepo{configs: []domain.TenantProviderConfig{stubConfig("mock", true)}}
	eng := stubEngine(tenantRepo, outboxRepo, nil, map[string]provider.Provider{"mock": mock})

	outbox := domain.Outbox{
		ID:         "o1",
		TenantID:   "t1",
		Email:      domain.Email{TenantID: "t1", To: []string{"a@b.c"}, Subject: "s"},
		Status:     domain.OutboxStatusRetrying,
		RetryCount: 0,
		MaxRetries: 3,
	}
	if err := eng.RetryOutbox(context.Background(), outbox); err == nil {
		t.Fatal("expected retry failure")
	}
}

func TestRetryOutbox_NonFatalUpdateErrors(t *testing.T) {
	outboxRepo := &stubOutboxRepo{updateErr: errors.New("update failed")}
	emailLogRepo := &stubEmailLogRepo{insertErr: errors.New("log failed")}
	tenantRepo := &stubTenantRepo{configs: []domain.TenantProviderConfig{stubConfig("mock", true)}}
	eng := stubEngine(tenantRepo, outboxRepo, emailLogRepo, nil)

	outbox := domain.Outbox{
		ID:       "o1",
		TenantID: "t1",
		Email:    domain.Email{TenantID: "t1", To: []string{"a@b.c"}, Subject: "s"},
		Status:   domain.OutboxStatusRetrying,
	}
	if err := eng.RetryOutbox(context.Background(), outbox); err != nil {
		t.Fatalf("expected success despite non-fatal update errors: %v", err)
	}
}
