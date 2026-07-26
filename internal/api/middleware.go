package api

import (
    "context"
    "log/slog"
    "time"

    "github.com/gofiber/fiber/v2"
    "github.com/google/uuid"
    "github.com/ronaldo/notification-svc/internal/api/ctxkey"
    "github.com/ronaldo/notification-svc/internal/repository"
)

func RequestIDMiddleware(c *fiber.Ctx) error {
    reqID := c.Get("X-Request-ID")
    if reqID == "" {
        reqID = uuid.New().String()
    }

    ctx := context.WithValue(c.UserContext(), ctxkey.RequestID, reqID)
    c.SetUserContext(ctx)
    c.Set("X-Request-ID", reqID)

    return c.Next()
}

func LoggerMiddleware(c *fiber.Ctx) error {
    start := time.Now()

    reqID, _ := c.UserContext().Value(ctxkey.RequestID).(string)
    log := slog.With("request_id", reqID)
    log.InfoContext(c.UserContext(), "request started",
        "method", c.Method(),
        "path", c.Path(),
    )

    err := c.Next()

    log.InfoContext(c.UserContext(), "request completed",
        "method", c.Method(),
        "path", c.Path(),
        "status", c.Response().StatusCode(),
        "duration", time.Since(start).String(),
    )

    return err
}

func AuthMiddleware(tenantRepo repository.TenantRepository) fiber.Handler {
    return func(c *fiber.Ctx) error {
        apiKey := c.Get("X-API-Key")
        if apiKey == "" {
            return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{
                Error: "missing X-API-Key header",
            })
        }

        tenant, err := tenantRepo.FindByAPIKey(c.UserContext(), apiKey)
        if err != nil {
            return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{
                Error: "invalid API key",
            })
        }

        if !tenant.IsActive {
            return c.Status(fiber.StatusForbidden).JSON(ErrorResponse{
                Error: "tenant is inactive",
            })
        }

        ctx := context.WithValue(c.UserContext(), ctxkey.Tenant, tenant)
        ctx = context.WithValue(ctx, ctxkey.TenantID, tenant.ID)
        c.SetUserContext(ctx)

        return c.Next()
    }
}
