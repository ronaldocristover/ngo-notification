package engine_test

import (
    "context"
    "sync"
    "testing"
    "time"

    "ngo-notification/internal/domain"
    "ngo-notification/internal/engine"
    "ngo-notification/internal/provider"
)

func TestEngine_Send_Success(t *testing.T) {
    mockProv := provider.NewMock()
    providers := map[string]provider.Provider{"mock": mockProv}
    repos := newMemoryRepos()

    eng := engine.New(providers, repos.tenant, repos.outbox, repos.emailLog)

    email := &domain.Email{
        TenantID:  "tenant-1",
        To:        []string{"user@test.com"},
        Subject:   "Hello",
        HTMLBody:  "<h1>Hi</h1>",
        CreatedAt: time.Now(),
    }

    result, err := eng.Send(context.Background(), email)
    if err != nil {
        t.Fatal(err)
    }

    if result.Provider != "mock" {
        t.Errorf("expected mock provider, got %s", result.Provider)
    }
    if len(mockProv.Sent) != 1 {
        t.Fatalf("expected 1 send, got %d", len(mockProv.Sent))
    }
    if mockProv.Sent[0].Email.Subject != "Hello" {
        t.Errorf("expected subject Hello, got %s", mockProv.Sent[0].Email.Subject)
    }
}

func TestEngine_Send_ProviderFailure(t *testing.T) {
    mockProv := provider.NewMock()
    mockProv.ShouldFail = true
    providers := map[string]provider.Provider{"mock": mockProv}
    repos := newMemoryRepos()

    eng := engine.New(providers, repos.tenant, repos.outbox, repos.emailLog)

    email := &domain.Email{
        TenantID:  "tenant-1",
        To:        []string{"user@test.com"},
        Subject:   "Fail",
        CreatedAt: time.Now(),
    }

    _, err := eng.Send(context.Background(), email)
    if err == nil {
        t.Fatal("expected error from provider")
    }
}

func TestEngine_Send_MultiRecipient(t *testing.T) {
    mockProv := provider.NewMock()
    providers := map[string]provider.Provider{"mock": mockProv}
    repos := newMemoryRepos()

    eng := engine.New(providers, repos.tenant, repos.outbox, repos.emailLog)

    email := &domain.Email{
        TenantID:  "tenant-1",
        To:        []string{"a@test.com", "b@test.com"},
        Cc:        []string{"cc@test.com"},
        Bcc:       []string{"bcc@test.com"},
        Subject:   "Multi",
        CreatedAt: time.Now(),
    }

    _, err := eng.Send(context.Background(), email)
    if err != nil {
        t.Fatal(err)
    }

    if len(mockProv.Sent) != 1 {
        t.Fatalf("expected 1 send call, got %d", len(mockProv.Sent))
    }
}

func TestEngine_Send_NoProviderConfig(t *testing.T) {
    providers := map[string]provider.Provider{"mock": provider.NewMock()}
    repos := newMemoryRepos()
    repos.tenant.configs = nil

    eng := engine.New(providers, repos.tenant, repos.outbox, repos.emailLog)

    email := &domain.Email{
        TenantID: "no-config-tenant",
        To:       []string{"user@test.com"},
        Subject:  "No config",
    }

    _, err := eng.Send(context.Background(), email)
    if err == nil {
        t.Fatal("expected error for missing provider config")
    }
}

func TestEngine_RetryOutbox_Success(t *testing.T) {
    mockProv := provider.NewMock()
    providers := map[string]provider.Provider{"mock": mockProv}
    repos := newMemoryRepos()

    eng := engine.New(providers, repos.tenant, repos.outbox, repos.emailLog)

    outbox := domain.Outbox{
        ID:        "outbox-1",
        TenantID:  "tenant-1",
        Email:     domain.Email{To: []string{"user@test.com"}, Subject: "Retry"},
        Status:    domain.OutboxStatusRetrying,
        RetryCount: 1,
        MaxRetries: 3,
    }

    err := eng.RetryOutbox(context.Background(), outbox)
    if err != nil {
        t.Fatal(err)
    }
}

