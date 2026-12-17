package mysql_test

import (
	"context"
	"testing"

	"ngo-notification/internal/crypto"
	mysqlrepo "ngo-notification/internal/repository/mysql"
	"ngo-notification/internal/testutil/mysqltest"
)

func TestConnect_InvalidDSN(t *testing.T) {
	db, err := mysqlrepo.Connect("not-a-valid-dsn")
	if err == nil {
		_ = db.Close()
		t.Fatal("expected error for invalid DSN")
	}
}

func TestTenantRepo_FindByAPIKey(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewTenantRepo(db, nil)
	tenant := mysqltest.CreateTenant(t, db, true)

	got, err := repo.FindByAPIKey(context.Background(), tenant.APIKey)
	if err != nil {
		t.Fatalf("FindByAPIKey: %v", err)
	}
	if got.ID != tenant.ID || got.Name != tenant.Name || got.APIKey != tenant.APIKey {
		t.Fatalf("unexpected tenant: %+v", got)
	}
	if !got.IsActive {
		t.Fatal("expected active tenant")
	}
	if got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
		t.Fatalf("expected timestamps, got created=%v updated=%v", got.CreatedAt, got.UpdatedAt)
	}
}

func TestTenantRepo_FindByAPIKey_Inactive(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewTenantRepo(db, nil)
	tenant := mysqltest.CreateTenant(t, db, false)

	got, err := repo.FindByAPIKey(context.Background(), tenant.APIKey)
	if err != nil {
		t.Fatalf("FindByAPIKey: %v", err)
	}
	if got.IsActive {
		t.Fatal("expected inactive tenant")
	}
}

func TestTenantRepo_FindByAPIKey_NotFound(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewTenantRepo(db, nil)

	if _, err := repo.FindByAPIKey(context.Background(), "missing-key"); err == nil {
		t.Fatal("expected error for unknown API key")
	}
}

func TestTenantRepo_GetProviderConfigs_Plaintext(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewTenantRepo(db, nil)
	tenant := mysqltest.CreateTenant(t, db, true)
	config := `{"api_key":"SG.test","from_email":"noreply@test.com","from_name":"Test","host":"mailhog","port":"1025"}`
	mysqltest.CreateProvider(t, db, tenant.ID, "sendgrid", config, nil, true)

	configs, err := repo.GetProviderConfigs(context.Background(), tenant.ID)
	if err != nil {
		t.Fatalf("GetProviderConfigs: %v", err)
	}
	if len(configs) != 1 {
		t.Fatalf("expected 1 config, got %d", len(configs))
	}
	got := configs[0]
	if got.Provider != "sendgrid" || !got.IsDefault {
		t.Fatalf("unexpected config: %+v", got)
	}
	if got.Config.APIKey != "SG.test" || got.Config.FromEmail != "noreply@test.com" || got.Config.Host != "mailhog" {
		t.Fatalf("unexpected provider config: %+v", got.Config)
	}
}

func TestTenantRepo_GetProviderConfigs_Encrypted(t *testing.T) {
	db := mysqltest.Open(t)
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	tenant := mysqltest.CreateTenant(t, db, true)
	plaintext := `{"api_key":"SG.secret","from_email":"enc@test.com","from_name":"Enc"}`
	encrypted, err := crypto.Encrypt([]byte(plaintext), key)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	mysqltest.CreateProvider(t, db, tenant.ID, "sendgrid", `{}`, encrypted, true)

	repo := mysqlrepo.NewTenantRepo(db, key)
	configs, err := repo.GetProviderConfigs(context.Background(), tenant.ID)
	if err != nil {
		t.Fatalf("GetProviderConfigs: %v", err)
	}
	if len(configs) != 1 {
		t.Fatalf("expected 1 config, got %d", len(configs))
	}
	if configs[0].Config.APIKey != "SG.secret" || configs[0].Config.FromEmail != "enc@test.com" {
		t.Fatalf("unexpected decrypted config: %+v", configs[0].Config)
	}
}

