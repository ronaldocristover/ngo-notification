package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
)

type fakeRateLimiter struct {
	mu     sync.Mutex
	counts map[string]int
	err    error
}

func newFakeRateLimiter() *fakeRateLimiter {
	return &fakeRateLimiter{counts: make(map[string]int)}
}

func (l *fakeRateLimiter) Allow(_ context.Context, bucket string, limit int, _ time.Duration, _ time.Time) (bool, time.Duration, error) {
	if l.err != nil {
		return false, 0, l.err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.counts[bucket]++
	if l.counts[bucket] > limit {
		return false, time.Second, nil
	}
	return true, 0, nil
}

func (l *fakeRateLimiter) Count(_ context.Context, bucket string, _ time.Duration, _ time.Time) (int, error) {
	if l.err != nil {
		return 0, l.err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.counts[bucket], nil
}

func doInternalRequest(t *testing.T, app *fiber.App, headers map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, string(raw)
}

func TestRateLimitMiddleware(t *testing.T) {
	limiter := newFakeRateLimiter()
	app := fiber.New()
	app.Get("/", rateLimitMiddleware(limiter, 2, time.Minute), func(c *fiber.Ctx) error {
		return c.SendStatus(http.StatusOK)
	})

	for i := 0; i < 2; i++ {
		resp, raw := doInternalRequest(t, app, map[string]string{"X-API-Key": "key-a"})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d: expected 200, got %d: %s", i, resp.StatusCode, raw)
		}
	}
	resp, raw := doInternalRequest(t, app, map[string]string{"X-API-Key": "key-a"})
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d: %s", resp.StatusCode, raw)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header")
	}
	resp, raw = doInternalRequest(t, app, map[string]string{"X-API-Key": "key-b"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("different key: expected 200, got %d: %s", resp.StatusCode, raw)
	}
}

func TestRateLimitMiddleware_DisabledAndFailOpen(t *testing.T) {
	app := fiber.New()
	app.Get("/", rateLimitMiddleware(nil, 1, time.Minute), func(c *fiber.Ctx) error {
		return c.SendStatus(http.StatusOK)
	})
	for i := 0; i < 3; i++ {
		resp, _ := doInternalRequest(t, app, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("disabled middleware: expected 200, got %d", resp.StatusCode)
		}
	}

	limiter := newFakeRateLimiter()
	limiter.err = errors.New("db down")
	failOpenApp := fiber.New()
	failOpenApp.Get("/", rateLimitMiddleware(limiter, 1, time.Minute), func(c *fiber.Ctx) error {
		return c.SendStatus(http.StatusOK)
	})
	resp, raw := doInternalRequest(t, failOpenApp, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fail-open: expected 200, got %d: %s", resp.StatusCode, raw)
	}
}

func TestAuthFailureMiddleware(t *testing.T) {
	limiter := newFakeRateLimiter()
	app := fiber.New()
	app.Get("/", authFailureMiddleware(limiter, 2, time.Minute), func(c *fiber.Ctx) error {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "invalid"})
	})

	for i := 0; i < 2; i++ {
		resp, raw := doInternalRequest(t, app, nil)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("failure %d: expected 401, got %d: %s", i, resp.StatusCode, raw)
		}
	}
	resp, raw := doInternalRequest(t, app, nil)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after failures, got %d: %s", resp.StatusCode, raw)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header")
	}
}

func TestAuthFailureMiddleware_DisabledAndCountError(t *testing.T) {
	app := fiber.New()
	app.Get("/", authFailureMiddleware(nil, 1, time.Minute), func(c *fiber.Ctx) error {
		return c.SendStatus(http.StatusUnauthorized)
	})
	resp, _ := doInternalRequest(t, app, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled: expected 401, got %d", resp.StatusCode)
	}

	limiter := newFakeRateLimiter()
	limiter.err = errors.New("db down")
	failApp := fiber.New()
	failApp.Get("/", authFailureMiddleware(limiter, 1, time.Minute), func(c *fiber.Ctx) error {
		return c.SendStatus(http.StatusUnauthorized)
	})
	resp, _ = doInternalRequest(t, failApp, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("limiter error: expected 401, got %d", resp.StatusCode)
	}
}
