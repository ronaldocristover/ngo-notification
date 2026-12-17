package worker

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"ngo-notification/internal/domain"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/provider"
)

type fakeTenantRepo struct {
	configs []domain.TenantProviderConfig
	err     error
}

func (r *fakeTenantRepo) FindByAPIKey(context.Context, string) (*domain.Tenant, error) {
	return &domain.Tenant{ID: "t1", Name: "Test", IsActive: true}, nil
}

func (r *fakeTenantRepo) GetProviderConfigs(context.Context, string) ([]domain.TenantProviderConfig, error) {
	return r.configs, r.err
}

type fakeOutboxRepo struct {
	mu          sync.Mutex
	items       []domain.Outbox
	fetchErr    error
	fetchCalls  int
	lastLimit   int
	updated     map[string]domain.OutboxStatus
	incremented map[string]time.Time
	fetched     chan struct{}
}

func newFakeOutboxRepo() *fakeOutboxRepo {
	return &fakeOutboxRepo{
		updated:     make(map[string]domain.OutboxStatus),
		incremented: make(map[string]time.Time),
	}
}

func (r *fakeOutboxRepo) Insert(context.Context, *domain.Outbox) error { return nil }

func (r *fakeOutboxRepo) FetchForRetry(_ context.Context, limit int, _ time.Time) ([]domain.Outbox, error) {
	r.mu.Lock()
	r.fetchCalls++
	r.lastLimit = limit
	items := append([]domain.Outbox(nil), r.items...)
	err := r.fetchErr
	fetched := r.fetched
	r.mu.Unlock()

	if fetched != nil {
		select {
		case fetched <- struct{}{}:
		default:
		}
	}
	return items, err
}

func (r *fakeOutboxRepo) UpdateStatus(_ context.Context, id string, status domain.OutboxStatus, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updated[id] = status
	return nil
}

func (r *fakeOutboxRepo) UpdateStatusClaimed(ctx context.Context, id, _ string, status domain.OutboxStatus, lastErr string) error {
	return r.UpdateStatus(ctx, id, status, lastErr)
}

func (r *fakeOutboxRepo) IncrementRetry(_ context.Context, id string, next time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.incremented[id] = next
	return nil
}

func (r *fakeOutboxRepo) IncrementRetryClaimed(ctx context.Context, id, _ string, next time.Time, _ string) error {
	return r.IncrementRetry(ctx, id, next)
}

func (r *fakeOutboxRepo) ClaimForRetry(ctx context.Context, workerID string, limit int, now time.Time, _ time.Duration) ([]domain.Outbox, error) {
	items, err := r.FetchForRetry(ctx, limit, now)
	for i := range items {
		items[i].LockedBy = workerID
	}
	return items, err
}

func (r *fakeOutboxRepo) calls() (int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fetchCalls, r.lastLimit
}

func (r *fakeOutboxRepo) status(id string) (domain.OutboxStatus, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	status, ok := r.updated[id]
	return status, ok
}

func (r *fakeOutboxRepo) incrementCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.incremented)
}

type fakeEmailLogRepo struct {
	mu      sync.Mutex
	inserts []domain.EmailLog
}

func (r *fakeEmailLogRepo) Insert(_ context.Context, log *domain.EmailLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inserts = append(r.inserts, *log)
	return nil
}

func (r *fakeEmailLogRepo) UpdateStatus(context.Context, string, domain.EmailLogStatus, map[string]interface{}) error {
	return nil
}

func (r *fakeEmailLogRepo) FindByMessageID(context.Context, string, string) (*domain.EmailLog, error) {
	return nil, errors.New("not implemented")
}

func (r *fakeEmailLogRepo) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.inserts)
}

func newTestWorker(t *testing.T, mock *provider.MockProvider, outboxRepo *fakeOutboxRepo, tenantRepo *fakeTenantRepo, emailLogRepo *fakeEmailLogRepo) *Worker {
	t.Helper()
	if tenantRepo == nil {
		tenantRepo = &fakeTenantRepo{
			configs: []domain.TenantProviderConfig{{
				ID:        "cfg-1",
				TenantID:  "t1",
				Provider:  "mock",
				IsDefault: true,
				Config:    domain.ProviderConfig{FromEmail: "noreply@test.com", FromName: "Test"},
			}},
		}
	}
	if mock == nil {
		mock = provider.NewMock()
	}
	if outboxRepo == nil {
		outboxRepo = newFakeOutboxRepo()
	}
	if emailLogRepo == nil {
		emailLogRepo = &fakeEmailLogRepo{}
	}
	eng := engine.New(
		map[string]provider.Provider{"mock": mock},
		tenantRepo, outboxRepo, emailLogRepo,
	)
	return New(eng, outboxRepo)
}

func testOutbox(retryCount, maxRetries int) domain.Outbox {
	return domain.Outbox{
		ID:         "ob-1",
		TenantID:   "t1",
		Email:      domain.Email{TenantID: "t1", To: []string{"user@test.com"}, Subject: "Retry"},
		Status:     domain.OutboxStatusRetrying,
		RetryCount: retryCount,
		MaxRetries: maxRetries,
	}
}

