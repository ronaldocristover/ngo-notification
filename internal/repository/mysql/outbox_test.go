package mysql_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"ngo-notification/internal/domain"
	mysqlrepo "ngo-notification/internal/repository/mysql"
	"ngo-notification/internal/testutil/mysqltest"
)

func TestOutboxRepo_InsertFetchRoundTrip(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewOutboxRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)

	id := uuid.NewString()
	createdAt := time.Now().UTC().Truncate(time.Microsecond).Add(-24 * time.Hour)
	nextRetry := createdAt.Add(-time.Minute)
	outbox := &domain.Outbox{
		ID:         id,
		TenantID:   tenant.ID,
		Email:      testOutboxEmail(tenant.ID),
		Status:     domain.OutboxStatusPending,
		MaxRetries: 3,
		CreatedAt:  createdAt,
	}

	if err := repo.Insert(context.Background(), outbox); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if err := repo.IncrementRetry(context.Background(), id, nextRetry); err != nil {
		t.Fatalf("IncrementRetry: %v", err)
	}

	got, err := repo.FetchForRetry(context.Background(), 10, createdAt)
	if err != nil {
		t.Fatalf("FetchForRetry: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 outbox, got %d", len(got))
	}
	ob := got[0]
	if ob.ID != id || ob.TenantID != tenant.ID || ob.Status != domain.OutboxStatusRetrying {
		t.Fatalf("unexpected outbox: %+v", ob)
	}
	if ob.RetryCount != 1 || ob.MaxRetries != 3 {
		t.Fatalf("unexpected retry fields: %+v", ob)
	}
	if ob.NextRetryAt == nil || !ob.NextRetryAt.Equal(nextRetry) {
		t.Fatalf("next_retry_at: got %v want %v", ob.NextRetryAt, nextRetry)
	}
	if ob.LastError != "" {
		t.Fatalf("expected empty last_error, got %q", ob.LastError)
	}
	if len(ob.Email.To) != 1 || ob.Email.To[0] != "user@test.com" {
		t.Fatalf("unexpected email payload: %+v", ob.Email)
	}
	if ob.Email.Cc[0] != "cc@test.com" || ob.Email.Bcc[0] != "bcc@test.com" {
		t.Fatalf("unexpected email cc/bcc: %+v", ob.Email)
	}
	if ob.Email.TemplateData["first_name"] != "Ada" {
		t.Fatalf("unexpected template data: %+v", ob.Email.TemplateData)
	}
}

func TestOutboxRepo_FetchForRetry_FiltersAndOrders(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewOutboxRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	now := time.Now().UTC().Truncate(time.Microsecond).Add(-24 * time.Hour)

	insert := func() string {
		id := uuid.NewString()
		if err := repo.Insert(context.Background(), &domain.Outbox{
			ID:         id,
			TenantID:   tenant.ID,
			Email:      testOutboxEmail(tenant.ID),
			Status:     domain.OutboxStatusPending,
			MaxRetries: 3,
			CreatedAt:  now,
		}); err != nil {
			t.Fatalf("Insert: %v", err)
		}
		return id
	}

	a := insert()
	if err := repo.IncrementRetry(context.Background(), a, now.Add(-2*time.Minute)); err != nil {
		t.Fatalf("IncrementRetry a: %v", err)
	}
	b := insert()
	if err := repo.IncrementRetry(context.Background(), b, now.Add(-1*time.Minute)); err != nil {
		t.Fatalf("IncrementRetry b: %v", err)
	}
	c := insert()
	if err := repo.IncrementRetry(context.Background(), c, now.Add(time.Hour)); err != nil {
		t.Fatalf("IncrementRetry c: %v", err)
	}
	d := insert()
	if err := repo.UpdateStatus(context.Background(), d, domain.OutboxStatusSent, ""); err != nil {
		t.Fatalf("UpdateStatus d: %v", err)
	}
	_ = insert()

	got, err := repo.FetchForRetry(context.Background(), 10, now)
	if err != nil {
		t.Fatalf("FetchForRetry: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 due outboxes, got %d", len(got))
	}
	if got[0].ID != a || got[1].ID != b {
		t.Fatalf("expected order [%s %s], got [%s %s]", a, b, got[0].ID, got[1].ID)
	}

	limited, err := repo.FetchForRetry(context.Background(), 1, now)
	if err != nil {
		t.Fatalf("FetchForRetry limit: %v", err)
	}
	if len(limited) != 1 || limited[0].ID != a {
		t.Fatalf("expected only %s, got %+v", a, limited)
	}
}

func TestOutboxRepo_IncrementRetryAndUpdateStatus(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewOutboxRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	id := uuid.NewString()
	nextRetry := time.Now().UTC().Truncate(time.Microsecond).Add(30 * time.Second)

	if err := repo.Insert(context.Background(), &domain.Outbox{
		ID:         id,
		TenantID:   tenant.ID,
		Email:      testOutboxEmail(tenant.ID),
		Status:     domain.OutboxStatusPending,
		MaxRetries: 3,
		CreatedAt:  time.Now(),
	}); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if err := repo.IncrementRetry(context.Background(), id, nextRetry); err != nil {
		t.Fatalf("IncrementRetry: %v", err)
	}

	var status string
	var retryCount int
	var next sql.NullTime
	if err := db.QueryRow(
		`SELECT status, retry_count, next_retry_at FROM outbox WHERE id = ?`, id,
	).Scan(&status, &retryCount, &next); err != nil {
		t.Fatalf("query outbox: %v", err)
	}
	if status != string(domain.OutboxStatusRetrying) || retryCount != 1 || !next.Valid || !next.Time.Equal(nextRetry) {
		t.Fatalf("unexpected retry state: status=%s retry=%d next=%v", status, retryCount, next)
	}

	if err := repo.UpdateStatus(context.Background(), id, domain.OutboxStatusFailed, "smtp down"); err != nil {
		t.Fatalf("UpdateStatus failed: %v", err)
	}
	var lastErr string
	if err := db.QueryRow(
		`SELECT status, last_error FROM outbox WHERE id = ?`, id,
	).Scan(&status, &lastErr); err != nil {
		t.Fatalf("query failed outbox: %v", err)
	}
	if status != string(domain.OutboxStatusFailed) || lastErr != "smtp down" {
		t.Fatalf("unexpected failed state: status=%s last_error=%q", status, lastErr)
	}

	if err := repo.UpdateStatus(context.Background(), id, domain.OutboxStatusSent, ""); err != nil {
		t.Fatalf("UpdateStatus sent: %v", err)
	}
	if err := db.QueryRow(
		`SELECT status, last_error FROM outbox WHERE id = ?`, id,
	).Scan(&status, &lastErr); err != nil {
		t.Fatalf("query sent outbox: %v", err)
	}
	if status != string(domain.OutboxStatusSent) || lastErr != "" {
		t.Fatalf("unexpected sent state: status=%s last_error=%q", status, lastErr)
	}
}

func testOutboxEmail(tenantID string) domain.Email {
	return domain.Email{
		TenantID:     tenantID,
		To:           []string{"user@test.com"},
		Cc:           []string{"cc@test.com"},
		Bcc:          []string{"bcc@test.com"},
		Subject:      "Hello",
		PlainBody:    "plain",
		HTMLBody:     "<p>html</p>",
		TemplateID:   "local-welcome-en",
		TemplateData: map[string]interface{}{"first_name": "Ada"},
		Provider:     "mock",
		CreatedAt:    time.Now().UTC(),
	}
}
