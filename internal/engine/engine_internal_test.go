package engine

import (
	"errors"
	"testing"
	"time"

	"ngo-notification/internal/provider"
)

func TestNew_DefaultTimeoutAndOption(t *testing.T) {
	eng := New(nil, nil, nil, nil)
	if eng.defaultTimeout != 30*time.Second {
		t.Fatalf("default timeout: got %v", eng.defaultTimeout)
	}

	eng = New(nil, nil, nil, nil, WithTimeout(5*time.Second))
	if eng.defaultTimeout != 5*time.Second {
		t.Fatalf("WithTimeout: got %v", eng.defaultTimeout)
	}
}

func TestNextBackoff(t *testing.T) {
	tests := []struct {
		retry int
		want  time.Duration
	}{
		{retry: 1, want: 30 * time.Second},
		{retry: 2, want: 5 * time.Minute},
		{retry: 3, want: time.Hour},
		{retry: 100, want: time.Hour},
	}
	for _, tt := range tests {
		if got := nextBackoff(tt.retry); got != tt.want {
			t.Fatalf("nextBackoff(%d): got %v want %v", tt.retry, got, tt.want)
		}
	}
}

func TestProviderRetryDelay(t *testing.T) {
	fallback := 30 * time.Second
	if got := providerRetryDelay(errors.New("boom"), fallback); got != fallback {
		t.Fatalf("fallback: got %v want %v", got, fallback)
	}
	rl := &provider.RateLimitError{Provider: "sendgrid", RetryAfter: 5 * time.Second}
	if got := providerRetryDelay(rl, fallback); got != 5*time.Second {
		t.Fatalf("rate limit: got %v want 5s", got)
	}
}
