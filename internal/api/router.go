package api

import (
    "github.com/gofiber/fiber/v2"
    "github.com/gofiber/fiber/v2/middleware/recover"
    "github.com/ronaldo/notification-svc/internal/engine"
    "github.com/ronaldo/notification-svc/internal/repository"
)

func NewRouter(
    eng *engine.Engine,
    tenantRepo repository.TenantRepository,
    emailLogRepo repository.EmailLogRepository,
) *fiber.App {
    app := fiber.New(fiber.Config{
        AppName: "notification-svc",
    })

    app.Use(recover.New())
    app.Use(RequestIDMiddleware)
    app.Use(LoggerMiddleware)

    handler := NewHandler(eng, emailLogRepo)

    app.Get("/health", HealthCheck)

    apiGroup := app.Group("/api/v1", AuthMiddleware(tenantRepo))
    apiGroup.Post("/send", handler.Send)
    apiGroup.Get("/emails/:id", handler.GetStatus)

    webhookGroup := app.Group("/webhooks")
    webhookGroup.Post("/sendgrid", handler.WebhookSendGrid)

    return app
}
