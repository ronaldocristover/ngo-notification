package mysql_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"ngo-notification/internal/domain"
	mysqlrepo "ngo-notification/internal/repository/mysql"
	"ngo-notification/internal/testutil/mysqltest"
)

func TestEmailLogRepo_InsertFindUpdate(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewEmailLogRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	messageID := "msg-" + uuid.NewString()

	elog := &domain.EmailLog{
		ID:        uuid.NewString(),
		TenantID:  tenant.ID,
		MessageID: messageID,
		ToEmail:   "user@test.com",
		Status:    domain.EmailLogAccepted,
		RawEvent:  map[string]interface{}{"event": "accepted", "attempt": float64(1)},
		CreatedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
	if err := repo.Insert(context.Background(), elog); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	got, err := repo.FindByMessageID(context.Background(), tenant.ID, messageID)
	if err != nil {
		t.Fatalf("FindByMessageID: %v", err)
	}
	if got.ID != elog.ID || got.TenantID != tenant.ID || got.ToEmail != "user@test.com" {
		t.Fatalf("unexpected email log: %+v", got)
	}
	if got.Status != domain.EmailLogAccepted {
		t.Fatalf("status: got %s", got.Status)
	}
	if got.RawEvent["event"] != "accepted" || got.RawEvent["attempt"] != float64(1) {
		t.Fatalf("unexpected raw event: %+v", got.RawEvent)
	}
	if !got.CreatedAt.Equal(elog.CreatedAt) || got.UpdatedAt.IsZero() {
		t.Fatalf("timestamps: created=%v updated=%v", got.CreatedAt, got.UpdatedAt)
	}

	updateEvent := map[string]interface{}{"event": "delivered", "sg_event_id": messageID}
	if err := repo.UpdateStatus(context.Background(), messageID, domain.EmailLogDelivered, updateEvent); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}

	got, err = repo.FindByMessageID(context.Background(), tenant.ID, messageID)
	if err != nil {
		t.Fatalf("FindByMessageID after update: %v", err)
	}
	if got.Status != domain.EmailLogDelivered {
		t.Fatalf("status after update: got %s", got.Status)
	}
	if got.RawEvent["event"] != "delivered" || got.RawEvent["sg_event_id"] != messageID {
		t.Fatalf("unexpected updated raw event: %+v", got.RawEvent)
	}
}

func TestEmailLogRepo_FindByMessageID_NotFound(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewEmailLogRepo(db)

	_, err := repo.FindByMessageID(context.Background(), uuid.NewString(), "missing-"+uuid.NewString())
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows, got %v", err)
	}
}

func TestEmailLogRepo_MessageIDCaseSensitive(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewEmailLogRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	messageID := "CaseMsg-" + uuid.NewString()

	if err := repo.Insert(context.Background(), &domain.EmailLog{
		ID:        uuid.NewString(),
		TenantID:  tenant.ID,
		MessageID: messageID,
		ToEmail:   "user@test.com",
		Status:    domain.EmailLogAccepted,
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	if _, err := repo.FindByMessageID(context.Background(), tenant.ID, messageID); err != nil {
		t.Fatalf("FindByMessageID exact: %v", err)
	}
	if _, err := repo.FindByMessageID(context.Background(), tenant.ID, strings.ToLower(messageID)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected case-sensitive message_id lookup, got %v", err)
	}
}

func TestEmailLogRepo_InsertNullRawEvent(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewEmailLogRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	messageID := "msg-null-" + uuid.NewString()

	if err := repo.Insert(context.Background(), &domain.EmailLog{
		ID:        uuid.NewString(),
		TenantID:  tenant.ID,
		MessageID: messageID,
		ToEmail:   "user@test.com",
		Status:    domain.EmailLogAccepted,
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("Insert: %v", err)
	}

	got, err := repo.FindByMessageID(context.Background(), tenant.ID, messageID)
	if err != nil {
		t.Fatalf("FindByMessageID: %v", err)
	}
	if got.RawEvent != nil {
		t.Fatalf("expected nil raw event, got %+v", got.RawEvent)
	}
}

func TestEmailLogRepo_MultipleRecipients(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewEmailLogRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	messageID := "msg-multi-" + uuid.NewString()

	for _, to := range []string{"a@test.com", "b@test.com"} {
		if err := repo.Insert(context.Background(), &domain.EmailLog{
			ID:        uuid.NewString(),
			TenantID:  tenant.ID,
			MessageID: messageID,
			ToEmail:   to,
			Status:    domain.EmailLogAccepted,
			CreatedAt: time.Now(),
		}); err != nil {
			t.Fatalf("Insert %s: %v", to, err)
		}
	}

	var count int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM email_logs WHERE tenant_id = ? AND message_id = ?`, tenant.ID, messageID,
	).Scan(&count); err != nil {
		t.Fatalf("count email logs: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 email logs, got %d", count)
	}
}
