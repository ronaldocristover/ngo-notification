package natsjs

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"ngo-notification/pkg/errs"
)

func TestPermanentClassification(t *testing.T) {
	if !intakePermanent(errs.ErrUnauthorized) || !intakePermanent(errs.ErrInvalidPayload) {
		t.Fatal("expected permanent")
	}
	if intakePermanent(errors.New("smtp down")) {
		t.Fatal("transient should not be permanent")
	}
}

func intakePermanent(err error) bool {
	return errors.Is(err, errs.ErrUnauthorized) || errors.Is(err, errs.ErrInvalidPayload)
}

func TestHandlerContract(t *testing.T) {
	var mu sync.Mutex
	var gotKey string
	var gotBody []byte
	h := Handler(func(_ context.Context, apiKey, idempotencyKey string, body []byte) error {
		mu.Lock()
		defer mu.Unlock()
		gotKey, gotBody = apiKey, append([]byte(nil), body...)
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := h(ctx, "dev-notify-key", "idem-1", []byte(`{"email":{"to":["a@b.c"],"template_id":"local-welcome-en"}}`)); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotKey != "dev-notify-key" || len(gotBody) == 0 {
		t.Fatalf("%q %s", gotKey, gotBody)
	}
}