func TestTenantRepo_GetProviderConfigs_WrongKey(t *testing.T) {
	db := mysqltest.Open(t)
	key := make([]byte, 32)
	key[0] = 1
	wrongKey := make([]byte, 32)
	wrongKey[0] = 2
	tenant := mysqltest.CreateTenant(t, db, true)
	encrypted, err := crypto.Encrypt([]byte(`{"api_key":"SG.secret"}`), key)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	mysqltest.CreateProvider(t, db, tenant.ID, "sendgrid", `{}`, encrypted, true)

	repo := mysqlrepo.NewTenantRepo(db, wrongKey)
	if _, err := repo.GetProviderConfigs(context.Background(), tenant.ID); err == nil {
		t.Fatal("expected decryption error for wrong key")
	}
}

func TestTenantRepo_GetProviderConfigs_NoKeyFallsBackToPlaintext(t *testing.T) {
	db := mysqltest.Open(t)
	key := make([]byte, 32)
	tenant := mysqltest.CreateTenant(t, db, true)
	encrypted, err := crypto.Encrypt([]byte(`{"api_key":"SG.encrypted"}`), key)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	mysqltest.CreateProvider(t, db, tenant.ID, "sendgrid", `{"api_key":"SG.plain"}`, encrypted, true)

	repo := mysqlrepo.NewTenantRepo(db, nil)
	configs, err := repo.GetProviderConfigs(context.Background(), tenant.ID)
	if err != nil {
		t.Fatalf("GetProviderConfigs: %v", err)
	}
	if len(configs) != 1 || configs[0].Config.APIKey != "SG.plain" {
		t.Fatalf("expected plaintext fallback, got %+v", configs)
	}
}

func TestTenantRepo_GetProviderConfigs_Multiple(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewTenantRepo(db, nil)
	tenant := mysqltest.CreateTenant(t, db, true)
	mysqltest.CreateProvider(t, db, tenant.ID, "smtp", `{"host":"mailhog","port":"1025"}`, nil, true)
	mysqltest.CreateProvider(t, db, tenant.ID, "sendgrid", `{"api_key":"SG.x"}`, nil, false)

	configs, err := repo.GetProviderConfigs(context.Background(), tenant.ID)
	if err != nil {
		t.Fatalf("GetProviderConfigs: %v", err)
	}
	if len(configs) != 2 {
		t.Fatalf("expected 2 configs, got %d", len(configs))
	}

	byName := make(map[string]bool, len(configs))
	for _, cfg := range configs {
		byName[cfg.Provider] = cfg.IsDefault
	}
	if !byName["smtp"] {
		t.Fatal("expected smtp to be default")
	}
	if _, ok := byName["sendgrid"]; !ok || byName["sendgrid"] {
		t.Fatal("expected sendgrid to exist and not be default")
	}
}

func TestTenantRepo_GetProviderConfigs_None(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewTenantRepo(db, nil)
	tenant := mysqltest.CreateTenant(t, db, true)

	configs, err := repo.GetProviderConfigs(context.Background(), tenant.ID)
	if err != nil {
		t.Fatalf("GetProviderConfigs: %v", err)
	}
	if len(configs) != 0 {
		t.Fatalf("expected no configs, got %d", len(configs))
	}
}

func TestTenantRepo_FindByAPIKey_RevokedAndExpired(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewTenantRepo(db, nil)

	revoked := mysqltest.CreateTenant(t, db, true)
	if _, err := db.Exec(
		`UPDATE tenant_api_keys SET revoked_at = UTC_TIMESTAMP(6) WHERE tenant_id = ? AND key_hash = ?`,
		revoked.ID, crypto.HashAPIKey(revoked.APIKey),
	); err != nil {
		t.Fatalf("revoke key: %v", err)
	}
	if _, err := repo.FindByAPIKey(context.Background(), revoked.APIKey); err == nil {
		t.Fatal("expected revoked API key to be rejected")
	}

	expired := mysqltest.CreateTenant(t, db, true)
	if _, err := db.Exec(
		`UPDATE tenant_api_keys SET expires_at = DATE_SUB(UTC_TIMESTAMP(6), INTERVAL 1 MINUTE)
		 WHERE tenant_id = ? AND key_hash = ?`,
		expired.ID, crypto.HashAPIKey(expired.APIKey),
	); err != nil {
		t.Fatalf("expire key: %v", err)
	}
	if _, err := repo.FindByAPIKey(context.Background(), expired.APIKey); err == nil {
		t.Fatal("expected expired API key to be rejected")
	}
}
