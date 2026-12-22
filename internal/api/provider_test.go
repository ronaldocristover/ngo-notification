package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"ngo-notification/internal/api"
	"ngo-notification/internal/domain"
	"ngo-notification/internal/provider"
	"ngo-notification/internal/repository"
)

const providerUnitAPIKey = "provider-tenant-key"

type providerUnitTenantRepo struct{}

func (providerUnitTenantRepo) FindByAPIKey(_ context.Context, apiKey string) (*domain.Tenant, error) {
	if apiKey != providerUnitAPIKey {
		return nil, errors.New("not found")
	}
	return &domain.Tenant{ID: "tenant-1", Name: "Test", IsActive: true}, nil
}

func (providerUnitTenantRepo) GetProviderConfigs(context.Context, string) ([]domain.TenantProviderConfig, error) {
	return nil, nil
}

type fakeProviderConfigRepo struct {
	listResult   []domain.ProviderConfigSummary
	listErr      error
	listTenantID string

	getResult   *domain.TenantProviderConfig
	getErr      error
	getTenantID string
	getProvider string

	upsertResult   *domain.ProviderConfigSummary
	upsertErr      error
	upsertCalls    int
	upsertTenantID string
	upsertProvider string
	upsertInput    domain.ProviderConfigInput
}

func (r *fakeProviderConfigRepo) ListProviderConfigs(_ context.Context, tenantID string) ([]domain.ProviderConfigSummary, error) {
	r.listTenantID = tenantID
	return r.listResult, r.listErr
}

func (r *fakeProviderConfigRepo) GetProviderConfig(_ context.Context, tenantID, providerName string) (*domain.TenantProviderConfig, error) {
	r.getTenantID = tenantID
	r.getProvider = providerName
	return r.getResult, r.getErr
}

func (r *fakeProviderConfigRepo) UpsertProviderConfig(_ context.Context, tenantID, providerName string, input domain.ProviderConfigInput) (*domain.ProviderConfigSummary, error) {
	r.upsertCalls++
	r.upsertTenantID = tenantID
	r.upsertProvider = providerName
	r.upsertInput = input
	return r.upsertResult, r.upsertErr
}

type fakeProviderSendCall struct {
	Email *domain.Email
	Cfg   domain.ProviderConfig
}

type fakeProviderSender struct {
	calls []fakeProviderSendCall
	msgID string
	err   error
}

func (f *fakeProviderSender) Name() string { return "fake-sendgrid" }

func (f *fakeProviderSender) Send(_ context.Context, email *domain.Email, cfg domain.ProviderConfig) (string, error) {
	f.calls = append(f.calls, fakeProviderSendCall{Email: email, Cfg: cfg})
	if f.err != nil {
		return "", f.err
	}
	return f.msgID, nil
}

func newProviderUnitApp(repo repository.ProviderConfigRepository, sender provider.Provider) *fiber.App {
	return api.NewRouter(
		nil,
		providerUnitTenantRepo{},
		nil,
		nil,
		api.HealthChecks{},
		api.WithProviderAdmin(repo, sender),
	)
}

func TestNotificationProviderAdminListMasksAndIsolates(t *testing.T) {
	repo := &fakeProviderConfigRepo{
		listResult: []domain.ProviderConfigSummary{
			{
				Provider:         "sendgrid",
				APIKeyConfigured: true,
				APIKeyLast4:      "abcd",
				FromEmail:        "from@example.org",
				FromName:         "NGO",
			},
		},
	}
	app := newProviderUnitApp(repo, &fakeProviderSender{msgID: "msg-1"})

	resp, body := doAPIRequest(t, app, http.MethodGet, "/api/v1/providers", providerUnitAPIKey, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, body)
	}
	if repo.listTenantID != "tenant-1" {
		t.Fatalf("expected tenant-1 list, got %q", repo.listTenantID)
	}
	if strings.Contains(body, "SG.") || strings.Contains(body, `"api_key"`) {
		t.Fatalf("response leaked secret material: %s", body)
	}
	var got providerListPayload
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if len(got.Providers) != 1 {
		t.Fatalf("expected 1 provider, got %d", len(got.Providers))
	}
	p := got.Providers[0]
	if p.Provider != "sendgrid" || !p.APIKeyConfigured || p.APIKeyLast4 != "abcd" || p.FromEmail != "from@example.org" || p.FromName != "NGO" {
		t.Fatalf("unexpected provider summary: %+v", p)
	}

	emptyRepo := &fakeProviderConfigRepo{}
	emptyApp := newProviderUnitApp(emptyRepo, &fakeProviderSender{msgID: "msg-1"})
	resp, body = doAPIRequest(t, emptyApp, http.MethodGet, "/api/v1/providers", providerUnitAPIKey, "")
	if resp.StatusCode != http.StatusOK || body != `{"providers":[]}` {
		t.Fatalf("expected empty providers array, got %d: %s", resp.StatusCode, body)
	}

	unauthResp, _ := doAPIRequest(t, app, http.MethodGet, "/api/v1/providers", "", "")
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without api key, got %d", unauthResp.StatusCode)
	}
}

