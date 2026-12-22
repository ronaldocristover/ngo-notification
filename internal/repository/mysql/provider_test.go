package mysql_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"ngo-notification/internal/crypto"
	"ngo-notification/internal/domain"
	"ngo-notification/internal/repository"
	mysqlrepo "ngo-notification/internal/repository/mysql"
	"ngo-notification/internal/testutil/mysqltest"
)

func providerRepoKey(seed byte) []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = seed + byte(i)
	}
	return key
}

func TestNotificationProviderRepoUpsertEncryptsPreservesKeyAndIsolates(t *testing.T) {
	db := mysqltest.Open(t)
	key := providerRepoKey(1)
	tenant := mysqltest.CreateTenant(t, db, true)
	repo := mysqlrepo.NewTenantRepo(db, key)
	ctx := context.Background()

	mysqltest.CreateProvider(
		t, db, tenant.ID, "mock",
		`{"api_key":"mock-secret-9999","from_email":"mock@example.org","from_name":"Mock"}`,
		nil, true,
	)

	if _, err := repo.UpsertProviderConfig(ctx, tenant.ID, "sendgrid", domain.ProviderConfigInput{
		FromEmail: "alerts@example.org",
		FromName:  "NGO",
	}); !errors.Is(err, repository.ErrProviderAPIKeyRequired) {
		t.Fatalf("expected ErrProviderAPIKeyRequired, got %v", err)
	}
	var count int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM tenant_providers WHERE tenant_id = ? AND provider_name = 'sendgrid'`,
		tenant.ID,
	).Scan(&count); err != nil {
		t.Fatalf("count sendgrid before create: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected no sendgrid row after missing-key rejection, got %d", count)
	}

	noKeyRepo := mysqlrepo.NewTenantRepo(db, nil)
	if _, err := noKeyRepo.UpsertProviderConfig(ctx, tenant.ID, "sendgrid", domain.ProviderConfigInput{
		APIKey:    "SG.no-key-secret",
		FromEmail: "alerts@example.org",
		FromName:  "NGO",
	}); !errors.Is(err, repository.ErrEncryptionKeyUnavailable) {
		t.Fatalf("expected ErrEncryptionKeyUnavailable, got %v", err)
	}
	if _, err := repo.GetProviderConfig(ctx, tenant.ID, "sendgrid"); !errors.Is(err, repository.ErrProviderConfigNotFound) {
		t.Fatalf("expected no persisted sendgrid row after no-key failure, got %v", err)
	}

	secret := "SG.repo-secret-key-5678"
	summary, err := repo.UpsertProviderConfig(ctx, tenant.ID, "sendgrid", domain.ProviderConfigInput{
		APIKey:    secret,
		FromEmail: "alerts@example.org",
		FromName:  "NGO",
	})
	if err != nil {
		t.Fatalf("UpsertProviderConfig create: %v", err)
	}
	if summary.Provider != "sendgrid" || !summary.APIKeyConfigured || summary.APIKeyLast4 != "5678" ||
		summary.FromEmail != "alerts@example.org" || summary.FromName != "NGO" {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	summaryJSON, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("marshal summary: %v", err)
	}
	if strings.Contains(string(summaryJSON), secret) {
		t.Fatalf("summary leaked secret: %s", summaryJSON)
	}

	var rawConfig []byte
	var encrypted []byte
	var sendgridDefault bool
	if err := db.QueryRow(
		`SELECT config, config_encrypted, is_default FROM tenant_providers
		 WHERE tenant_id = ? AND provider_name = 'sendgrid'`,
		tenant.ID,
	).Scan(&rawConfig, &encrypted, &sendgridDefault); err != nil {
		t.Fatalf("select stored sendgrid row: %v", err)
	}
	if strings.TrimSpace(string(rawConfig)) != "{}" {
		t.Fatalf("expected safe empty config object, got %s", rawConfig)
	}
	if strings.Contains(string(rawConfig), secret) || strings.Contains(string(rawConfig), "api_key") {
		t.Fatalf("config column contains secret material: %s", rawConfig)
	}
	if len(encrypted) == 0 || strings.Contains(string(encrypted), secret) {
		t.Fatalf("config_encrypted missing or contains plaintext secret")
	}
	if !sendgridDefault {
		t.Fatal("expected upserted sendgrid row to be default")
	}
	var mockDefault bool
	if err := db.QueryRow(
		`SELECT is_default FROM tenant_providers WHERE tenant_id = ? AND provider_name = 'mock'`,
		tenant.ID,
	).Scan(&mockDefault); err != nil {
		t.Fatalf("select mock default: %v", err)
	}
	if mockDefault {
		t.Fatal("expected previous provider default to be cleared")
	}

	plaintext, err := crypto.Decrypt(encrypted, key)
	if err != nil {
		t.Fatalf("decrypt stored config: %v", err)
	}
	var stored domain.ProviderConfig
	if err := json.Unmarshal(plaintext, &stored); err != nil {
		t.Fatalf("unmarshal decrypted config: %v", err)
	}
	if stored.APIKey != secret || stored.FromEmail != "alerts@example.org" || stored.FromName != "NGO" {
		t.Fatalf("unexpected stored config: %+v", stored)
	}

	configs, err := mysqlrepo.NewTenantRepo(db, key).GetProviderConfigs(ctx, tenant.ID)
	if err != nil {
		t.Fatalf("GetProviderConfigs: %v", err)
	}
	var foundSendGrid bool
	for _, cfg := range configs {
		if cfg.Provider == "sendgrid" {
			foundSendGrid = true
			if cfg.Config.APIKey != secret || !cfg.IsDefault {
				t.Fatalf("unexpected decrypted sendgrid config: %+v", cfg)
			}
		}
		if cfg.Provider == "mock" && cfg.IsDefault {
			t.Fatalf("expected mock to no longer be default: %+v", cfg)
		}
	}
	if !foundSendGrid {
		t.Fatalf("expected sendgrid config in GetProviderConfigs: %+v", configs)
	}

	gotConfig, err := repo.GetProviderConfig(ctx, tenant.ID, "sendgrid")
	if err != nil {
		t.Fatalf("GetProviderConfig: %v", err)
	}
	if gotConfig.Config.APIKey != secret || gotConfig.Config.FromEmail != "alerts@example.org" {
		t.Fatalf("unexpected GetProviderConfig: %+v", gotConfig)
	}

	summaries, err := repo.ListProviderConfigs(ctx, tenant.ID)
	if err != nil {
		t.Fatalf("ListProviderConfigs: %v", err)
	}
	if len(summaries) != 2 {
		t.Fatalf("expected 2 summaries (mock + sendgrid), got %d", len(summaries))
	}
	listJSON, err := json.Marshal(summaries)
	if err != nil {
		t.Fatalf("marshal summaries: %v", err)
	}
	for _, leaked := range []string{secret, "mock-secret-9999"} {
		if strings.Contains(string(listJSON), leaked) {
			t.Fatalf("list summaries leaked secret %q: %s", leaked, listJSON)
		}
	}
	byProvider := make(map[string]domain.ProviderConfigSummary, len(summaries))
	for _, s := range summaries {
		byProvider[s.Provider] = s
	}
	if sg, ok := byProvider["sendgrid"]; !ok || !sg.APIKeyConfigured || sg.APIKeyLast4 != "5678" {
		t.Fatalf("unexpected sendgrid summary: %+v", byProvider["sendgrid"])
	}
	if mock, ok := byProvider["mock"]; !ok || !mock.APIKeyConfigured || mock.APIKeyLast4 != "9999" {
		t.Fatalf("unexpected masked legacy mock summary: %+v", byProvider["mock"])
	}

	updateSummary, err := repo.UpsertProviderConfig(ctx, tenant.ID, "sendgrid", domain.ProviderConfigInput{
		FromEmail: "updated@example.org",
		FromName:  "Updated NGO",
	})
	if err != nil {
		t.Fatalf("UpsertProviderConfig update preserving key: %v", err)
	}
	if updateSummary.APIKeyLast4 != "5678" || updateSummary.FromEmail != "updated@example.org" || updateSummary.FromName != "Updated NGO" {
		t.Fatalf("unexpected update summary: %+v", updateSummary)
	}
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM tenant_providers WHERE tenant_id = ? AND provider_name = 'sendgrid'`,
		tenant.ID,
	).Scan(&count); err != nil {
		t.Fatalf("count sendgrid after update: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 sendgrid row after update, got %d", count)
	}
	var updatedEncrypted []byte
	if err := db.QueryRow(
		`SELECT config, config_encrypted FROM tenant_providers
		 WHERE tenant_id = ? AND provider_name = 'sendgrid'`,
		tenant.ID,
	).Scan(&rawConfig, &updatedEncrypted); err != nil {
		t.Fatalf("select updated sendgrid row: %v", err)
	}
	if strings.TrimSpace(string(rawConfig)) != "{}" {
		t.Fatalf("expected config {} after update, got %s", rawConfig)
	}
	plaintext, err = crypto.Decrypt(updatedEncrypted, key)
	if err != nil {
		t.Fatalf("decrypt updated config: %v", err)
	}
	if err := json.Unmarshal(plaintext, &stored); err != nil {
		t.Fatalf("unmarshal updated config: %v", err)
	}
	if stored.APIKey != secret || stored.FromEmail != "updated@example.org" || stored.FromName != "Updated NGO" {
		t.Fatalf("update did not preserve key/apply fields: %+v", stored)
	}

	wrongKey := providerRepoKey(9)
	wrongRepo := mysqlrepo.NewTenantRepo(db, wrongKey)
	if _, err := wrongRepo.UpsertProviderConfig(ctx, tenant.ID, "sendgrid", domain.ProviderConfigInput{
		APIKey:    "SG.replacement-secret",
		FromEmail: "bad@example.org",
		FromName:  "Bad",
	}); err == nil {
		t.Fatal("expected wrong encryption key update to fail")
	}
	preserved, err := repo.GetProviderConfig(ctx, tenant.ID, "sendgrid")
	if err != nil {
		t.Fatalf("GetProviderConfig after failed update: %v", err)
	}
	if preserved.Config.APIKey != secret || preserved.Config.FromEmail != "updated@example.org" || preserved.Config.FromName != "Updated NGO" {
		t.Fatalf("failed update changed stored config: %+v", preserved.Config)
	}

	other := mysqltest.CreateTenant(t, db, true)
	otherSummaries, err := repo.ListProviderConfigs(ctx, other.ID)
	if err != nil {
		t.Fatalf("ListProviderConfigs other tenant: %v", err)
	}
	if otherSummaries == nil || len(otherSummaries) != 0 {
		t.Fatalf("expected empty non-nil list for other tenant, got %#v", otherSummaries)
	}
	if _, err := repo.GetProviderConfig(ctx, other.ID, "sendgrid"); !errors.Is(err, repository.ErrProviderConfigNotFound) {
		t.Fatalf("expected ErrProviderConfigNotFound for other tenant, got %v", err)
	}
}

func TestNotificationProviderRepoShortKeyOmitsLast4(t *testing.T) {
	db := mysqltest.Open(t)
	key := providerRepoKey(4)
	tenant := mysqltest.CreateTenant(t, db, true)
	mysqltest.CreateProvider(
		t, db, tenant.ID, "smtp",
		`{"api_key":"abcd","from_email":"smtp@example.org","from_name":"SMTP"}`,
		nil, true,
	)
	repo := mysqlrepo.NewTenantRepo(db, key)
	summaries, err := repo.ListProviderConfigs(context.Background(), tenant.ID)
	if err != nil {
		t.Fatalf("ListProviderConfigs: %v", err)
	}
	if len(summaries) != 1 {
		t.Fatalf("expected 1 summary, got %d", len(summaries))
	}
	if !summaries[0].APIKeyConfigured {
		t.Fatal("expected configured true")
	}
	if summaries[0].APIKeyLast4 != "" {
		t.Fatalf("expected last4 omitted for short key, got %q", summaries[0].APIKeyLast4)
	}
}
