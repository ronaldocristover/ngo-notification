package api

import (
	"context"
	"time"

	"github.com/gofiber/fiber/v2"
)

const healthCheckTimeout = 2 * time.Second

type HealthChecks struct {
	Database func(ctx context.Context) error
	NATS     func(ctx context.Context) error
}

func NewHealthHandler(checks HealthChecks) fiber.Handler {
	return func(c *fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.UserContext(), healthCheckTimeout)
		defer cancel()

		database := "down"
		if checks.Database != nil && checks.Database(ctx) == nil {
			database = "up"
		}

		natsStatus := "disabled"
		if checks.NATS != nil {
			natsStatus = "down"
			if checks.NATS(ctx) == nil {
				natsStatus = "up"
			}
		}

		status := "ok"
		code := fiber.StatusOK
		if database != "up" || natsStatus == "down" {
			status = "unavailable"
			code = fiber.StatusServiceUnavailable
		}

		return c.Status(code).JSON(fiber.Map{
			"status": status,
			"checks": fiber.Map{
				"database": database,
				"nats":     natsStatus,
			},
		})
	}
}