func TestNew_DefaultsAndOptions(t *testing.T) {
	w := New(nil, nil)
	if w.interval != 15*time.Second {
		t.Fatalf("default interval: got %v", w.interval)
	}
	if w.batchSize != 50 {
		t.Fatalf("default batch size: got %d", w.batchSize)
	}

	custom := New(nil, nil, WithInterval(time.Second), WithBatchSize(7))
	if custom.interval != time.Second || custom.batchSize != 7 {
		t.Fatalf("options not applied: interval=%v batch=%d", custom.interval, custom.batchSize)
	}
}

func TestProcessBatch_Empty(t *testing.T) {
	outboxRepo := newFakeOutboxRepo()
	w := newTestWorker(t, nil, outboxRepo, nil, nil)

	w.processBatch(context.Background())
	calls, _ := outboxRepo.calls()
	if calls != 1 {
		t.Fatalf("expected 1 fetch call, got %d", calls)
	}
}

func TestProcessBatch_FetchError(t *testing.T) {
	outboxRepo := newFakeOutboxRepo()
	outboxRepo.fetchErr = errors.New("db down")
	w := newTestWorker(t, nil, outboxRepo, nil, nil)

	w.processBatch(context.Background())
	calls, _ := outboxRepo.calls()
	if calls != 1 {
		t.Fatalf("expected 1 fetch call, got %d", calls)
	}
}

func TestProcessBatch_Success(t *testing.T) {
	mock := provider.NewMock()
	outboxRepo := newFakeOutboxRepo()
	outboxRepo.items = []domain.Outbox{testOutbox(0, 3)}
	emailLogRepo := &fakeEmailLogRepo{}
	w := newTestWorker(t, mock, outboxRepo, nil, emailLogRepo)

	w.processBatch(context.Background())

	if len(mock.Sent) != 1 {
		t.Fatalf("expected 1 provider call, got %d", len(mock.Sent))
	}
	status, ok := outboxRepo.status("ob-1")
	if !ok || status != domain.OutboxStatusSent {
		t.Fatalf("expected outbox sent, got %q (set=%v)", status, ok)
	}
	if emailLogRepo.count() != 1 {
		t.Fatalf("expected 1 email log, got %d", emailLogRepo.count())
	}
	if outboxRepo.incrementCount() != 0 {
		t.Fatalf("unexpected retry increment")
	}
}

func TestProcessBatch_ProviderFailure(t *testing.T) {
	mock := provider.NewMock()
	mock.ShouldFail = true
	outboxRepo := newFakeOutboxRepo()
	outboxRepo.items = []domain.Outbox{testOutbox(0, 3)}
	emailLogRepo := &fakeEmailLogRepo{}
	w := newTestWorker(t, mock, outboxRepo, nil, emailLogRepo)

	w.processBatch(context.Background())

	if outboxRepo.incrementCount() != 1 {
		t.Fatalf("expected retry increment, got %d", outboxRepo.incrementCount())
	}
	if _, ok := outboxRepo.status("ob-1"); ok {
		t.Fatal("expected no status update on retryable failure")
	}
	if emailLogRepo.count() != 0 {
		t.Fatalf("expected no email logs, got %d", emailLogRepo.count())
	}
}

func TestProcessBatch_MaxRetriesReached(t *testing.T) {
	mock := provider.NewMock()
	mock.ShouldFail = true
	outboxRepo := newFakeOutboxRepo()
	outboxRepo.items = []domain.Outbox{testOutbox(2, 3)}
	w := newTestWorker(t, mock, outboxRepo, nil, nil)

	w.processBatch(context.Background())

	status, ok := outboxRepo.status("ob-1")
	if !ok || status != domain.OutboxStatusFailed {
		t.Fatalf("expected outbox failed, got %q (set=%v)", status, ok)
	}
	if outboxRepo.incrementCount() != 0 {
		t.Fatal("unexpected retry increment after max retries")
	}
}

func TestProcessBatch_TenantConfigError(t *testing.T) {
	outboxRepo := newFakeOutboxRepo()
	outboxRepo.items = []domain.Outbox{testOutbox(0, 3)}
	tenantRepo := &fakeTenantRepo{err: errors.New("no configs")}
	w := newTestWorker(t, nil, outboxRepo, tenantRepo, nil)

	w.processBatch(context.Background())

	if _, ok := outboxRepo.status("ob-1"); ok {
		t.Fatal("expected no status update when provider config lookup fails")
	}
}

func TestWorker_StartStopsOnCancel(t *testing.T) {
	outboxRepo := newFakeOutboxRepo()
	outboxRepo.fetched = make(chan struct{}, 1)
	w := newTestWorker(t, nil, outboxRepo, nil, nil)
	w.interval = 5 * time.Millisecond
	w.batchSize = 2

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		w.Start(ctx)
		close(done)
	}()

	select {
	case <-outboxRepo.fetched:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not process batch")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop on context cancellation")
	}

	_, limit := outboxRepo.calls()
	if limit != 2 {
		t.Fatalf("expected batch size 2, got %d", limit)
	}
}
