package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbeHealthURL(t *testing.T) {
	t.Run("healthy", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		if err := probeHealthURL(srv.URL); err != nil {
			t.Fatalf("probeHealthURL() = %v, want nil", err)
		}
	})

	t.Run("unhealthy", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv.Close()

		if err := probeHealthURL(srv.URL); err == nil {
			t.Fatal("probeHealthURL() = nil, want error")
		}
	})
}
