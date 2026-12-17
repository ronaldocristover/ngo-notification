package api_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"ngo-notification/internal/api"
)

func newWebhookKey(t *testing.T) (*ecdsa.PrivateKey, string, string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	return priv, pemKey, base64.StdEncoding.EncodeToString(der)
}

func signWebhook(t *testing.T, priv *ecdsa.PrivateKey, body, timestamp string) string {
	t.Helper()
	payload := append([]byte(timestamp), []byte(body)...)
	sum := sha256.Sum256(payload)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, sum[:])
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return base64.StdEncoding.EncodeToString(sig)
}

func doWebhookRequest(t *testing.T, app *fiber.App, body, signature, timestamp string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "/webhooks/sendgrid", strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if signature != "" {
		req.Header.Set("X-Twilio-Email-Event-Webhook-Signature", signature)
	}
	if timestamp != "" {
		req.Header.Set("X-Twilio-Email-Event-Webhook-Timestamp", timestamp)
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
	return resp.StatusCode, string(raw)
}

func newSignedWebhookApp(t *testing.T, verifier *api.WebhookVerifier) (*fiber.App, *webhookRepo) {
	t.Helper()
	repo := &webhookRepo{}
	handler := api.NewHandler(nil, repo, nil, api.WithHandlerWebhookVerifier(verifier))
	app := fiber.New()
	app.Post("/webhooks/sendgrid", handler.WebhookSendGrid)
	return app, repo
}

func TestWebhookSignature_Valid(t *testing.T) {
	priv, pemKey, _ := newWebhookKey(t)
	verifier, err := api.NewWebhookVerifier(pemKey, 5*time.Minute, false)
	if err != nil {
		t.Fatalf("verifier: %v", err)
	}
	app, repo := newSignedWebhookApp(t, verifier)
	body := `[{"event":"delivered","email":"user@test.com","sg_event_id":"sg-1"}]`
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sig := signWebhook(t, priv, body, ts)

	status, raw := doWebhookRequest(t, app, body, sig, ts)
	if status != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", status, raw)
	}
	if len(repo.snapshot()) != 1 {
		t.Fatalf("expected 1 update, got %d", len(repo.snapshot()))
	}
}

func TestWebhookSignature_Base64PublicKey(t *testing.T) {
	priv, _, derBase64 := newWebhookKey(t)
	verifier, err := api.NewWebhookVerifier(derBase64, 5*time.Minute, false)
	if err != nil {
		t.Fatalf("verifier: %v", err)
	}
	app, _ := newSignedWebhookApp(t, verifier)
	body := `[]`
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sig := signWebhook(t, priv, body, ts)

	status, raw := doWebhookRequest(t, app, body, sig, ts)
	if status != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", status, raw)
	}
}

func TestWebhookSignature_InvalidAndMissing(t *testing.T) {
	priv, pemKey, _ := newWebhookKey(t)
	verifier, err := api.NewWebhookVerifier(pemKey, 5*time.Minute, false)
	if err != nil {
		t.Fatalf("verifier: %v", err)
	}
	app, _ := newSignedWebhookApp(t, verifier)
	body := `[{"event":"delivered","email":"user@test.com","sg_event_id":"sg-1"}]`
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	validSig := signWebhook(t, priv, body, ts)

	tests := []struct {
		name      string
		signature string
		timestamp string
	}{
		{name: "missing signature", signature: "", timestamp: ts},
		{name: "missing timestamp", signature: validSig, timestamp: ""},
		{name: "invalid signature", signature: base64.StdEncoding.EncodeToString([]byte("bad")), timestamp: ts},
		{name: "tampered body", signature: validSig, timestamp: ts},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reqBody := body
			if tt.name == "tampered body" {
				reqBody = strings.Replace(body, "delivered", "bounce", 1)
			}
			status, raw := doWebhookRequest(t, app, reqBody, tt.signature, tt.timestamp)
			if status != http.StatusUnauthorized {
				t.Fatalf("expected 401, got %d: %s", status, raw)
			}
		})
	}
}

func TestWebhookSignature_StaleTimestamp(t *testing.T) {
	priv, pemKey, _ := newWebhookKey(t)
	verifier, err := api.NewWebhookVerifier(pemKey, 5*time.Minute, false)
	if err != nil {
		t.Fatalf("verifier: %v", err)
	}
	app, _ := newSignedWebhookApp(t, verifier)
	body := `[]`
	ts := strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10)
	sig := signWebhook(t, priv, body, ts)

	status, raw := doWebhookRequest(t, app, body, sig, ts)
	if status != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", status, raw)
	}
}

func TestWebhookSignature_PublicKeyRequired(t *testing.T) {
	verifier, err := api.NewWebhookVerifier("", 5*time.Minute, false)
	if err != nil {
		t.Fatalf("verifier: %v", err)
	}
	app, _ := newSignedWebhookApp(t, verifier)
	status, raw := doWebhookRequest(t, app, `[]`, "", "")
	if status != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", status, raw)
	}
}

func TestWebhookSignature_AllowUnsignedAndInvalidKey(t *testing.T) {
	allow, err := api.NewWebhookVerifier("", 0, true)
	if err != nil {
		t.Fatalf("allow unsigned verifier: %v", err)
	}
	app, _ := newSignedWebhookApp(t, allow)
	status, raw := doWebhookRequest(t, app, `[]`, "", "")
	if status != http.StatusOK {
		t.Fatalf("expected 200 in unsigned mode, got %d: %s", status, raw)
	}

	if _, err := api.NewWebhookVerifier("not-a-valid-key", time.Minute, false); err == nil {
		t.Fatal("expected invalid public key error")
	}
}
