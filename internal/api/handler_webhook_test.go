package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v2"
	"ngo-notification/internal/api"
	"ngo-notification/internal/domain"
)

type webhookUpdate struct {
	messageID string
	status    domain.EmailLogStatus
	raw       map[string]interface{}
}

type webhookRepo struct {
	mu        sync.Mutex
	updates   []webhookUpdate
	updateErr error
}

func (r *webhookRepo) Insert(context.Context, *domain.EmailLog) error { return nil }

func (r *webhookRepo) UpdateStatus(_ context.Context, messageID string, status domain.EmailLogStatus, raw map[string]interface{}) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updates = append(r.updates, webhookUpdate{messageID: messageID, status: status, raw: raw})
	return r.updateErr
}

func (r *webhookRepo) FindByMessageID(context.Context, string, string) (*domain.EmailLog, error) {
	return nil, errors.New("not implemented")
}

func (r *webhookRepo) snapshot() []webhookUpdate {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]webhookUpdate(nil), r.updates...)
}

func newWebhookApp(repo *webhookRepo) *fiber.App {
	handler := api.NewHandler(nil, repo, nil, api.WithHandlerWebhookVerifier(api.AllowUnsignedWebhookVerifier()))
	app := fiber.New()
	app.Post("/webhooks/sendgrid", handler.WebhookSendGrid)
	return app
}

func TestWebhookSendGrid_InvalidPayload(t *testing.T) {
	repo := &webhookRepo{}
	app := newWebhookApp(repo)

	resp, raw := doAPIRequest(t, app, http.MethodPost, "/webhooks/sendgrid", "", "not-json")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", resp.StatusCode, raw)
	}
	if len(repo.snapshot()) != 0 {
		t.Fatal("expected no updates for invalid payload")
	}
}

func TestWebhookSendGrid_EventMapping(t *testing.T) {
	repo := &webhookRepo{}
	app := newWebhookApp(repo)

	events := []struct {
		event string
		want  domain.EmailLogStatus
	}{
		{"delivered", domain.EmailLogDelivered},
		{"bounce", domain.EmailLogBounce},
		{"dropped", domain.EmailLogDrop},
		{"deferred", domain.EmailLogDeferred},
		{"open", domain.EmailLogOpen},
		{"click", domain.EmailLogClick},
		{"spam_report", domain.EmailLogSpam},
	}

	payload := make([]map[string]interface{}, 0, len(events)+2)
	for _, ev := range events {
		payload = append(payload, map[string]interface{}{
			"event":       ev.event,
			"email":       "user@test.com",
			"sg_event_id": "id-" + ev.event,
		})
	}
	payload = append(payload,
		map[string]interface{}{"event": "processed", "email": "user@test.com", "sg_event_id": "id-unknown"},
		map[string]interface{}{"event": "delivered", "email": "user@test.com"},
	)

	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	resp, raw := doAPIRequest(t, app, http.MethodPost, "/webhooks/sendgrid", "", string(body))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, raw)
	}

	updates := repo.snapshot()
	if len(updates) != len(events) {
		t.Fatalf("expected %d updates, got %d: %+v", len(events), len(updates), updates)
	}
	got := make(map[string]domain.EmailLogStatus, len(updates))
	for _, update := range updates {
		got[update.messageID] = update.status
		if update.raw["event"] == nil {
			t.Fatalf("expected raw event to be stored, got %+v", update.raw)
		}
	}
	for _, ev := range events {
		if got["id-"+ev.event] != ev.want {
			t.Fatalf("event %s: got status %q want %q", ev.event, got["id-"+ev.event], ev.want)
		}
	}
	if _, ok := got["id-unknown"]; ok {
		t.Fatal("unknown event should not update email log")
	}
}

func TestWebhookSendGrid_EmptyArray(t *testing.T) {
	repo := &webhookRepo{}
	app := newWebhookApp(repo)

	resp, raw := doAPIRequest(t, app, http.MethodPost, "/webhooks/sendgrid", "", "[]")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, raw)
	}
	if len(repo.snapshot()) != 0 {
		t.Fatal("expected no updates")
	}
}

func TestWebhookSendGrid_UpdateErrorIsNonFatal(t *testing.T) {
	repo := &webhookRepo{updateErr: errors.New("db down")}
	app := newWebhookApp(repo)

	resp, raw := doAPIRequest(
		t, app, http.MethodPost, "/webhooks/sendgrid", "",
		`[{"event":"delivered","email":"user@test.com","sg_event_id":"id-1"}]`,
	)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, raw)
	}
	if len(repo.snapshot()) != 1 {
		t.Fatalf("expected update attempt, got %d", len(repo.snapshot()))
	}
}

func TestIntakeNotifications_NotConfigured(t *testing.T) {
	handler := api.NewHandler(nil, nil, nil)
	app := fiber.New()
	app.Post("/v1/notifications", handler.IntakeNotifications)

	resp, raw := doAPIRequest(t, app, http.MethodPost, "/v1/notifications", "key", `{}`)
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("expected 501, got %d: %s", resp.StatusCode, raw)
	}
}
