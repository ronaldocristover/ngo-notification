package api_test

import (
	"database/sql"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"ngo-notification/internal/api"
	"ngo-notification/internal/domain"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/intake"
	"ngo-notification/internal/provider"
	mysqlrepo "ngo-notification/internal/repository/mysql"
	"ngo-notification/internal/testutil/mysqltest"
)

type apiEnv struct {
	app          *fiber.App
	mock         *provider.MockProvider
	db           *sql.DB
	tenant       domain.Tenant
	emailLogRepo *mysqlrepo.EmailLogRepo
}

func newAPIEnv(t *testing.T, active bool) *apiEnv {
	t.Helper()

	db := mysqltest.Open(t)
	tenant := mysqltest.CreateTenant(t, db, active)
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
	idempotencyRepo := mysqlrepo.NewIdempotencyRepo(db)
	proc := &intake.Processor{
		Engine:          eng,
		TenantRepo:      tenantRepo,
		IdempotencyRepo: idempotencyRepo,
		IdempotencyTTL:  time.Minute,
	}
	app := api.NewRouter(eng, tenantRepo, emailLogRepo, proc, api.HealthChecks{Database: db.PingContext},
		api.WithWebhookVerifier(api.AllowUnsignedWebhookVerifier()),
		api.WithIdempotency(idempotencyRepo, time.Minute),
	)

	return &apiEnv{
		app:          app,
		mock:         mock,
		db:           db,
		tenant:       tenant,
		emailLogRepo: emailLogRepo,
	}
}

func doAPIRequest(t *testing.T, app *fiber.App, method, path, apiKey, body string, extraHeaders ...map[string]string) (*http.Response, string) {
	t.Helper()

	req, err := http.NewRequest(method, path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if apiKey != "" {
		req.Header.Set("X-API-Key", apiKey)
	}
	for _, headers := range extraHeaders {
		for key, value := range headers {
			req.Header.Set(key, value)
		}
	}

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return resp, string(raw)
}

func TestIntegrationAPI_Health(t *testing.T) {
	env := newAPIEnv(t, true)

	resp, body := doAPIRequest(t, env.app, http.MethodGet, "/health", "", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `"status":"ok"`) {
		t.Fatalf("unexpected body: %s", body)
	}
}

func TestIntegrationAPI_Intake(t *testing.T) {
	env := newAPIEnv(t, true)
	body := `{"idempotency_key":"k1","channel":"email","email":{"to":["ana@test.com"],"template_id":"local-welcome-en","variables":{"first_name":"Ana","portal_url":"http://localhost:3000"}}}`

	resp, raw := doAPIRequest(t, env.app, http.MethodPost, "/v1/notifications", env.tenant.APIKey, body)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(raw, `"inbox_id":"mock_msg_id"`) {
		t.Fatalf("unexpected body: %s", raw)
	}
	if len(env.mock.Sent) != 1 {
		t.Fatalf("expected 1 provider call, got %d", len(env.mock.Sent))
	}
	if env.mock.Sent[0].Email.Subject != "Welcome" {
		t.Fatalf("unexpected subject: %q", env.mock.Sent[0].Email.Subject)
	}

	elog, err := env.emailLogRepo.FindByMessageID(t.Context(), env.tenant.ID, "mock_msg_id")
	if err != nil {
		t.Fatalf("FindByMessageID: %v", err)
	}
	if elog.TenantID != env.tenant.ID || elog.Status != domain.EmailLogAccepted {
		t.Fatalf("unexpected email log: %+v", elog)
	}
}

func TestIntegrationAPI_IntakeErrors(t *testing.T) {
	env := newAPIEnv(t, true)
	valid := `{"email":{"to":["ana@test.com"],"template_id":"local-welcome-en"}}`

	tests := []struct {
		name       string
		apiKey     string
		body       string
		wantStatus int
	}{
		{name: "missing api key", apiKey: "", body: valid, wantStatus: http.StatusUnauthorized},
		{name: "invalid api key", apiKey: "wrong", body: valid, wantStatus: http.StatusUnauthorized},
		{name: "missing template", apiKey: env.tenant.APIKey, body: `{"email":{"to":["ana@test.com"]}}`, wantStatus: http.StatusBadRequest},
		{name: "unknown local template", apiKey: env.tenant.APIKey, body: `{"email":{"to":["ana@test.com"],"template_id":"local-nope"}}`, wantStatus: http.StatusBadRequest},
		{name: "missing template variable", apiKey: env.tenant.APIKey, body: `{"email":{"to":["ana@test.com"],"template_id":"local-register-otp-en"}}`, wantStatus: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, raw := doAPIRequest(t, env.app, http.MethodPost, "/v1/notifications", tt.apiKey, tt.body)
			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("expected %d, got %d: %s", tt.wantStatus, resp.StatusCode, raw)
			}
		})
	}
	if len(env.mock.Sent) != 0 {
		t.Fatalf("expected no provider calls, got %d", len(env.mock.Sent))
	}
}

