package mysql_test

import (
	"testing"

	"ngo-notification/internal/testutil/mysqltest"
)

func TestMigration_Idempotent(t *testing.T) {
	db := mysqltest.Open(t)
	mysqltest.ApplySchemaAlways(t, db)
	mysqltest.ApplySchemaAlways(t, db)

	var tenants int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tenants WHERE api_key = 'dev-notify-key'`).Scan(&tenants); err != nil {
		t.Fatalf("count seed tenants: %v", err)
	}
	if tenants != 1 {
		t.Fatalf("expected 1 seed tenant, got %d", tenants)
	}

	var providers int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM tenant_providers WHERE tenant_id = '11000000-0000-0000-0000-000000000001'`,
	).Scan(&providers); err != nil {
		t.Fatalf("count seed providers: %v", err)
	}
	if providers != 1 {
		t.Fatalf("expected 1 seed provider, got %d", providers)
	}
}
