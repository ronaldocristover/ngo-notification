package mysql_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"ngo-notification/internal/domain"
	mysqlrepo "ngo-notification/internal/repository/mysql"
	"ngo-notification/internal/testutil/mysqltest"
)

func TestSchema_TenantProviderCascade(t *testing.T) {
	db := mysqltest.Open(t)
	tenant := mysqltest.CreateTenant(t, db, true)
	mysqltest.CreateProvider(t, db, tenant.ID, "smtp", `{"host":"mailhog"}`, nil, true)

	if _, err := db.Exec(`DELETE FROM tenants WHERE id = ?`, tenant.ID); err != nil {
		t.Fatalf("delete tenant: %v", err)
	}

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tenant_providers WHERE tenant_id = ?`, tenant.ID).Scan(&count); err != nil {
		t.Fatalf("count providers: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected provider cascade delete, got %d rows", count)
	}
}

func TestSchema_OutboxTenantRestrict(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewOutboxRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	outbox := &domain.Outbox{
		ID:         uuid.NewString(),
		TenantID:   tenant.ID,
		Email:      testOutboxEmail(tenant.ID),
		Status:     domain.OutboxStatusPending,
		MaxRetries: 3,
		CreatedAt:  time.Now(),
	}
	if err := repo.Insert(context.Background(), outbox); err != nil {
		t.Fatalf("Insert outbox: %v", err)
	}

	if _, err := db.Exec(`DELETE FROM tenants WHERE id = ?`, tenant.ID); err == nil {
		t.Fatal("expected delete tenant to fail while outbox rows exist")
	}
}

func TestSchema_UniqueAPIKey(t *testing.T) {
	db := mysqltest.Open(t)
	tenant := mysqltest.CreateTenant(t, db, true)

	_, err := db.Exec(
		`INSERT INTO tenant_api_keys (id, tenant_id, key_hash, label) VALUES (?, ?, ?, ?)`,
		uuid.NewString(), tenant.ID, mysqltest.HashAPIKey(tenant.APIKey), "dup",
	)
	if err == nil {
		t.Fatal("expected duplicate key_hash to be rejected")
	}
}

func TestSchema_InvalidJSONRejected(t *testing.T) {
	db := mysqltest.Open(t)
	tenant := mysqltest.CreateTenant(t, db, true)

	_, err := db.Exec(
		`INSERT INTO tenant_providers (id, tenant_id, provider_name, config)
		 VALUES (?, ?, ?, ?)`,
		uuid.NewString(), tenant.ID, "smtp", "not-json",
	)
	if err == nil {
		t.Fatal("expected invalid JSON to be rejected")
	}
}

func TestSchema_TimezoneUTC(t *testing.T) {
	db := mysqltest.Open(t)
	tenant := mysqltest.CreateTenant(t, db, true)
	id := uuid.NewString()
	want := time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.FixedZone("WIB", 7*3600))

	if _, err := db.Exec(
		`INSERT INTO outbox (id, tenant_id, email_payload, status, next_retry_at)
		 VALUES (?, ?, JSON_OBJECT(), 'retrying', ?)`,
		id, tenant.ID, want,
	); err != nil {
		t.Fatalf("insert outbox: %v", err)
	}

	var got time.Time
	if err := db.QueryRow(`SELECT next_retry_at FROM outbox WHERE id = ?`, id).Scan(&got); err != nil {
		t.Fatalf("select next_retry_at: %v", err)
	}
	if !got.Equal(want) {
		t.Fatalf("time mismatch: got %v want %v", got, want)
	}
	if got.Location() != time.UTC {
		t.Fatalf("expected UTC location, got %v", got.Location())
	}
}

func TestSchema_BooleanRoundTrip(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewTenantRepo(db, nil)

	active := mysqltest.CreateTenant(t, db, true)
	inactive := mysqltest.CreateTenant(t, db, false)

	gotActive, err := repo.FindByAPIKey(context.Background(), active.APIKey)
	if err != nil {
		t.Fatalf("find active: %v", err)
	}
	if !gotActive.IsActive {
		t.Fatal("expected active tenant true")
	}
	gotInactive, err := repo.FindByAPIKey(context.Background(), inactive.APIKey)
	if err != nil {
		t.Fatalf("find inactive: %v", err)
	}
	if gotInactive.IsActive {
		t.Fatal("expected inactive tenant false")
	}
}

func TestSchema_APIKeyCaseSensitive(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewTenantRepo(db, nil)

	id := uuid.NewString()
	apiKey := "MixedCase-" + uuid.NewString()
	hash := mysqltest.HashAPIKey(apiKey)
	if _, err := db.Exec(
		`INSERT INTO tenants (id, name, api_key, is_active) VALUES (?, ?, ?, 1)`,
		id, "Case Test", hash,
	); err != nil {
		t.Fatalf("insert tenant: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO tenant_api_keys (id, tenant_id, key_hash, label) VALUES (?, ?, ?, ?)`,
		uuid.NewString(), id, hash, "case-test",
	); err != nil {
		t.Fatalf("insert api key: %v", err)
	}
	t.Cleanup(func() {
		mysqltest.DeleteTenant(t, db, id)
	})

	if _, err := repo.FindByAPIKey(context.Background(), apiKey); err != nil {
		t.Fatalf("find exact key: %v", err)
	}
	if _, err := repo.FindByAPIKey(context.Background(), strings.ToLower(apiKey)); err == nil {
		t.Fatal("expected API key lookup to be case-sensitive")
	}
}
