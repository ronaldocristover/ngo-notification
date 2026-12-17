package api_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"ngo-notification/internal/api"
	"ngo-notification/internal/api/ctxkey"
	"ngo-notification/internal/domain"
)

type middlewareTenantRepo struct {
	tenant *domain.Tenant
	err    error
}

func (r *middlewareTenantRepo) FindByAPIKey(context.Context, string) (*domain.Tenant, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.tenant, nil
}

func (r *middlewareTenantRepo) GetProviderConfigs(context.Context, string) ([]domain.TenantProviderConfig, error) {
	return nil, nil
}

func doMiddlewareRequest(t *testing.T, app *fiber.App, method, path string, headers map[string]string) (*http.Response, string) {
	t.Helper()

	req, err := http.NewRequest(method, path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp, string(raw)
}

func TestRequestIDMiddleware_GeneratesAndEchoes(t *testing.T) {
	app := fiber.New()
	app.Use(api.RequestIDMiddleware)
	app.Get("/id", func(c *fiber.Ctx) error {
		id, _ := c.UserContext().Value(ctxkey.RequestID).(string)
		return c.SendString(id)
	})

	resp, body := doMiddlewareRequest(t, app, http.MethodGet, "/id", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if body == "" {
		t.Fatal("expected generated request id in context")
	}
	if got := resp.Header.Get("X-Request-ID"); got != body {
		t.Fatalf("header %q does not match context %q", got, body)
	}

	resp, body = doMiddlewareRequest(t, app, http.MethodGet, "/id", map[string]string{"X-Request-ID": "fixed-id"})
	if body != "fixed-id" {
		t.Fatalf("expected provided request id, got %q", body)
	}
	if got := resp.Header.Get("X-Request-ID"); got != "fixed-id" {
		t.Fatalf("expected echoed header, got %q", got)
	}
}

func TestLoggerMiddleware_LogsRequest(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() {
		slog.SetDefault(old)
	})

	app := fiber.New()
	app.Use(api.RequestIDMiddleware)
	app.Use(api.LoggerMiddleware)
	app.Get("/log", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"ok": true})
	})

	resp, _ := doMiddlewareRequest(t, app, http.MethodGet, "/log", map[string]string{"X-Request-ID": "req-1"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	out := buf.String()
	for _, want := range []string{
		`"msg":"request started"`,
		`"msg":"request completed"`,
		`"request_id":"req-1"`,
		`"method":"GET"`,
		`"path":"/log"`,
		`"status":200`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("log missing %q:\n%s", want, out)
		}
	}
}

func TestAuthMiddleware_MissingKey(t *testing.T) {
	app := fiber.New()
	app.Use(api.AuthMiddleware(&middlewareTenantRepo{}))
	app.Get("/protected", func(c *fiber.Ctx) error { return c.SendStatus(http.StatusOK) })

	resp, body := doMiddlewareRequest(t, app, http.MethodGet, "/protected", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}
	if !strings.Contains(body, "missing X-API-Key header") {
		t.Fatalf("unexpected body: %s", body)
	}
}

func TestAuthMiddleware_InvalidKey(t *testing.T) {
	app := fiber.New()
	app.Use(api.AuthMiddleware(&middlewareTenantRepo{err: context.Canceled}))
	app.Get("/protected", func(c *fiber.Ctx) error { return c.SendStatus(http.StatusOK) })

	resp, body := doMiddlewareRequest(t, app, http.MethodGet, "/protected", map[string]string{"X-API-Key": "bad"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}
	if !strings.Contains(body, "invalid API key") {
		t.Fatalf("unexpected body: %s", body)
	}
}

func TestAuthMiddleware_InactiveTenant(t *testing.T) {
	app := fiber.New()
	app.Use(api.AuthMiddleware(&middlewareTenantRepo{
		tenant: &domain.Tenant{ID: "t1", APIKey: "key", IsActive: false},
	}))
	app.Get("/protected", func(c *fiber.Ctx) error { return c.SendStatus(http.StatusOK) })

	resp, body := doMiddlewareRequest(t, app, http.MethodGet, "/protected", map[string]string{"X-API-Key": "key"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", resp.StatusCode)
	}
	if !strings.Contains(body, "tenant is inactive") {
		t.Fatalf("unexpected body: %s", body)
	}
}

func TestAuthMiddleware_ActiveTenantPopulatesContext(t *testing.T) {
	tenant := &domain.Tenant{ID: "t1", APIKey: "key", IsActive: true}
	app := fiber.New()
	app.Use(api.AuthMiddleware(&middlewareTenantRepo{tenant: tenant}))
	app.Get("/protected", func(c *fiber.Ctx) error {
		gotTenant, _ := c.UserContext().Value(ctxkey.Tenant).(*domain.Tenant)
		gotID, _ := c.UserContext().Value(ctxkey.TenantID).(string)
		return c.JSON(fiber.Map{
			"tenant":    gotTenant.ID,
			"tenant_id": gotID,
		})
	})

	resp, body := doMiddlewareRequest(t, app, http.MethodGet, "/protected", map[string]string{"X-API-Key": "key"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `"tenant":"t1"`) || !strings.Contains(body, `"tenant_id":"t1"`) {
		t.Fatalf("unexpected body: %s", body)
	}
}
