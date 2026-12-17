package mysql_test

import (
	"context"
	"database/sql"
	"sync"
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

func TestOutboxRepo_ClaimForRetry_LeaseAndOwnership(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewOutboxRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	id := uuid.NewString()
	now := time.Now().UTC().Truncate(time.Microsecond)

	if err := repo.Insert(context.Background(), &domain.Outbox{
		ID: id, TenantID: tenant.ID, Email: testOutboxEmail(tenant.ID),
		Status: domain.OutboxStatusPending, MaxRetries: 3, CreatedAt: now,
	}); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	claimed, err := repo.ClaimForRetry(context.Background(), "worker-a", 10, now, time.Minute)
	if err != nil {
		t.Fatalf("ClaimForRetry: %v", err)
	}
	if len(claimed) != 1 || claimed[0].ID != id || claimed[0].LockedBy != "worker-a" || claimed[0].LockedUntil == nil {
		t.Fatalf("unexpected claim: %+v", claimed)
	}

	blocked, err := repo.ClaimForRetry(context.Background(), "worker-b", 10, now.Add(30*time.Second), time.Minute)
	if err != nil {
		t.Fatalf("ClaimForRetry blocked: %v", err)
	}
	if len(blocked) != 0 {
		t.Fatalf("expected row locked by worker-a, got %+v", blocked)
	}

	reclaimed, err := repo.ClaimForRetry(context.Background(), "worker-b", 10, now.Add(2*time.Minute), time.Minute)
	if err != nil {
		t.Fatalf("ClaimForRetry after lease: %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0].ID != id || reclaimed[0].LockedBy != "worker-b" {
		t.Fatalf("unexpected reclaimed row: %+v", reclaimed)
	}

	if err := repo.UpdateStatusClaimed(context.Background(), id, "worker-a", domain.OutboxStatusSent, ""); err == nil {
		t.Fatal("expected stale worker update to fail")
	}
	if err := repo.UpdateStatusClaimed(context.Background(), id, "worker-b", domain.OutboxStatusSent, ""); err != nil {
		t.Fatalf("claimed update: %v", err)
	}

	var status string
	var lockedBy sql.NullString
	var lockedUntil sql.NullTime
	if err := db.QueryRow(
		`SELECT status, locked_by, locked_until FROM outbox WHERE id = ?`, id,
	).Scan(&status, &lockedBy, &lockedUntil); err != nil {
		t.Fatalf("query outbox: %v", err)
	}
	if status != string(domain.OutboxStatusSent) || lockedBy.Valid || lockedUntil.Valid {
		t.Fatalf("lock not cleared: status=%s lockedBy=%v lockedUntil=%v", status, lockedBy, lockedUntil)
	}
}

func TestOutboxRepo_ClaimForRetry_FiltersAndClaimedRetry(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewOutboxRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	now := time.Now().UTC().Truncate(time.Microsecond)

	insert := func(status domain.OutboxStatus) string {
		id := uuid.NewString()
		if err := repo.Insert(context.Background(), &domain.Outbox{
			ID: id, TenantID: tenant.ID, Email: testOutboxEmail(tenant.ID),
			Status: status, MaxRetries: 3, CreatedAt: now,
		}); err != nil {
			t.Fatalf("Insert: %v", err)
		}
		return id
	}

	pendingID := insert(domain.OutboxStatusPending)
	dueID := insert(domain.OutboxStatusPending)
	if err := repo.IncrementRetry(context.Background(), dueID, now.Add(-time.Minute)); err != nil {
		t.Fatalf("IncrementRetry due: %v", err)
	}
	futureID := insert(domain.OutboxStatusPending)
	if err := repo.IncrementRetry(context.Background(), futureID, now.Add(time.Hour)); err != nil {
		t.Fatalf("IncrementRetry future: %v", err)
	}
	sentID := insert(domain.OutboxStatusSent)
	failedID := insert(domain.OutboxStatusFailed)

	claimed, err := repo.ClaimForRetry(context.Background(), "worker-filter", 10, now, time.Minute)
	if err != nil {
		t.Fatalf("ClaimForRetry: %v", err)
	}
	if len(claimed) != 2 {
		t.Fatalf("expected pending + due retrying, got %d: %+v", len(claimed), claimed)
	}
	got := map[string]bool{}
	for _, ob := range claimed {
		got[ob.ID] = true
	}
	if !got[pendingID] || !got[dueID] {
		t.Fatalf("expected %s and %s, got %v", pendingID, dueID, got)
	}
	for _, id := range []string{futureID, sentID, failedID} {
		if got[id] {
			t.Fatalf("row %s should not be claimed", id)
		}
	}

	nextAt := now.Add(time.Minute)
	if err := repo.IncrementRetryClaimed(context.Background(), pendingID, "worker-filter", nextAt, "provider down"); err != nil {
		t.Fatalf("IncrementRetryClaimed: %v", err)
	}
	var status, lastErr string
	var retryCount int
	var lockedBy sql.NullString
	if err := db.QueryRow(
		`SELECT status, retry_count, last_error, locked_by FROM outbox WHERE id = ?`, pendingID,
	).Scan(&status, &retryCount, &lastErr, &lockedBy); err != nil {
		t.Fatalf("query retried outbox: %v", err)
	}
	if status != string(domain.OutboxStatusRetrying) || retryCount != 1 || lastErr != "provider down" || lockedBy.Valid {
		t.Fatalf("unexpected retried state: status=%s retry=%d lastErr=%q lockedBy=%v", status, retryCount, lastErr, lockedBy)
	}
}

func TestOutboxRepo_ClaimForRetry_Concurrent(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewOutboxRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	now := time.Now().UTC().Truncate(time.Microsecond)

	for i := 0; i < 10; i++ {
		if err := repo.Insert(context.Background(), &domain.Outbox{
			ID: uuid.NewString(), TenantID: tenant.ID, Email: testOutboxEmail(tenant.ID),
			Status: domain.OutboxStatusPending, MaxRetries: 3, CreatedAt: now,
		}); err != nil {
			t.Fatalf("Insert: %v", err)
		}
	}

	var mu sync.Mutex
	claimedIDs := map[string]int{}
	var wg sync.WaitGroup
	for _, worker := range []string{"worker-1", "worker-2"} {
		wg.Add(1)
		go func(worker string) {
			defer wg.Done()
			items, err := repo.ClaimForRetry(context.Background(), worker, 10, now, time.Minute)
			if err != nil {
				t.Errorf("ClaimForRetry: %v", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, ob := range items {
				claimedIDs[ob.ID]++
			}
		}(worker)
	}
	wg.Wait()

	if len(claimedIDs) != 10 {
		t.Fatalf("expected 10 claimed rows, got %d", len(claimedIDs))
	}
	for id, count := range claimedIDs {
		if count != 1 {
			t.Fatalf("row %s claimed %d times", id, count)
		}
	}
}