func TestEngine_RetryOutbox_MaxRetries(t *testing.T) {
    mockProv := provider.NewMock()
    mockProv.ShouldFail = true
    providers := map[string]provider.Provider{"mock": mockProv}
    repos := newMemoryRepos()

    eng := engine.New(providers, repos.tenant, repos.outbox, repos.emailLog)

    outbox := domain.Outbox{
        ID:        "outbox-2",
        TenantID:  "tenant-1",
        Email:     domain.Email{To: []string{"user@test.com"}, Subject: "Fail"},
        Status:    domain.OutboxStatusRetrying,
        RetryCount: 2,
        MaxRetries: 3,
    }

    err := eng.RetryOutbox(context.Background(), outbox)
    if err == nil {
        t.Fatal("expected max retries error")
    }
}

// ── In-memory repository implementations ──

type memoryRepos struct {
    tenant   *memTenantRepo
    outbox   *memOutboxRepo
    emailLog *memEmailLogRepo
}

func newMemoryRepos() *memoryRepos {
    return &memoryRepos{
        tenant:   newMemTenantRepo(),
        outbox:   newMemOutboxRepo(),
        emailLog: newMemEmailLogRepo(),
    }
}

type memTenantRepo struct {
    mu      sync.Mutex
    configs []domain.TenantProviderConfig
}

func newMemTenantRepo() *memTenantRepo {
    return &memTenantRepo{
        configs: []domain.TenantProviderConfig{
            {
                ID:        "cfg-1",
                TenantID:  "tenant-1",
                Provider:  "mock",
                IsDefault: true,
                Config: domain.ProviderConfig{
                    FromEmail: "noreply@test.com",
                    FromName:  "Test",
                },
            },
        },
    }
}

func (r *memTenantRepo) FindByAPIKey(ctx context.Context, apiKey string) (*domain.Tenant, error) {
    return &domain.Tenant{ID: "tenant-1", Name: "Test", IsActive: true}, nil
}

func (r *memTenantRepo) GetProviderConfigs(ctx context.Context, tenantID string) ([]domain.TenantProviderConfig, error) {
    r.mu.Lock()
    defer r.mu.Unlock()
    return r.configs, nil
}

type memOutboxRepo struct {
    mu      sync.Mutex
    records []domain.Outbox
}

func newMemOutboxRepo() *memOutboxRepo {
    return &memOutboxRepo{}
}

func (r *memOutboxRepo) Insert(ctx context.Context, outbox *domain.Outbox) error {
    r.mu.Lock()
    defer r.mu.Unlock()
    r.records = append(r.records, *outbox)
    return nil
}

func (r *memOutboxRepo) FetchForRetry(ctx context.Context, limit int, now time.Time) ([]domain.Outbox, error) {
    return nil, nil
}

func (r *memOutboxRepo) ClaimForRetry(ctx context.Context, workerID string, limit int, now time.Time, lease time.Duration) ([]domain.Outbox, error) {
    return nil, nil
}

func (r *memOutboxRepo) UpdateStatus(ctx context.Context, id string, status domain.OutboxStatus, lastErr string) error {
    return nil
}

func (r *memOutboxRepo) UpdateStatusClaimed(ctx context.Context, id, workerID string, status domain.OutboxStatus, lastErr string) error {
    return nil
}

func (r *memOutboxRepo) IncrementRetry(ctx context.Context, id string, nextRetryAt time.Time) error {
    return nil
}

func (r *memOutboxRepo) IncrementRetryClaimed(ctx context.Context, id, workerID string, nextRetryAt time.Time, lastErr string) error {
    return nil
}

type memEmailLogRepo struct {
    mu      sync.Mutex
    records []domain.EmailLog
}

func newMemEmailLogRepo() *memEmailLogRepo {
    return &memEmailLogRepo{}
}

func (r *memEmailLogRepo) Insert(ctx context.Context, elog *domain.EmailLog) error {
    r.mu.Lock()
    defer r.mu.Unlock()
    r.records = append(r.records, *elog)
    return nil
}

func (r *memEmailLogRepo) UpdateStatus(ctx context.Context, messageID string, status domain.EmailLogStatus, rawEvent map[string]interface{}) error {
    return nil
}

func (r *memEmailLogRepo) FindByMessageID(ctx context.Context, tenantID, messageID string) (*domain.EmailLog, error) {
    return &domain.EmailLog{MessageID: messageID, Status: domain.EmailLogDelivered}, nil
}