func TestIntegrationAPI_IntakeInactiveTenant(t *testing.T) {
	env := newAPIEnv(t, false)
	body := `{"email":{"to":["ana@test.com"],"template_id":"local-welcome-en"}}`

	resp, raw := doAPIRequest(t, env.app, http.MethodPost, "/v1/notifications", env.tenant.APIKey, body)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", resp.StatusCode, raw)
	}
}

func TestIntegrationAPI_SendAndStatus(t *testing.T) {
	env := newAPIEnv(t, true)
	body := `{"to":["user@test.com"],"subject":"Hello","html_body":"<h1>Hi</h1>"}`

	resp, raw := doAPIRequest(t, env.app, http.MethodPost, "/api/v1/send", env.tenant.APIKey, body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(raw, `"status":"accepted"`) || !strings.Contains(raw, `"message_id":"mock_msg_id"`) {
		t.Fatalf("unexpected body: %s", raw)
	}
	if len(env.mock.Sent) != 1 {
		t.Fatalf("expected 1 provider call, got %d", len(env.mock.Sent))
	}

	resp, raw = doAPIRequest(t, env.app, http.MethodGet, "/api/v1/emails/mock_msg_id", env.tenant.APIKey, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(raw, `"status":"accepted"`) {
		t.Fatalf("unexpected status body: %s", raw)
	}

	resp, raw = doAPIRequest(t, env.app, http.MethodGet, "/api/v1/emails/unknown-id", env.tenant.APIKey, "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", resp.StatusCode, raw)
	}
}

func TestIntegrationAPI_SendAuthAndValidation(t *testing.T) {
	env := newAPIEnv(t, true)
	valid := `{"to":["user@test.com"],"subject":"Hello"}`

	resp, raw := doAPIRequest(t, env.app, http.MethodPost, "/api/v1/send", "", valid)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing key: expected 401, got %d: %s", resp.StatusCode, raw)
	}
	resp, raw = doAPIRequest(t, env.app, http.MethodPost, "/api/v1/send", "wrong", valid)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("invalid key: expected 401, got %d: %s", resp.StatusCode, raw)
	}
	resp, raw = doAPIRequest(t, env.app, http.MethodPost, "/api/v1/send", env.tenant.APIKey, `{"to":["user@test.com"]}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing subject: expected 400, got %d: %s", resp.StatusCode, raw)
	}

	inactiveEnv := newAPIEnv(t, false)
	resp, raw = doAPIRequest(t, inactiveEnv.app, http.MethodPost, "/api/v1/send", inactiveEnv.tenant.APIKey, valid)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("inactive tenant: expected 403, got %d: %s", resp.StatusCode, raw)
	}
}

func TestIntegrationAPI_Webhook(t *testing.T) {
	env := newAPIEnv(t, true)
	sendBody := `{"to":["user@test.com"],"subject":"Hello"}`
	resp, raw := doAPIRequest(t, env.app, http.MethodPost, "/api/v1/send", env.tenant.APIKey, sendBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send: expected 200, got %d: %s", resp.StatusCode, raw)
	}

	webhook := `[{"event":"delivered","email":"user@test.com","sg_event_id":"mock_msg_id"}]`
	resp, raw = doAPIRequest(t, env.app, http.MethodPost, "/webhooks/sendgrid", "", webhook)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("webhook: expected 200, got %d: %s", resp.StatusCode, raw)
	}

	resp, raw = doAPIRequest(t, env.app, http.MethodGet, "/api/v1/emails/mock_msg_id", env.tenant.APIKey, "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(raw, `"status":"delivered"`) {
		t.Fatalf("status after webhook: %d %s", resp.StatusCode, raw)
	}

	unknownWebhook := `[{"event":"delivered","email":"user@test.com","sg_event_id":"unknown"}]`
	resp, raw = doAPIRequest(t, env.app, http.MethodPost, "/webhooks/sendgrid", "", unknownWebhook)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unknown webhook: expected 200, got %d: %s", resp.StatusCode, raw)
	}
}

func TestIntegrationAPI_SendProviderFailure(t *testing.T) {
	env := newAPIEnv(t, true)
	env.mock.ShouldFail = true
	body := `{"to":["user@test.com"],"subject":"Hello"}`

	resp, raw := doAPIRequest(t, env.app, http.MethodPost, "/api/v1/send", env.tenant.APIKey, body)
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(raw, "forced failure") {
		t.Fatalf("unexpected error body: %s", raw)
	}

	var status string
	var retryCount int
	if err := env.db.QueryRow(
		`SELECT status, retry_count FROM outbox WHERE tenant_id = ?`, env.tenant.ID,
	).Scan(&status, &retryCount); err != nil {
		t.Fatalf("query outbox: %v", err)
	}
	if status != string(domain.OutboxStatusRetrying) || retryCount != 1 {
		t.Fatalf("unexpected outbox state: status=%s retry=%d", status, retryCount)
	}
}

func TestIntegrationAPI_IdempotencyIntake(t *testing.T) {
	env := newAPIEnv(t, true)
	body := `{"idempotency_key":"body-key","channel":"email","email":{"to":["ana@test.com"],"template_id":"local-welcome-en","variables":{"first_name":"Ana"}}}`
	headers := map[string]string{"Idempotency-Key": "intake-key-1"}

	resp, first := doAPIRequest(t, env.app, http.MethodPost, "/v1/notifications", env.tenant.APIKey, body, headers)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("first intake: expected 202, got %d: %s", resp.StatusCode, first)
	}
	resp, second := doAPIRequest(t, env.app, http.MethodPost, "/v1/notifications", env.tenant.APIKey, body, headers)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("second intake: expected 202, got %d: %s", resp.StatusCode, second)
	}
	if first != second {
		t.Fatalf("expected identical idempotent response, got %s vs %s", first, second)
	}
	if len(env.mock.Sent) != 1 {
		t.Fatalf("expected 1 provider call, got %d", len(env.mock.Sent))
	}
	var outboxCount int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM outbox WHERE tenant_id = ?`, env.tenant.ID).Scan(&outboxCount); err != nil {
		t.Fatalf("count outbox: %v", err)
	}
	if outboxCount != 1 {
		t.Fatalf("expected 1 outbox row, got %d", outboxCount)
	}

	conflictBody := `{"idempotency_key":"body-key","channel":"email","email":{"to":["other@test.com"],"template_id":"local-welcome-en","variables":{"first_name":"Bo"}}}`
	resp, raw := doAPIRequest(t, env.app, http.MethodPost, "/v1/notifications", env.tenant.APIKey, conflictBody, headers)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("conflict: expected 409, got %d: %s", resp.StatusCode, raw)
	}
}