func TestNotificationProviderAdminPutValidationAndResponse(t *testing.T) {
	invalidBodies := []struct {
		name string
		body string
	}{
		{"malformed", `{"from_email":`},
		{"unknown field", `{"from_email":"from@example.org","from_name":"NGO","extra":"x"}`},
		{"missing from email", `{"from_name":"NGO"}`},
		{"invalid from email", `{"from_email":"not-an-email","from_name":"NGO"}`},
		{"display name email", `{"from_email":"NGO <from@example.org>","from_name":"NGO"}`},
		{"missing from name", `{"from_email":"from@example.org"}`},
		{"long from name", `{"from_email":"from@example.org","from_name":"` + strings.Repeat("a", 101) + `"}`},
		{"long api key", `{"api_key":"` + strings.Repeat("k", 513) + `","from_email":"from@example.org","from_name":"NGO"}`},
	}
	for _, tc := range invalidBodies {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeProviderConfigRepo{}
			app := newProviderUnitApp(repo, &fakeProviderSender{msgID: "msg-1"})
			resp, body := doAPIRequest(t, app, http.MethodPut, "/api/v1/providers/sendgrid", providerUnitAPIKey, tc.body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", resp.StatusCode, body)
			}
			if repo.upsertCalls != 0 {
				t.Fatalf("expected repo not called, got %d calls", repo.upsertCalls)
			}
		})
	}

	secret := "SG.unit-secret-key-9101"
	repo := &fakeProviderConfigRepo{
		upsertResult: &domain.ProviderConfigSummary{
			Provider:         "sendgrid",
			APIKeyConfigured: true,
			APIKeyLast4:      "9101",
			FromEmail:        "from@example.org",
			FromName:         "NGO",
		},
	}
	app := newProviderUnitApp(repo, &fakeProviderSender{msgID: "msg-1"})
	body := `{"api_key":"  ` + secret + `  ","from_email":" from@example.org ","from_name":" NGO "}`
	resp, raw := doAPIRequest(t, app, http.MethodPut, "/api/v1/providers/sendgrid", providerUnitAPIKey, body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, raw)
	}
	if strings.Contains(raw, secret) {
		t.Fatalf("response leaked api key: %s", raw)
	}
	if repo.upsertTenantID != "tenant-1" || repo.upsertProvider != "sendgrid" {
		t.Fatalf("unexpected upsert target: tenant=%q provider=%q", repo.upsertTenantID, repo.upsertProvider)
	}
	if repo.upsertInput.APIKey != secret || repo.upsertInput.FromEmail != "from@example.org" || repo.upsertInput.FromName != "NGO" {
		t.Fatalf("unexpected upsert input: %+v", repo.upsertInput)
	}
	var summary domain.ProviderConfigSummary
	if err := json.Unmarshal([]byte(raw), &summary); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if summary.Provider != "sendgrid" || !summary.APIKeyConfigured || summary.APIKeyLast4 != "9101" {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	repo.upsertResult = &domain.ProviderConfigSummary{
		Provider:         "sendgrid",
		APIKeyConfigured: true,
		APIKeyLast4:      "9101",
		FromEmail:        "from@example.org",
		FromName:         "NGO",
	}
	resp, raw = doAPIRequest(t, app, http.MethodPut, "/api/v1/providers/sendgrid", providerUnitAPIKey,
		`{"from_email":"from@example.org","from_name":"NGO"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on update without key, got %d: %s", resp.StatusCode, raw)
	}
	if repo.upsertInput.APIKey != "" {
		t.Fatalf("expected empty api_key to be forwarded for preserve semantics, got %q", repo.upsertInput.APIKey)
	}
}

func TestNotificationProviderAdminPutErrors(t *testing.T) {
	validBody := `{"api_key":"SG.unit-secret-key-9101","from_email":"from@example.org","from_name":"NGO"}`
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
	}{
		{"api key required", repository.ErrProviderAPIKeyRequired, http.StatusBadRequest, "api_key is required"},
		{"encryption unavailable", repository.ErrEncryptionKeyUnavailable, http.StatusServiceUnavailable, "encryption unavailable"},
		{"generic error", errors.New("database write failed"), http.StatusInternalServerError, "failed to save provider configuration"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeProviderConfigRepo{upsertErr: tc.err}
			app := newProviderUnitApp(repo, &fakeProviderSender{msgID: "msg-1"})
			resp, body := doAPIRequest(t, app, http.MethodPut, "/api/v1/providers/sendgrid", providerUnitAPIKey, validBody)
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("expected %d, got %d: %s", tc.wantStatus, resp.StatusCode, body)
			}
			if !strings.Contains(body, tc.wantBody) {
				t.Fatalf("expected body to contain %q, got %s", tc.wantBody, body)
			}
			if strings.Contains(body, "SG.unit-secret-key-9101") {
				t.Fatalf("response leaked api key: %s", body)
			}
		})
	}
}

func TestNotificationProviderAdminTestSend(t *testing.T) {
	secret := "SG.unit-secret-key-9101"
	t.Run("success uses decrypted config", func(t *testing.T) {
		repo := &fakeProviderConfigRepo{
			getResult: &domain.TenantProviderConfig{
				ID:       "cfg-1",
				TenantID: "tenant-1",
				Provider: "sendgrid",
				Config: domain.ProviderConfig{
					APIKey:    secret,
					FromEmail: "from@example.org",
					FromName:  "NGO",
				},
			},
		}
		sender := &fakeProviderSender{msgID: "sg-msg-1"}
		app := newProviderUnitApp(repo, sender)

		resp, body := doAPIRequest(t, app, http.MethodPost, "/api/v1/providers/sendgrid/test", providerUnitAPIKey,
			`{"to":"employee@example.org"}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", resp.StatusCode, body)
		}
		if strings.Contains(body, secret) {
			t.Fatalf("response leaked api key: %s", body)
		}
		var got struct {
			Status    string `json:"status"`
			MessageID string `json:"message_id"`
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.Status != "sent" || got.MessageID != "sg-msg-1" {
			t.Fatalf("unexpected response: %+v", got)
		}
		if repo.getTenantID != "tenant-1" || repo.getProvider != "sendgrid" {
			t.Fatalf("unexpected get target: tenant=%q provider=%q", repo.getTenantID, repo.getProvider)
		}
		if len(sender.calls) != 1 {
			t.Fatalf("expected 1 send call, got %d", len(sender.calls))
		}
		call := sender.calls[0]
		if call.Cfg.APIKey != secret || call.Cfg.FromEmail != "from@example.org" {
			t.Fatalf("sender did not receive decrypted config: %+v", call.Cfg)
		}
		if len(call.Email.To) != 1 || call.Email.To[0] != "employee@example.org" || call.Email.Subject == "" {
			t.Fatalf("unexpected test email: %+v", call.Email)
		}
	})

	t.Run("not configured", func(t *testing.T) {
		repo := &fakeProviderConfigRepo{getErr: repository.ErrProviderConfigNotFound}
		sender := &fakeProviderSender{msgID: "sg-msg-1"}
		app := newProviderUnitApp(repo, sender)
		resp, body := doAPIRequest(t, app, http.MethodPost, "/api/v1/providers/sendgrid/test", providerUnitAPIKey,
			`{"to":"employee@example.org"}`)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422, got %d: %s", resp.StatusCode, body)
		}
		if !strings.Contains(body, "provider not configured") {
			t.Fatalf("unexpected body: %s", body)
		}
		if len(sender.calls) != 0 {
			t.Fatalf("expected sender not called, got %d", len(sender.calls))
		}
	})

	t.Run("configured row without api key", func(t *testing.T) {
		repo := &fakeProviderConfigRepo{
			getResult: &domain.TenantProviderConfig{
				ID:       "cfg-1",
				TenantID: "tenant-1",
				Provider: "sendgrid",
				Config:   domain.ProviderConfig{FromEmail: "from@example.org", FromName: "NGO"},
			},
		}
		sender := &fakeProviderSender{msgID: "sg-msg-1"}
		app := newProviderUnitApp(repo, sender)
		resp, body := doAPIRequest(t, app, http.MethodPost, "/api/v1/providers/sendgrid/test", providerUnitAPIKey,
			`{"to":"employee@example.org"}`)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422, got %d: %s", resp.StatusCode, body)
		}
		if len(sender.calls) != 0 {
			t.Fatalf("expected sender not called, got %d", len(sender.calls))
		}
	})

	validConfigRepo := func() *fakeProviderConfigRepo {
		return &fakeProviderConfigRepo{
			getResult: &domain.TenantProviderConfig{
				ID:       "cfg-1",
				TenantID: "tenant-1",
				Provider: "sendgrid",
				Config:   domain.ProviderConfig{APIKey: secret, FromEmail: "from@example.org", FromName: "NGO"},
			},
		}
	}

	for _, tc := range []struct {
		name string
		body string
	}{
		{"invalid to", `{"to":"not-an-email"}`},
		{"missing to", `{}`},
		{"unknown field", `{"to":"employee@example.org","extra":"x"}`},
		{"malformed", `{"to":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sender := &fakeProviderSender{msgID: "sg-msg-1"}
			app := newProviderUnitApp(validConfigRepo(), sender)
			resp, body := doAPIRequest(t, app, http.MethodPost, "/api/v1/providers/sendgrid/test", providerUnitAPIKey, tc.body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", resp.StatusCode, body)
			}
			if len(sender.calls) != 0 {
				t.Fatalf("expected sender not called, got %d", len(sender.calls))
			}
		})
	}

	t.Run("sender error redacts secret and truncates", func(t *testing.T) {
		senderErr := errors.New("sendgrid rejected key " + secret + " with " + strings.Repeat("x", 500))
		sender := &fakeProviderSender{err: senderErr}
		app := newProviderUnitApp(validConfigRepo(), sender)
		resp, body := doAPIRequest(t, app, http.MethodPost, "/api/v1/providers/sendgrid/test", providerUnitAPIKey,
			`{"to":"employee@example.org"}`)
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d: %s", resp.StatusCode, body)
		}
		if strings.Contains(body, secret) {
			t.Fatalf("response leaked api key: %s", body)
		}
		var got struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("unmarshal error response: %v", err)
		}
		if !strings.Contains(got.Error, "[redacted]") {
			t.Fatalf("expected redacted marker in error: %q", got.Error)
		}
		if len([]rune(got.Error)) > 200 {
			t.Fatalf("expected truncated error <= 200 runes, got %d: %q", len([]rune(got.Error)), got.Error)
		}
		if len(sender.calls) != 1 {
			t.Fatalf("expected 1 send call, got %d", len(sender.calls))
		}
	})

	t.Run("get config error is safe", func(t *testing.T) {
		repo := &fakeProviderConfigRepo{getErr: errors.New("decrypt failed for " + secret)}
		sender := &fakeProviderSender{msgID: "sg-msg-1"}
		app := newProviderUnitApp(repo, sender)
		resp, body := doAPIRequest(t, app, http.MethodPost, "/api/v1/providers/sendgrid/test", providerUnitAPIKey,
			`{"to":"employee@example.org"}`)
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d: %s", resp.StatusCode, body)
		}
		if strings.Contains(body, secret) || !strings.Contains(body, "failed to load provider configuration") {
			t.Fatalf("unexpected error body: %s", body)
		}
	})
}

func TestNotificationProviderAdminRoutesAbsentWithoutOption(t *testing.T) {
	app := api.NewRouter(nil, providerUnitTenantRepo{}, nil, nil, api.HealthChecks{})
	resp, _ := doAPIRequest(t, app, http.MethodGet, "/api/v1/providers", providerUnitAPIKey, "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when provider admin option not configured, got %d", resp.StatusCode)
	}
}

type providerListPayload struct {
	Providers []domain.ProviderConfigSummary `json:"providers"`
}
