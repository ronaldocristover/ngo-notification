package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"ngo-notification/internal/api"
	"ngo-notification/internal/crypto"
	"ngo-notification/internal/domain"
	mysqlrepo "ngo-notification/internal/repository/mysql"
	"ngo-notification/internal/testutil/mysqltest"
)

func providerIntegrationKey(seed byte) []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = seed + byte(i)
	}
	return key
}

func TestNotificationProviderAdminIntegrationLifecycle(t *testing.T) {
	db := mysqltest.Open(t)
	tenant := mysqltest.CreateTenant(t, db, true)
	key := providerIntegrationKey(3)
	tenantRepo := mysqlrepo.NewTenantRepo(db, key)
	sender := &fakeProviderSender{msgID: "sg-test-msg"}
	app := api.NewRouter(
		nil,
		tenantRepo,
		nil,
		nil,
		api.HealthChecks{Database: db.PingContext},
		api.WithProviderAdmin(tenantRepo, sender),
	)

	secret := "SG.integration-secret-key-9101"

	resp, body := doAPIRequest(t, app, http.MethodGet, "/api/v1/providers", "", "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without api key, got %d: %s", resp.StatusCode, body)
	}

	resp, body = doAPIRequest(t, app, http.MethodPut, "/api/v1/providers/sendgrid", tenant.APIKey,
		`{"from_email":"alerts@example.org","from_name":"NGO"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected first upsert without api key to be 400, got %d: %s", resp.StatusCode, body)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tenant_providers WHERE tenant_id = ? AND provider_name = 'sendgrid'`, tenant.ID).Scan(&count); err != nil {
		t.Fatalf("count providers: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected no sendgrid row after rejected upsert, got %d", count)
	}

	resp, body = doAPIRequest(t, app, http.MethodPut, "/api/v1/providers/sendgrid", tenant.APIKey,
		`{"api_key":"`+secret+`","from_email":"alerts@example.org","from_name":"NGO"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on create, got %d: %s", resp.StatusCode, body)
	}
	if strings.Contains(body, secret) {
		t.Fatalf("PUT response leaked api key: %s", body)
	}
	var created domain.ProviderConfigSummary
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatalf("unmarshal create response: %v", err)
	}
	if created.Provider != "sendgrid" || !created.APIKeyConfigured || created.APIKeyLast4 != "9101" ||
		created.FromEmail != "alerts@example.org" || created.FromName != "NGO" {
		t.Fatalf("unexpected create summary: %+v", created)
	}

	var rawConfig []byte
	var encrypted []byte
	if err := db.QueryRow(
		`SELECT config, config_encrypted FROM tenant_providers WHERE tenant_id = ? AND provider_name = 'sendgrid'`,
		tenant.ID,
	).Scan(&rawConfig, &encrypted); err != nil {
		t.Fatalf("select stored provider: %v", err)
	}
	if strings.Contains(string(rawConfig), secret) || strings.Contains(string(rawConfig), "api_key") {
		t.Fatalf("config column contains secret material: %s", rawConfig)
	}
	if strings.TrimSpace(string(rawConfig)) != "{}" {
		t.Fatalf("expected safe empty config object, got %s", rawConfig)
	}
	if len(encrypted) == 0 || strings.Contains(string(encrypted), secret) {
		t.Fatalf("config_encrypted missing or contains plaintext secret")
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
		t.Fatalf("unexpected decrypted config: %+v", stored)
	}

	configs, err := tenantRepo.GetProviderConfigs(t.Context(), tenant.ID)
	if err != nil {
		t.Fatalf("existing TenantRepo.GetProviderConfigs failed on encrypted row: %v", err)
	}
	if len(configs) != 1 || configs[0].Provider != "sendgrid" || configs[0].Config.APIKey != secret || !configs[0].IsDefault {
		t.Fatalf("unexpected GetProviderConfigs result: %+v", configs)
	}

	resp, body = doAPIRequest(t, app, http.MethodGet, "/api/v1/providers", tenant.APIKey, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 list, got %d: %s", resp.StatusCode, body)
	}
	if strings.Contains(body, secret) || strings.Contains(body, `"api_key"`) {
		t.Fatalf("list response leaked secret: %s", body)
	}
	var listed providerListPayload
	if err := json.Unmarshal([]byte(body), &listed); err != nil {
		t.Fatalf("unmarshal list response: %v", err)
	}
	if len(listed.Providers) != 1 || listed.Providers[0].APIKeyLast4 != "9101" || !listed.Providers[0].APIKeyConfigured {
		t.Fatalf("unexpected list response: %+v", listed)
	}

	other := mysqltest.CreateTenant(t, db, true)
	resp, body = doAPIRequest(t, app, http.MethodGet, "/api/v1/providers", other.APIKey, "")
	if resp.StatusCode != http.StatusOK || body != `{"providers":[]}` {
		t.Fatalf("expected isolated empty provider list for other tenant, got %d: %s", resp.StatusCode, body)
	}
	resp, body = doAPIRequest(t, app, http.MethodPost, "/api/v1/providers/sendgrid/test", other.APIKey,
		`{"to":"employee@example.org"}`)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "provider not configured") {
		t.Fatalf("expected 422 for unconfigured tenant, got %d: %s", resp.StatusCode, body)
	}
	if len(sender.calls) != 0 {
		t.Fatalf("expected sender not called for unconfigured tenant, got %d", len(sender.calls))
	}

	resp, body = doAPIRequest(t, app, http.MethodPut, "/api/v1/providers/sendgrid", tenant.APIKey,
		`{"from_email":"updated@example.org","from_name":"Updated NGO"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on update preserving key, got %d: %s", resp.StatusCode, body)
	}
	if strings.Contains(body, secret) || !strings.Contains(body, `"api_key_last4":"9101"`) {
		t.Fatalf("unexpected update response: %s", body)
	}
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM tenant_providers WHERE tenant_id = ? AND provider_name = 'sendgrid'`,
		tenant.ID,
	).Scan(&count); err != nil {
		t.Fatalf("count after update: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected single sendgrid row after update, got %d", count)
	}
	if err := db.QueryRow(
		`SELECT config, config_encrypted FROM tenant_providers WHERE tenant_id = ? AND provider_name = 'sendgrid'`,
		tenant.ID,
	).Scan(&rawConfig, &encrypted); err != nil {
		t.Fatalf("select updated provider: %v", err)
	}
	plaintext, err = crypto.Decrypt(encrypted, key)
	if err != nil {
		t.Fatalf("decrypt updated config: %v", err)
	}
	if err := json.Unmarshal(plaintext, &stored); err != nil {
		t.Fatalf("unmarshal updated config: %v", err)
	}
	if stored.APIKey != secret || stored.FromEmail != "updated@example.org" || stored.FromName != "Updated NGO" {
		t.Fatalf("update did not preserve key or apply fields: %+v", stored)
	}

	resp, body = doAPIRequest(t, app, http.MethodPost, "/api/v1/providers/sendgrid/test", tenant.APIKey,
		`{"to":"employee@example.org"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 test send, got %d: %s", resp.StatusCode, body)
	}
	if strings.Contains(body, secret) {
		t.Fatalf("test-send response leaked api key: %s", body)
	}
	var testResp struct {
		Status    string `json:"status"`
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal([]byte(body), &testResp); err != nil {
		t.Fatalf("unmarshal test-send response: %v", err)
	}
	if testResp.Status != "sent" || testResp.MessageID != "sg-test-msg" {
		t.Fatalf("unexpected test-send response: %+v", testResp)
	}
	if len(sender.calls) != 1 {
		t.Fatalf("expected 1 test send call, got %d", len(sender.calls))
	}
	call := sender.calls[0]
	if call.Cfg.APIKey != secret || call.Cfg.FromEmail != "updated@example.org" || call.Cfg.FromName != "Updated NGO" {
		t.Fatalf("test send did not use decrypted stored config: %+v", call.Cfg)
	}
	if len(call.Email.To) != 1 || call.Email.To[0] != "employee@example.org" {
		t.Fatalf("unexpected test email recipient: %+v", call.Email.To)
	}

	resp, body = doAPIRequest(t, app, http.MethodPost, "/api/v1/providers/sendgrid/test", tenant.APIKey,
		`{"to":"not-an-email"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid test recipient, got %d: %s", resp.StatusCode, body)
	}
	if len(sender.calls) != 1 {
		t.Fatalf("expected no extra send call after invalid request, got %d", len(sender.calls))
	}

	resp, body = doAPIRequest(t, app, http.MethodPut, "/api/v1/providers/sendgrid", tenant.APIKey,
		`{"api_key":"`+secret+`","from_email":"alerts@example.org","from_name":"NGO","unknown":true}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 unknown field, got %d: %s", resp.StatusCode, body)
	}
}

func TestNotificationProviderAdminIntegrationNoEncryptionKey(t *testing.T) {
	db := mysqltest.Open(t)
	tenant := mysqltest.CreateTenant(t, db, true)
	tenantRepo := mysqlrepo.NewTenantRepo(db, nil)
	sender := &fakeProviderSender{msgID: "sg-test-msg"}
	app := api.NewRouter(
		nil,
		tenantRepo,
		nil,
		nil,
		api.HealthChecks{Database: db.PingContext},
		api.WithProviderAdmin(tenantRepo, sender),
	)

	secret := "SG.integration-secret-key-9101"
	resp, body := doAPIRequest(t, app, http.MethodPut, "/api/v1/providers/sendgrid", tenant.APIKey,
		`{"api_key":"`+secret+`","from_email":"alerts@example.org","from_name":"NGO"}`)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 without encryption key, got %d: %s", resp.StatusCode, body)
	}
	if strings.Contains(body, secret) || !strings.Contains(body, "encryption unavailable") {
		t.Fatalf("unexpected error body: %s", body)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tenant_providers WHERE tenant_id = ?`, tenant.ID).Scan(&count); err != nil {
		t.Fatalf("count providers: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected no provider row without encryption key, got %d", count)
	}

	resp, body = doAPIRequest(t, app, http.MethodGet, "/api/v1/providers", tenant.APIKey, "")
	if resp.StatusCode != http.StatusOK || body != `{"providers":[]}` {
		t.Fatalf("expected empty list, got %d: %s", resp.StatusCode, body)
	}
	resp, body = doAPIRequest(t, app, http.MethodPost, "/api/v1/providers/sendgrid/test", tenant.APIKey,
		`{"to":"employee@example.org"}`)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "provider not configured") {
		t.Fatalf("expected 422 test send, got %d: %s", resp.StatusCode, body)
	}
}
