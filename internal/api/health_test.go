package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v2"
	"ngo-notification/internal/api"
)

type healthResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

func TestHealthHandler(t *testing.T) {
	ok := func(context.Context) error { return nil }
	fail := func(context.Context) error { return errors.New("dependency down") }

	tests := []struct {
		name         string
		checks       api.HealthChecks
		wantStatus   int
		wantState    string
		wantDatabase string
		wantNATS     string
	}{
		{
			name:         "all dependencies up",
			checks:       api.HealthChecks{Database: ok, NATS: ok},
			wantStatus:   http.StatusOK,
			wantState:    "ok",
			wantDatabase: "up",
			wantNATS:     "up",
		},
		{
			name:         "database down",
			checks:       api.HealthChecks{Database: fail, NATS: ok},
			wantStatus:   http.StatusServiceUnavailable,
			wantState:    "unavailable",
			wantDatabase: "down",
			wantNATS:     "up",
		},
		{
			name:         "nats down",
			checks:       api.HealthChecks{Database: ok, NATS: fail},
			wantStatus:   http.StatusServiceUnavailable,
			wantState:    "unavailable",
			wantDatabase: "up",
			wantNATS:     "down",
		},
		{
			name:         "nats not configured",
			checks:       api.HealthChecks{Database: ok},
			wantStatus:   http.StatusOK,
			wantState:    "ok",
			wantDatabase: "up",
			wantNATS:     "disabled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := fiber.New()
			app.Get("/health", api.NewHealthHandler(tt.checks))

			req, err := http.NewRequest(http.MethodGet, "/health", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.wantStatus)
			}

			var body healthResponse
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if body.Status != tt.wantState {
				t.Errorf("body status = %q, want %q", body.Status, tt.wantState)
			}
			if body.Checks["database"] != tt.wantDatabase {
				t.Errorf("database = %q, want %q", body.Checks["database"], tt.wantDatabase)
			}
			if body.Checks["nats"] != tt.wantNATS {
				t.Errorf("nats = %q, want %q", body.Checks["nats"], tt.wantNATS)
			}
		})
	}
}
