package natsjs

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
)

func TestIntegration_EnsureStreamPublishConsume(t *testing.T) {
	url := os.Getenv("NATS_TEST_URL")
	if url == "" {
		t.Skip("NATS_TEST_URL not set; skipping NATS integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	client, err := Connect(url, "nats-test-"+uuid.NewString())
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	if err := client.EnsureStream(ctx); err != nil {
		t.Fatalf("EnsureStream: %v", err)
	}

	subject := "notifications.inbound.test-" + uuid.NewString()
	body := []byte(`{"email":{"to":["nats@test.com"],"template_id":"local-welcome-en"}}`)
	msg := &nats.Msg{
		Subject: subject,
		Header:  nats.Header{},
		Data:    body,
	}
	msg.Header.Set("Idempotency-Key", "nats-test-idem")
	if _, err := client.JS.PublishMsg(ctx, msg); err != nil {
		t.Fatalf("PublishMsg: %v", err)
	}

	type received struct {
		tenantID       string
		idempotencyKey string
		body           []byte
	}
	gotCh := make(chan received, 1)
	consumeCtx, consumeCancel := context.WithCancel(context.Background())
	defer consumeCancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- Consume(consumeCtx, client.JS, nil, func(_ context.Context, tenantID, idempotencyKey string, payload []byte) error {
			gotCh <- received{tenantID: tenantID, idempotencyKey: idempotencyKey, body: append([]byte(nil), payload...)}
			return nil
		})
	}()

	select {
	case got := <-gotCh:
		if got.tenantID != strings.TrimPrefix(subject, TenantSubjectPrefix) || got.idempotencyKey != "nats-test-idem" || string(got.body) != string(body) {
			t.Fatalf("unexpected message: %+v", got)
		}
	case <-time.After(5 * time.Second):
		consumeCancel()
		t.Fatal("timed out waiting for consumed message")
	}

	consumeCancel()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Consume did not return after cancel")
	}
}
