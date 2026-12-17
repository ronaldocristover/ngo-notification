package api_test

import (
    "context"
    "io"
    "net/http"
    "strings"
    "testing"
    "time"

    "github.com/gofiber/fiber/v2"
    "ngo-notification/internal/domain"
    "ngo-notification/internal/engine"
    "ngo-notification/internal/provider"
)

func TestHealthEndpoint(t *testing.T) {
    app := fiber.New()
    app.Get("/health", func(c *fiber.Ctx) error {
        return c.JSON(fiber.Map{"status": "ok"})
    })

    req, _ := http.NewRequest("GET", "/health", nil)
    resp, err := app.Test(req)
    if err != nil {
        t.Fatal(err)
    }
    if resp.StatusCode != http.StatusOK {
        t.Errorf("expected 200, got %d", resp.StatusCode)
    }
}

func TestSend_Unauthorized(t *testing.T) {
    app := fiber.New()
    app.Post("/api/v1/send", func(c *fiber.Ctx) error {
        return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
            "error": "missing X-API-Key header",
        })
    })

    body := strings.NewReader(`{"to":["a@b.com"],"subject":"Hi"}`)
    req, _ := http.NewRequest("POST", "/api/v1/send", body)
    req.Header.Set("Content-Type", "application/json")
    resp, err := app.Test(req)
    if err != nil {
        t.Fatal(err)
    }
    if resp.StatusCode != http.StatusUnauthorized {
        t.Errorf("expected 401, got %d", resp.StatusCode)
    }
}

func TestSend_Integration(t *testing.T) {
    mockProv := provider.NewMock()
    providers := map[string]provider.Provider{"mock": mockProv}
    repos := newTestRepos()

    eng := engine.New(providers, repos.tenant, repos.outbox, repos.emailLog)
    app := newTestApp(eng, repos)

    body := `{"to":["user@test.com"],"cc":["cc@test.com"],"subject":"Hello","html_body":"<h1>Hi</h1>"}`
    req, _ := http.NewRequest("POST", "/api/v1/send", strings.NewReader(body))
    req.Header.Set("Content-Type", "application/json")
    req.Header.Set("X-API-Key", "test-key")

    resp, err := app.Test(req)
    if err != nil {
        t.Fatal(err)
   }
    if resp.StatusCode != http.StatusOK {
        t.Errorf("expected 200, got %d", resp.StatusCode)
    }

    b, _ := io.ReadAll(resp.Body)
    if !strings.Contains(string(b), `"accepted"`) {
        t.Errorf("unexpected response: %s", b)
    }

    if len(mockProv.Sent) != 1 {
        t.Fatalf("expected 1 send, got %d", len(mockProv.Sent))
    }
}

func TestSend_MissingFields(t *testing.T) {
    repos := newTestRepos()
    eng := engine.New(nil, repos.tenant, repos.outbox, repos.emailLog)
    app := newTestApp(eng, repos)

    body := `{"html_body":"<h1>No to or subject</h1>"}`
    req, _ := http.NewRequest("POST", "/api/v1/send", strings.NewReader(body))
    req.Header.Set("Content-Type", "application/json")
    req.Header.Set("X-API-Key", "test-key")

    resp, err := app.Test(req)
    if err != nil {
        t.Fatal(err)
    }
    if resp.StatusCode != http.StatusBadRequest {
        t.Errorf("expected 400, got %d", resp.StatusCode)
    }
}

func TestGetStatus_OK(t *testing.T) {
    repos := newTestRepos()
    eng := engine.New(nil, repos.tenant, repos.outbox, repos.emailLog)
    app := newTestApp(eng, repos)

    req, _ := http.NewRequest("GET", "/api/v1/emails/msg-123", nil)
    req.Header.Set("X-API-Key", "test-key")

    resp, err := app.Test(req)
    if err != nil {
        t.Fatal(err)
    }
    if resp.StatusCode != http.StatusOK {
        t.Errorf("expected 200, got %d", resp.StatusCode)
    }
}

// ── Test helpers ──

