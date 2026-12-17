package intake

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"ngo-notification/internal/domain"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/provider"
	mysqlrepo "ngo-notification/internal/repository/mysql"
	"ngo-notification/internal/testutil/mysqltest"
	"ngo-notification/pkg/errs"
)

type intakeIntegrationEnv struct {
	proc       *Processor
	mock       *provider.MockProvider
	db         *sql.DB
	tenant     domain.Tenant
	outboxRepo *mysqlrepo.OutboxRepo
}

func newIntakeIntegrationEnv(t *testing.T) *intakeIntegrationEnv {
	t.Helper()
	db := mysqltest.Open(t)
	tenant := mysqltest.CreateTenant(t, db, true)
	mysqltest.CreateProvider(
		t, db, tenant.ID, "mock",
		`{"from_email":"noreply@test.com","from_name":"Test"}`, nil, true,
	)
	mock := provider.NewMock()
	tenantRepo := mysqlrepo.NewTenantRepo(db, nil)
	outboxRepo := mysqlrepo.NewOutboxRepo(db)
	emailLogRepo := mysqlrepo.NewEmailLogRepo(db)
	eng := engine.New(
		map[string]provider.Provider{"mock": mock},
		tenantRepo, outboxRepo, emailLogRepo,
	)
	proc := &Processor{
		Engine:          eng,
		TenantRepo:      tenantRepo,
		IdempotencyRepo: mysqlrepo.NewIdempotencyRepo(db),
		IdempotencyTTL:  time.Minute,
	}
	return &intakeIntegrationEnv{
		proc: proc, mock: mock, db: db, tenant: tenant, outboxRepo: outboxRepo,
	}
}

const intakeTestBody = `{"email":{"to":["ana@test.com"],"template_id":"local-welcome-en","variables":{"first_name":"Ana"}}}`

func TestIntegration_EnqueueIdempotency(t *testing.T) {
	env := newIntakeIntegrationEnv(t)
	ctx := context.Background()

	first, err := env.proc.Enqueue(ctx, env.tenant.APIKey, "nats-key-1", []byte(intakeTestBody))
	if err != nil {
		t.Fatalf("first Enqueue: %v", err)
	}
	second, err := env.proc.Enqueue(ctx, env.tenant.APIKey, "nats-key-1", []byte(intakeTestBody))
	if err != nil {
		t.Fatalf("second Enqueue: %v", err)
	}
	if first.OutboxID == "" || second.OutboxID != first.OutboxID || second.InboxID != first.InboxID {
		t.Fatalf("unexpected results: first=%+v second=%+v", first, second)
	}
	if first.Duplicate || !second.Duplicate {
		t.Fatalf("duplicate flags: first=%v second=%v", first.Duplicate, second.Duplicate)
	}
	if len(env.mock.Sent) != 0 {
		t.Fatalf("enqueue must not call provider, got %d", len(env.mock.Sent))
	}
	var count int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM outbox WHERE tenant_id = ?`, env.tenant.ID).Scan(&count); err != nil {
		t.Fatalf("count outbox: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 outbox row, got %d", count)
	}

	diffBody := `{"email":{"to":["other@test.com"],"template_id":"local-welcome-en","variables":{"first_name":"Bo"}}}`
	if _, err := env.proc.Enqueue(ctx, env.tenant.APIKey, "nats-key-1", []byte(diffBody)); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
}

func TestIntegration_ProcessIdempotency(t *testing.T) {
	env := newIntakeIntegrationEnv(t)
	ctx := context.Background()

	first, err := env.proc.Process(ctx, env.tenant.APIKey, "http-key-1", []byte(intakeTestBody))
	if err != nil {
		t.Fatalf("first Process: %v", err)
	}
	second, err := env.proc.Process(ctx, env.tenant.APIKey, "http-key-1", []byte(intakeTestBody))
	if err != nil {
		t.Fatalf("second Process: %v", err)
	}
	if first.InboxID != second.InboxID || first.Provider != second.Provider {
		t.Fatalf("unexpected results: first=%+v second=%+v", first, second)
	}
	if !second.Duplicate {
		t.Fatal("expected second result to be duplicate")
	}
	if len(env.mock.Sent) != 1 {
		t.Fatalf("expected 1 provider call, got %d", len(env.mock.Sent))
	}
}

func TestIntegration_ProcessProviderFailureIdempotent(t *testing.T) {
	env := newIntakeIntegrationEnv(t)
	env.mock.ShouldFail = true
	ctx := context.Background()

	if _, err := env.proc.Process(ctx, env.tenant.APIKey, "fail-key-1", []byte(intakeTestBody)); err == nil {
		t.Fatal("expected provider failure")
	}
	sentAfterFirst := len(env.mock.Sent)
	if _, err := env.proc.Process(ctx, env.tenant.APIKey, "fail-key-1", []byte(intakeTestBody)); err == nil {
		t.Fatal("expected stored failure on duplicate")
	}
	if len(env.mock.Sent) != sentAfterFirst {
		t.Fatalf("duplicate request called provider again: %d -> %d", sentAfterFirst, len(env.mock.Sent))
	}
	var count int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM outbox WHERE tenant_id = ?`, env.tenant.ID).Scan(&count); err != nil {
		t.Fatalf("count outbox: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 outbox row, got %d", count)
	}
}

func TestIntegration_ProcessWithoutIdempotencyKey(t *testing.T) {
	env := newIntakeIntegrationEnv(t)
	ctx := context.Background()
	if _, err := env.proc.Process(ctx, env.tenant.APIKey, "", []byte(intakeTestBody)); err != nil {
		t.Fatalf("first Process: %v", err)
	}
	if _, err := env.proc.Process(ctx, env.tenant.APIKey, "", []byte(intakeTestBody)); err != nil {
		t.Fatalf("second Process: %v", err)
	}
	if len(env.mock.Sent) != 2 {
		t.Fatalf("expected 2 provider calls without idempotency key, got %d", len(env.mock.Sent))
	}
}
