package natsjs

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"ngo-notification/pkg/errs"
)

type fakeJS struct {
	jetstream.JetStream

	mu        sync.Mutex
	consumer  jetstream.Consumer
	err       error
	called    bool
	gotStream string
	gotConfig jetstream.ConsumerConfig
}

func (f *fakeJS) CreateOrUpdateConsumer(_ context.Context, stream string, cfg jetstream.ConsumerConfig) (jetstream.Consumer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.called = true
	f.gotStream = stream
	f.gotConfig = cfg
	if f.err != nil {
		return nil, f.err
	}
	return f.consumer, nil
}

func (f *fakeJS) snapshot() (bool, string, jetstream.ConsumerConfig) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.called, f.gotStream, f.gotConfig
}

type fakeConsumer struct {
	jetstream.Consumer

	mu            sync.Mutex
	handler       jetstream.MessageHandler
	optCount      int
	consumeErr    error
	consumeCalled chan struct{}
	consumeCtx    *fakeConsumeContext
}

func (c *fakeConsumer) Consume(handler jetstream.MessageHandler, opts ...jetstream.PullConsumeOpt) (jetstream.ConsumeContext, error) {
	c.mu.Lock()
	c.handler = handler
	c.optCount = len(opts)
	consumeErr := c.consumeErr
	c.mu.Unlock()

	if consumeErr != nil {
		return nil, consumeErr
	}

	ctx := &fakeConsumeContext{closed: make(chan struct{})}
	c.mu.Lock()
	c.consumeCtx = ctx
	c.mu.Unlock()

	select {
	case c.consumeCalled <- struct{}{}:
	default:
	}
	return ctx, nil
}

func (c *fakeConsumer) getHandler() jetstream.MessageHandler {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.handler
}

func (c *fakeConsumer) options() (int, *fakeConsumeContext) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.optCount, c.consumeCtx
}

type fakeConsumeContext struct {
	jetstream.ConsumeContext

	mu        sync.Mutex
	stopCalls int
	drain     int
	closed    chan struct{}
}

func (c *fakeConsumeContext) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopCalls++
}

func (c *fakeConsumeContext) Drain() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drain++
}

func (c *fakeConsumeContext) Closed() <-chan struct{} {
	return c.closed
}

func (c *fakeConsumeContext) stops() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopCalls
}

type fakeMsg struct {
	jetstream.Msg

	headers nats.Header
	data    []byte
	subject string
	ackErr  error
	nakErr  error
	termErr error

	mu   sync.Mutex
	ack  int
	nak  int
	term int
}

func (m *fakeMsg) Headers() nats.Header { return m.headers }
func (m *fakeMsg) Data() []byte         { return m.data }
func (m *fakeMsg) Subject() string      { return m.subject }

func (m *fakeMsg) Ack() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ack++
	return m.ackErr
}

func (m *fakeMsg) Nak() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nak++
	return m.nakErr
}

func (m *fakeMsg) Term() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.term++
	return m.termErr
}

func (m *fakeMsg) counts() (int, int, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ack, m.nak, m.term
}

func startConsume(t *testing.T, handle Handler) (*fakeJS, *fakeConsumer, context.CancelFunc, <-chan error) {
	t.Helper()

	fc := &fakeConsumer{consumeCalled: make(chan struct{}, 1)}
	js := &fakeJS{consumer: fc}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)

	go func() {
		errCh <- Consume(ctx, js, nil, handle)
	}()

	select {
	case <-fc.consumeCalled:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("consumer did not start")
	}

	return js, fc, cancel, errCh
}

func waitConsumeError(t *testing.T, errCh <-chan error) error {
	t.Helper()
	select {
	case err := <-errCh:
		return err
	case <-time.After(time.Second):
		t.Fatal("Consume did not return after cancel")
		return nil
	}
}