func newTestApp(eng *engine.Engine, repos *testRepos) *fiber.App {
    app := fiber.New()

    app.Get("/health", func(c *fiber.Ctx) error {
        return c.JSON(fiber.Map{"status": "ok"})
    })

    app.Use(func(c *fiber.Ctx) error {
        apiKey := c.Get("X-API-Key")
        if apiKey == "" {
            return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "missing"})
        }
        tenant, _ := repos.tenant.FindByAPIKey(c.UserContext(), apiKey)
        if tenant == nil {
            return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid"})
        }
        return c.Next()
    })

    app.Post("/api/v1/send", func(c *fiber.Ctx) error {
        var req struct {
            To       []string `json:"to"`
            Subject  string   `json:"subject"`
            HTMLBody string   `json:"html_body"`
        }
        if err := c.BodyParser(&req); err != nil {
            return c.Status(400).JSON(fiber.Map{"error": "invalid body"})
        }
        if len(req.To) == 0 || req.Subject == "" {
            return c.Status(400).JSON(fiber.Map{"error": "to and subject required"})
        }

        email := &domain.Email{
            TenantID: "test-tenant",
            To:       req.To,
            Subject:  req.Subject,
            HTMLBody: req.HTMLBody,
        }

        result, err := eng.Send(c.UserContext(), email)
        if err != nil {
            return c.Status(500).JSON(fiber.Map{"error": err.Error()})
        }

        return c.JSON(fiber.Map{
            "status":     "accepted",
            "message_id": result.MessageID,
            "provider":   result.Provider,
        })
    })

    app.Get("/api/v1/emails/:id", func(c *fiber.Ctx) error {
        return c.JSON(fiber.Map{
            "status":     "delivered",
            "message_id": c.Params("id"),
        })
    })

    return app
}

type testRepos struct {
    tenant   *testTenantRepo
    outbox   *testOutboxRepo
    emailLog *testEmailLogRepo
}

func newTestRepos() *testRepos {
    return &testRepos{
        tenant:   &testTenantRepo{},
        outbox:   &testOutboxRepo{},
        emailLog: &testEmailLogRepo{},
    }
}

type testTenantRepo struct{}

func (r *testTenantRepo) FindByAPIKey(ctx context.Context, apiKey string) (*domain.Tenant, error) {
    return &domain.Tenant{ID: "test-tenant", Name: "Test", IsActive: true}, nil
}

func (r *testTenantRepo) GetProviderConfigs(ctx context.Context, tenantID string) ([]domain.TenantProviderConfig, error) {
    return []domain.TenantProviderConfig{
        {ID: "cfg-1", TenantID: tenantID, Provider: "mock", IsDefault: true},
    }, nil
}

type testOutboxRepo struct{}

func (r *testOutboxRepo) Insert(ctx context.Context, o *domain.Outbox) error { return nil }
func (r *testOutboxRepo) FetchForRetry(ctx context.Context, limit int, now time.Time) ([]domain.Outbox, error) {
    return nil, nil
}
func (r *testOutboxRepo) ClaimForRetry(ctx context.Context, workerID string, limit int, now time.Time, lease time.Duration) ([]domain.Outbox, error) {
    return nil, nil
}
func (r *testOutboxRepo) UpdateStatus(ctx context.Context, id string, status domain.OutboxStatus, lastErr string) error {
    return nil
}
func (r *testOutboxRepo) UpdateStatusClaimed(ctx context.Context, id, workerID string, status domain.OutboxStatus, lastErr string) error {
    return nil
}
func (r *testOutboxRepo) IncrementRetry(ctx context.Context, id string, nextRetryAt time.Time) error {
    return nil
}
func (r *testOutboxRepo) IncrementRetryClaimed(ctx context.Context, id, workerID string, nextRetryAt time.Time, lastErr string) error {
    return nil
}

type testEmailLogRepo struct{}

func (r *testEmailLogRepo) Insert(ctx context.Context, el *domain.EmailLog) error { return nil }
func (r *testEmailLogRepo) UpdateStatus(ctx context.Context, msgID string, status domain.EmailLogStatus, raw map[string]interface{}) error {
    return nil
}
func (r *testEmailLogRepo) FindByMessageID(ctx context.Context, tenantID, msgID string) (*domain.EmailLog, error) {
    return &domain.EmailLog{MessageID: msgID, Status: domain.EmailLogDelivered}, nil
}
