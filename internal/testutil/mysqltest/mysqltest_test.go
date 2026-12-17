package mysqltest

import (
	"strings"
	"testing"
)

func TestWithTestParams(t *testing.T) {
	base := "user:pass@tcp(localhost:3306)/db"
	got := withTestParams(base)
	for _, want := range []string{
		"parseTime=true",
		"loc=UTC",
		"timeTruncate=1us",
		"tinyInt1IsBool=true",
		"multiStatements=true",
		"time_zone=%27%2B00%3A00%27",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("withTestParams missing %q: %s", want, got)
		}
	}
	if strings.Count(got, "?") != 1 || strings.Count(got, "&") == 0 {
		t.Fatalf("unexpected DSN shape: %s", got)
	}

	existing := "user:pass@tcp(localhost:3306)/db?parseTime=true&loc=Local"
	gotExisting := withTestParams(existing)
	if strings.Count(gotExisting, "parseTime=") != 1 || strings.Count(gotExisting, "loc=") != 1 {
		t.Fatalf("existing params duplicated: %s", gotExisting)
	}
}

func TestHelperTenantProviderLifecycle(t *testing.T) {
	db := Open(t)

	tenant := CreateTenant(t, db, true)
	var active bool
	if err := db.QueryRow(`SELECT is_active FROM tenants WHERE id = ?`, tenant.ID).Scan(&active); err != nil {
		t.Fatalf("query tenant: %v", err)
	}
	if !active {
		t.Fatal("expected active tenant")
	}

	providerID := CreateProvider(t, db, tenant.ID, "smtp", `{"host":"mailhog"}`, []byte("cipher"), true)
	var providerName string
	var isDefault bool
	var encrypted []byte
	if err := db.QueryRow(
		`SELECT provider_name, is_default, config_encrypted FROM tenant_providers WHERE id = ?`, providerID,
	).Scan(&providerName, &isDefault, &encrypted); err != nil {
		t.Fatalf("query provider: %v", err)
	}
	if providerName != "smtp" || !isDefault || string(encrypted) != "cipher" {
		t.Fatalf("unexpected provider row: name=%s default=%v encrypted=%q", providerName, isDefault, encrypted)
	}

	DeleteTenant(t, db, tenant.ID)
	var tenants, providers int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tenants WHERE id = ?`, tenant.ID).Scan(&tenants); err != nil {
		t.Fatalf("count tenants: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM tenant_providers WHERE tenant_id = ?`, tenant.ID).Scan(&providers); err != nil {
		t.Fatalf("count providers: %v", err)
	}
	if tenants != 0 || providers != 0 {
		t.Fatalf("cleanup failed: tenants=%d providers=%d", tenants, providers)
	}
}

func TestApplySchemaAlwaysIdempotent(t *testing.T) {
	db := Open(t)
	ApplySchemaAlways(t, db)
	ApplySchemaAlways(t, db)

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tenant_api_keys WHERE tenant_id = '11000000-0000-0000-0000-000000000001'`).Scan(&count); err != nil {
		t.Fatalf("count seed api key: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected one seed api key, got %d", count)
	}
}

func TestOpen_ReturnsUsableDB(t *testing.T) {
	db := Open(t)
	if err := db.Ping(); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if db.Stats().MaxOpenConnections != 20 {
		t.Fatalf("unexpected pool max open: %d", db.Stats().MaxOpenConnections)
	}
	var one int
	if err := db.QueryRow(`SELECT 1`).Scan(&one); err != nil {
		t.Fatalf("select 1: %v", err)
	}
}
