package provider_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sendgrid/rest"
	sg "github.com/sendgrid/sendgrid-go"
	"ngo-notification/internal/domain"
	"ngo-notification/internal/provider"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func withSendGridTransport(t *testing.T, fn roundTripFunc) {
	t.Helper()
	old := sg.DefaultClient
	sg.DefaultClient = &rest.Client{HTTPClient: &http.Client{Transport: fn}}
	t.Cleanup(func() {
		sg.DefaultClient = old
	})
}

func sendGridResponse(status int, body string, headers map[string][]string) *http.Response {
	header := make(http.Header, len(headers))
	for k, v := range headers {
		header[k] = v
	}
	return &http.Response{
		StatusCode: status,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestSendGridProvider_Name(t *testing.T) {
	if provider.NewSendGrid().Name() != "sendgrid" {
		t.Fatalf("unexpected name: %q", provider.NewSendGrid().Name())
	}
}

func TestSendGridProvider_SendSuccess(t *testing.T) {
	var gotReq *http.Request
	var gotBody string
	withSendGridTransport(t, func(req *http.Request) (*http.Response, error) {
		gotReq = req
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		gotBody = string(raw)
		return sendGridResponse(202, "", map[string][]string{
			"X-Message-Id": {"sg-123"},
		}), nil
	})

	p := provider.NewSendGrid()
	email := &domain.Email{
		TenantID:   "t1",
		To:         []string{"to@test.com"},
		Cc:         []string{"cc@test.com"},
		Bcc:        []string{"bcc@test.com"},
		Subject:    "Hello",
		HTMLBody:   "<p>hi</p>",
		PlainBody:  "plain",
		TemplateID: "d-123",
		TemplateData: map[string]interface{}{
			"first_name": "Ada",
		},
	}
	cfg := domain.ProviderConfig{
		APIKey:    "SG.test",
		FromEmail: "from@test.com",
		FromName:  "NGO",
	}

	id, err := p.Send(context.Background(), email, cfg)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if id != "sg-123" {
		t.Fatalf("message id: got %q", id)
	}
	if gotReq == nil {
		t.Fatal("expected HTTP request")
	}
	if gotReq.Method != http.MethodPost {
		t.Fatalf("method: got %s", gotReq.Method)
	}
	if gotReq.URL.String() != "https://api.sendgrid.com/v3/mail/send" {
		t.Fatalf("url: got %s", gotReq.URL.String())
	}
	if auth := gotReq.Header.Get("Authorization"); auth != "Bearer SG.test" {
		t.Fatalf("authorization: got %q", auth)
	}

	for _, want := range []string{
		`"email":"from@test.com"`,
		`"name":"NGO"`,
		`"subject":"Hello"`,
		`"email":"to@test.com"`,
		`"email":"cc@test.com"`,
		`"email":"bcc@test.com"`,
		`"template_id":"d-123"`,
		`"first_name":"Ada"`,
		`"type":"text/plain"`,
		`"value":"plain"`,
		`"type":"text/html"`,
		`"value":"\u003cp\u003ehi\u003c/p\u003e"`,
	} {
		if !strings.Contains(gotBody, want) {
			t.Fatalf("request body missing %q: %s", want, gotBody)
		}
	}
}

func TestSendGridProvider_FallsBackToResponseBody(t *testing.T) {
	withSendGridTransport(t, func(*http.Request) (*http.Response, error) {
		return sendGridResponse(http.StatusOK, "  fallback-id \n", nil), nil
	})

	id, err := provider.NewSendGrid().Send(
		context.Background(),
		&domain.Email{To: []string{"to@test.com"}, Subject: "Hello"},
		domain.ProviderConfig{APIKey: "SG.test", FromEmail: "from@test.com"},
	)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if id != "fallback-id" {
		t.Fatalf("message id: got %q", id)
	}
}

func TestSendGridProvider_UsesConfigTemplateID(t *testing.T) {
	var gotBody string
	withSendGridTransport(t, func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		gotBody = string(raw)
		return sendGridResponse(202, "", map[string][]string{"X-Message-Id": {"sg-1"}}), nil
	})

	_, err := provider.NewSendGrid().Send(
		context.Background(),
		&domain.Email{To: []string{"to@test.com"}, Subject: "Hello"},
		domain.ProviderConfig{APIKey: "SG.test", FromEmail: "from@test.com", TemplateID: "d-cfg"},
	)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !strings.Contains(gotBody, `"template_id":"d-cfg"`) {
		t.Fatalf("expected config template_id, body: %s", gotBody)
	}
}

func TestSendGridProvider_HTTPErrorStatus(t *testing.T) {
	withSendGridTransport(t, func(*http.Request) (*http.Response, error) {
		return sendGridResponse(http.StatusBadRequest, "bad request", nil), nil
	})

	_, err := provider.NewSendGrid().Send(
		context.Background(),
		&domain.Email{To: []string{"to@test.com"}, Subject: "Hello"},
		domain.ProviderConfig{APIKey: "SG.test", FromEmail: "from@test.com"},
	)
	if err == nil {
		t.Fatal("expected error for HTTP 400")
	}
	if !strings.Contains(err.Error(), "status 400") || !strings.Contains(err.Error(), "bad request") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSendGridProvider_TransportError(t *testing.T) {
	withSendGridTransport(t, func(*http.Request) (*http.Response, error) {
		return nil, errors.New("network down")
	})

	_, err := provider.NewSendGrid().Send(
		context.Background(),
		&domain.Email{To: []string{"to@test.com"}, Subject: "Hello"},
		domain.ProviderConfig{APIKey: "SG.test", FromEmail: "from@test.com"},
	)
	if err == nil || !strings.Contains(err.Error(), "network down") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSendGridProvider_RateLimit(t *testing.T) {
	withSendGridTransport(t, func(*http.Request) (*http.Response, error) {
		return sendGridResponse(http.StatusTooManyRequests, "slow down", map[string][]string{
			"Retry-After": {"7"},
		}), nil
	})

	_, err := provider.NewSendGrid().Send(
		context.Background(),
		&domain.Email{To: []string{"to@test.com"}, Subject: "Hello"},
		domain.ProviderConfig{APIKey: "SG.test", FromEmail: "from@test.com"},
	)
	var rateLimitErr *provider.RateLimitError
	if !errors.As(err, &rateLimitErr) {
		t.Fatalf("expected RateLimitError, got %v", err)
	}
	if rateLimitErr.Provider != "sendgrid" || rateLimitErr.RetryAfter != 7*time.Second {
		t.Fatalf("unexpected rate limit error: %+v", rateLimitErr)
	}
}

func TestSendGridProvider_RateLimitDefaultDelay(t *testing.T) {
	withSendGridTransport(t, func(*http.Request) (*http.Response, error) {
		return sendGridResponse(http.StatusTooManyRequests, "slow down", nil), nil
	})

	_, err := provider.NewSendGrid().Send(
		context.Background(),
		&domain.Email{To: []string{"to@test.com"}, Subject: "Hello"},
		domain.ProviderConfig{APIKey: "SG.test", FromEmail: "from@test.com"},
	)
	var rateLimitErr *provider.RateLimitError
	if !errors.As(err, &rateLimitErr) || rateLimitErr.RetryAfter != time.Minute {
		t.Fatalf("unexpected rate limit error: %v", err)
	}
}