func TestIntegrationAPI_IdempotencyBodyKey(t *testing.T) {
	env := newAPIEnv(t, true)
	body := `{"idempotency_key":"body-only","channel":"email","email":{"to":["ana@test.com"],"template_id":"local-welcome-en","variables":{"first_name":"Ana"}}}`

	resp, first := doAPIRequest(t, env.app, http.MethodPost, "/v1/notifications", env.tenant.APIKey, body)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("first intake: expected 202, got %d: %s", resp.StatusCode, first)
	}
	resp, second := doAPIRequest(t, env.app, http.MethodPost, "/v1/notifications", env.tenant.APIKey, body)
	if resp.StatusCode != http.StatusAccepted || first != second {
		t.Fatalf("second intake: expected 202 identical, got %d: %s vs %s", resp.StatusCode, second, first)
	}
	if len(env.mock.Sent) != 1 {
		t.Fatalf("expected 1 provider call, got %d", len(env.mock.Sent))
	}
}

func TestIntegrationAPI_IdempotencyLegacySend(t *testing.T) {
	env := newAPIEnv(t, true)
	body := `{"to":["user@test.com"],"subject":"Hello","html_body":"<h1>Hi</h1>"}`
	headers := map[string]string{"Idempotency-Key": "send-key-1"}

	resp, first := doAPIRequest(t, env.app, http.MethodPost, "/api/v1/send", env.tenant.APIKey, body, headers)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first send: expected 200, got %d: %s", resp.StatusCode, first)
	}
	resp, second := doAPIRequest(t, env.app, http.MethodPost, "/api/v1/send", env.tenant.APIKey, body, headers)
	if resp.StatusCode != http.StatusOK || first != second {
		t.Fatalf("second send: expected 200 identical, got %d: %s vs %s", resp.StatusCode, second, first)
	}
	if len(env.mock.Sent) != 1 {
		t.Fatalf("expected 1 provider call, got %d", len(env.mock.Sent))
	}

	resp, raw := doAPIRequest(t, env.app, http.MethodPost, "/api/v1/send", env.tenant.APIKey,
		`{"to":["other@test.com"],"subject":"Hello"}`, headers)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("conflict: expected 409, got %d: %s", resp.StatusCode, raw)
	}
}