func TestConsume_AckTermNak(t *testing.T) {
	tests := []struct {
		name       string
		handlerErr error
		wantAck    int
		wantNak    int
		wantTerm   int
	}{
		{name: "success", handlerErr: nil, wantAck: 1},
		{name: "unauthorized is permanent", handlerErr: errs.ErrUnauthorized, wantTerm: 1},
		{name: "invalid payload is permanent", handlerErr: errs.ErrInvalidPayload, wantTerm: 1},
		{name: "transient error", handlerErr: errors.New("smtp down"), wantNak: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotKey string
			var gotBody []byte
			handle := func(_ context.Context, apiKey, idempotencyKey string, body []byte) error {
				gotKey = apiKey
				gotBody = append([]byte(nil), body...)
				return tt.handlerErr
			}

			js, fc, cancel, errCh := startConsume(t, handle)
			defer cancel()

			headers := nats.Header{}
			headers.Set("X-API-Key", "test-key")
			headers.Set("Idempotency-Key", "idem-1")
			msg := &fakeMsg{
				headers: headers,
				data:    []byte(`{"email":{"to":["a@b.c"]}}`),
				subject: "notifications.inbound.app1",
			}

			fc.getHandler()(msg)
			if gotKey != "test-key" {
				t.Fatalf("api key: got %q", gotKey)
			}
			if string(gotBody) != `{"email":{"to":["a@b.c"]}}` {
				t.Fatalf("body: got %q", gotBody)
			}

			ack, nak, term := msg.counts()
			if ack != tt.wantAck || nak != tt.wantNak || term != tt.wantTerm {
				t.Fatalf("counts: got ack=%d nak=%d term=%d, want ack=%d nak=%d term=%d",
					ack, nak, term, tt.wantAck, tt.wantNak, tt.wantTerm)
			}

			cancel()
			if err := waitConsumeError(t, errCh); !errors.Is(err, context.Canceled) {
				t.Fatalf("expected context.Canceled, got %v", err)
			}

			optCount, consumeCtx := fc.options()
			if optCount != 1 {
				t.Fatalf("expected ConsumeErrHandler option, got %d opts", optCount)
			}
			if consumeCtx == nil || consumeCtx.stops() != 1 {
				t.Fatalf("expected ConsumeContext.Stop once, got %+v", consumeCtx)
			}

			called, stream, cfg := js.snapshot()
			if !called {
				t.Fatal("expected CreateOrUpdateConsumer call")
			}
			if stream != StreamName {
				t.Fatalf("stream: got %q want %q", stream, StreamName)
			}
			if cfg.Durable != ConsumerName ||
				cfg.AckPolicy != jetstream.AckExplicitPolicy ||
				cfg.AckWait != 30*time.Second ||
				cfg.MaxDeliver != 5 ||
				len(cfg.FilterSubjects) != 1 ||
				cfg.FilterSubjects[0] != StreamSubject {
				t.Fatalf("unexpected consumer config: %+v", cfg)
			}
		})
	}
}

func TestConsume_AckFailureStillReturnsOnCancel(t *testing.T) {
	_, fc, cancel, errCh := startConsume(t, func(context.Context, string, string, []byte) error { return nil })
	msg := &fakeMsg{
		headers: nats.Header{},
		data:    []byte("x"),
		subject: "notifications.inbound.app1",
		ackErr:  errors.New("ack failed"),
	}

	fc.getHandler()(msg)
	cancel()
	if err := waitConsumeError(t, errCh); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	ack, _, _ := msg.counts()
	if ack != 1 {
		t.Fatalf("expected Ack attempt, got %d", ack)
	}
}

func TestConsume_TermErrorStillReturnsOnCancel(t *testing.T) {
	_, fc, cancel, errCh := startConsume(t, func(context.Context, string, string, []byte) error {
		return errs.ErrInvalidPayload
	})
	msg := &fakeMsg{
		headers: nats.Header{},
		data:    []byte("x"),
		subject: "notifications.inbound.app1",
		termErr: errors.New("term failed"),
	}

	fc.getHandler()(msg)
	cancel()
	if err := waitConsumeError(t, errCh); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	_, _, term := msg.counts()
	if term != 1 {
		t.Fatalf("expected Term attempt, got %d", term)
	}
}

func TestConsume_NakErrorStillReturnsOnCancel(t *testing.T) {
	_, fc, cancel, errCh := startConsume(t, func(context.Context, string, string, []byte) error {
		return errors.New("smtp down")
	})
	msg := &fakeMsg{
		headers: nats.Header{},
		data:    []byte("x"),
		subject: "notifications.inbound.app1",
		nakErr:  errors.New("nak failed"),
	}

	fc.getHandler()(msg)
	cancel()
	if err := waitConsumeError(t, errCh); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	_, nak, _ := msg.counts()
	if nak != 1 {
		t.Fatalf("expected Nak attempt, got %d", nak)
	}
}

func TestConsume_CreateConsumerError(t *testing.T) {
	js := &fakeJS{err: errors.New("consumer create failed")}

	err := Consume(context.Background(), js, nil, func(context.Context, string, string, []byte) error { return nil })
	if err == nil || !errors.Is(err, js.err) {
		t.Fatalf("expected create error, got %v", err)
	}
}

func TestConsume_ConsumerError(t *testing.T) {
	fc := &fakeConsumer{consumeErr: errors.New("consume failed")}
	js := &fakeJS{consumer: fc}

	err := Consume(context.Background(), js, nil, func(context.Context, string, string, []byte) error { return nil })
	if err == nil || !errors.Is(err, fc.consumeErr) {
		t.Fatalf("expected consume error, got %v", err)
	}
}

func TestConnect_InvalidURL(t *testing.T) {
	if _, err := Connect("://bad-url", "test"); err == nil {
		t.Fatal("expected connect error for invalid URL")
	}
}

func TestClientClose_NilSafe(t *testing.T) {
	var nilClient *Client
	nilClient.Close()
	(&Client{}).Close()
}
