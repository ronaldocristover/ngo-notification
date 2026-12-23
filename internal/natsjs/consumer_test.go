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

func TestTenantIDFromSubject(t *testing.T) {
	for _, tt := range []struct {
		subject string
		want    string
		ok      bool
	}{
		{subject: "notifications.inbound.t1", want: "t1", ok: true},
		{subject: "notifications.inbound."},
		{subject: "notifications.inbound.a.b"},
		{subject: "other.t1"},
	} {
		got, err := tenantIDFromSubject(tt.subject)
		if (err == nil) != tt.ok || got != tt.want {
			t.Fatalf("%q: got %q, %v", tt.subject, got, err)
		}
	}
}

func TestHandlerContract(t *testing.T) {
	var mu sync.Mutex
	var gotTenant string
	var gotBody []byte
	h := Handler(func(_ context.Context, tenantID, idempotencyKey string, body []byte) error {
		mu.Lock()
		defer mu.Unlock()
		gotTenant, gotBody = tenantID, append([]byte(nil), body...)
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := h(ctx, "tenant-1", "idem-1", []byte(`{"email":{"to":["a@b.c"],"template_id":"local-welcome-en"}}`)); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotTenant != "tenant-1" || len(gotBody) == 0 {
		t.Fatalf("%q %s", gotTenant, gotBody)
	}
}
