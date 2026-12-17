package natsjs

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

type fakeStreamJS struct {
	jetstream.JetStream

	mu     sync.Mutex
	called bool
	cfg    jetstream.StreamConfig
	err    error
}

func (f *fakeStreamJS) CreateOrUpdateStream(_ context.Context, cfg jetstream.StreamConfig) (jetstream.Stream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.called = true
	f.cfg = cfg
	if f.err != nil {
		return nil, f.err
	}
	return nil, nil
}

func TestEnsureStream(t *testing.T) {
	js := &fakeStreamJS{}
	client := &Client{JS: js}

	if err := client.EnsureStream(context.Background()); err != nil {
		t.Fatalf("EnsureStream: %v", err)
	}

	js.mu.Lock()
	defer js.mu.Unlock()
	if !js.called {
		t.Fatal("expected CreateOrUpdateStream call")
	}
	if js.cfg.Name != StreamName ||
		len(js.cfg.Subjects) != 1 ||
		js.cfg.Subjects[0] != StreamSubject ||
		js.cfg.Retention != jetstream.LimitsPolicy ||
		js.cfg.Storage != jetstream.FileStorage ||
		js.cfg.MaxAge != 7*24*time.Hour {
		t.Fatalf("unexpected stream config: %+v", js.cfg)
	}
}

func TestEnsureStream_Error(t *testing.T) {
	wantErr := errors.New("stream failed")
	client := &Client{JS: &fakeStreamJS{err: wantErr}}

	if err := client.EnsureStream(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("expected stream error, got %v", err)
	}
}
