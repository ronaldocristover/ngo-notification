package api

import (
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/intake"
	"ngo-notification/internal/repository"
)

func NewRouter(
	eng *engine.Engine,
	tenantRepo repository.TenantRepository,
	emailLogRepo repository.EmailLogRepository,
	proc *intake.Processor,
	healthChecks HealthChecks,
) *fiber.App {
	app := fiber.New(fiber.Config{
		AppName: "notification-svc",
	})

	app.Use(recover.New())
	app.Use(RequestIDMiddleware)
	app.Use(LoggerMiddleware)

	handler := NewHandler(eng, emailLogRepo, proc)

	app.Get("/health", NewHealthHandler(healthChecks))

	app.Post("/v1/notifications", handler.IntakeNotifications)

	apiGroup := app.Group("/api/v1", AuthMiddleware(tenantRepo))
	apiGroup.Post("/send", handler.Send)
	apiGroup.Get("/emails/:id", handler.GetStatus)

	webhookGroup := app.Group("/webhooks")
	webhookGroup.Post("/sendgrid", handler.WebhookSendGrid)

	return app
}