func TestIntegrationAPI_IdempotencyProviderFailure(t *testing.T) {
	env := newAPIEnv(t, true)
	env.mock.ShouldFail = true
	body := `{"to":["user@test.com"],"subject":"Hello"}`
	headers := map[string]string{"Idempotency-Key": "send-fail-key"}

	resp, first := doAPIRequest(t, env.app, http.MethodPost, "/api/v1/send", env.tenant.APIKey, body, headers)
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("first send: expected 500, got %d: %s", resp.StatusCode, first)
	}
	mockCalls := len(env.mock.Sent)
	resp, _ = doAPIRequest(t, env.app, http.MethodPost, "/api/v1/send", env.tenant.APIKey, body, headers)
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("duplicate send: expected 500, got %d", resp.StatusCode)
	}
	if len(env.mock.Sent) != mockCalls {
		t.Fatalf("duplicate request called provider again: %d -> %d", mockCalls, len(env.mock.Sent))
	}
	var outboxCount int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM outbox WHERE tenant_id = ?`, env.tenant.ID).Scan(&outboxCount); err != nil {
		t.Fatalf("count outbox: %v", err)
	}
	if outboxCount != 1 {
		t.Fatalf("expected 1 outbox row, got %d", outboxCount)
	}
}

func TestIntegrationAPI_TenantScopedStatus(t *testing.T) {
	env := newAPIEnv(t, true)
	sendBody := `{"to":["user@test.com"],"subject":"Hello"}`
	resp, raw := doAPIRequest(t, env.app, http.MethodPost, "/api/v1/send", env.tenant.APIKey, sendBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send: expected 200, got %d: %s", resp.StatusCode, raw)
	}

	other := mysqltest.CreateTenant(t, env.db, true)
	resp, raw = doAPIRequest(t, env.app, http.MethodGet, "/api/v1/emails/mock_msg_id", other.APIKey, "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("foreign tenant status: expected 404, got %d: %s", resp.StatusCode, raw)
	}

	resp, raw = doAPIRequest(t, env.app, http.MethodGet, "/api/v1/emails/mock_msg_id", env.tenant.APIKey, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("own tenant status: expected 200, got %d: %s", resp.StatusCode, raw)
	}
}
