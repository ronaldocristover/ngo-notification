package engine_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"ngo-notification/internal/domain"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/provider"
	mysqlrepo "ngo-notification/internal/repository/mysql"
	"ngo-notification/internal/testutil/mysqltest"
)

type integrationEnv struct {
	db           *sql.DB
	eng          *engine.Engine
	mock         *provider.MockProvider
	tenant       domain.Tenant
	outboxRepo   *mysqlrepo.OutboxRepo
	emailLogRepo *mysqlrepo.EmailLogRepo
}

func newIntegrationEnv(t *testing.T) *integrationEnv {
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

	return &integrationEnv{
		db:           db,
		eng:          eng,
		mock:         mock,
		tenant:       tenant,
		outboxRepo:   outboxRepo,
		emailLogRepo: emailLogRepo,
	}
}

func TestIntegration_EngineSendSuccess(t *testing.T) {
	env := newIntegrationEnv(t)
	email := &domain.Email{
		TenantID:  env.tenant.ID,
		To:        []string{"a@test.com", "b@test.com"},
		Cc:        []string{"cc@test.com"},
		Subject:   "Hello",
		HTMLBody:  "<p>Hi</p>",
		CreatedAt: time.Now(),
	}

	result, err := env.eng.Send(context.Background(), email)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if result.Provider != "mock" || result.MessageID != "mock_msg_id" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if len(env.mock.Sent) != 1 {
		t.Fatalf("expected 1 provider call, got %d", len(env.mock.Sent))
	}

	var status string
	if err := env.db.QueryRow(
		`SELECT status FROM outbox WHERE tenant_id = ?`, env.tenant.ID,
	).Scan(&status); err != nil {
		t.Fatalf("query outbox: %v", err)
	}
	if status != string(domain.OutboxStatusSent) {
		t.Fatalf("expected outbox sent, got %s", status)
	}

	var logs int
	if err := env.db.QueryRow(
		`SELECT COUNT(*) FROM email_logs WHERE tenant_id = ? AND status = 'accepted'`, env.tenant.ID,
	).Scan(&logs); err != nil {
		t.Fatalf("count email logs: %v", err)
	}
	if logs != 2 {
		t.Fatalf("expected 2 email logs, got %d", logs)
	}
}

func TestIntegration_EngineSendFailureAndRetry(t *testing.T) {
	env := newIntegrationEnv(t)
	env.mock.ShouldFail = true

	email := &domain.Email{
		TenantID:  env.tenant.ID,
		To:        []string{"user@test.com"},
		Subject:   "Retry me",
		CreatedAt: time.Now(),
	}
	if _, err := env.eng.Send(context.Background(), email); err == nil {
		t.Fatal("expected provider failure")
	}

	var status string
	var retryCount int
	var next sql.NullTime
	if err := env.db.QueryRow(
		`SELECT status, retry_count, next_retry_at FROM outbox WHERE tenant_id = ?`,
		env.tenant.ID,
	).Scan(&status, &retryCount, &next); err != nil {
		t.Fatalf("query outbox: %v", err)
	}
	if status != string(domain.OutboxStatusRetrying) || retryCount != 1 || !next.Valid {
		t.Fatalf("unexpected retry state: status=%s retry=%d next=%v", status, retryCount, next)
	}

	due, err := env.outboxRepo.FetchForRetry(context.Background(), 1000, time.Now().Add(2*time.Minute))
	if err != nil {
		t.Fatalf("FetchForRetry: %v", err)
	}
	var target *domain.Outbox
	for i := range due {
		if due[i].TenantID == env.tenant.ID {
			target = &due[i]
			break
		}
	}
	if target == nil {
		t.Fatalf("expected due outbox for tenant %s, got %d rows", env.tenant.ID, len(due))
	}

	env.mock.ShouldFail = false
	if err := env.eng.RetryOutbox(context.Background(), *target); err != nil {
		t.Fatalf("RetryOutbox: %v", err)
	}
	if len(env.mock.Sent) != 2 {
		t.Fatalf("expected 2 provider calls total, got %d", len(env.mock.Sent))
	}

	if err := env.db.QueryRow(
		`SELECT status FROM outbox WHERE id = ?`, target.ID,
	).Scan(&status); err != nil {
		t.Fatalf("query outbox after retry: %v", err)
	}
	if status != string(domain.OutboxStatusSent) {
		t.Fatalf("expected sent after retry, got %s", status)
	}

	var logs int
	if err := env.db.QueryRow(
		`SELECT COUNT(*) FROM email_logs WHERE tenant_id = ?`, env.tenant.ID,
	).Scan(&logs); err != nil {
		t.Fatalf("count email logs: %v", err)
	}
	if logs != 1 {
		t.Fatalf("expected 1 email log after retry, got %d", logs)
	}
}

func TestIntegration_EngineRetryMaxRetries(t *testing.T) {
	env := newIntegrationEnv(t)
	env.mock.ShouldFail = true

	outbox := domain.Outbox{
		ID:         uuid.NewString(),
		TenantID:   env.tenant.ID,
		Email:      domain.Email{TenantID: env.tenant.ID, To: []string{"user@test.com"}, Subject: "Final"},
		Status:     domain.OutboxStatusRetrying,
		RetryCount: 2,
		MaxRetries: 3,
		CreatedAt:  time.Now(),
	}
	if err := env.outboxRepo.Insert(context.Background(), &outbox); err != nil {
		t.Fatalf("Insert outbox: %v", err)
	}

	err := env.eng.RetryOutbox(context.Background(), outbox)
	if err == nil || !strings.Contains(err.Error(), "max retries reached") {
		t.Fatalf("expected max retries error, got %v", err)
	}

	var status, lastErr string
	if err := env.db.QueryRow(
		`SELECT status, COALESCE(last_error, '') FROM outbox WHERE id = ?`, outbox.ID,
	).Scan(&status, &lastErr); err != nil {
		t.Fatalf("query outbox: %v", err)
	}
	if status != string(domain.OutboxStatusFailed) {
		t.Fatalf("expected failed status, got %s", status)
	}
	if !strings.Contains(lastErr, "forced failure") {
		t.Fatalf("expected last_error to contain provider error, got %q", lastErr)
	}
}
