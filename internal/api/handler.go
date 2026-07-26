package api

import (
    "time"

    "github.com/gofiber/fiber/v2"
    "github.com/ronaldo/notification-svc/internal/api/ctxkey"
    "github.com/ronaldo/notification-svc/internal/domain"
    "github.com/ronaldo/notification-svc/internal/engine"
    "github.com/ronaldo/notification-svc/internal/repository"
)

type Handler struct {
    engine       *engine.Engine
    emailLogRepo repository.EmailLogRepository
}

func NewHandler(engine *engine.Engine, emailLogRepo repository.EmailLogRepository) *Handler {
    return &Handler{
        engine:       engine,
        emailLogRepo: emailLogRepo,
    }
}

func (h *Handler) Send(c *fiber.Ctx) error {
    var req SendRequest
    if err := c.BodyParser(&req); err != nil {
        return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
            Error: "invalid request body",
        })
    }

    if len(req.To) == 0 || req.Subject == "" {
        return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
            Error: "to and subject are required",
        })
    }

    tenant, ok := c.UserContext().Value(ctxkey.Tenant).(*domain.Tenant)
    if !ok {
        return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{
            Error: "tenant not found in context",
        })
    }

    if req.FromName == "" {
        req.FromName = tenant.Name
    }

    email := &domain.Email{
        TenantID:     tenant.ID,
        To:           req.To,
        Cc:           req.Cc,
        Bcc:          req.Bcc,
        Subject:      req.Subject,
        PlainBody:    req.PlainBody,
        HTMLBody:     req.HTMLBody,
        TemplateID:   req.TemplateID,
        TemplateData: req.TemplateData,
        Provider:     req.Provider,
        CreatedAt:    time.Now(),
    }

    result, err := h.engine.Send(c.UserContext(), email)
    if err != nil {
        return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{
            Error: err.Error(),
        })
    }

    return c.Status(fiber.StatusOK).JSON(SendResponse{
        Status:    "accepted",
        MessageID: result.MessageID,
        Provider:  result.Provider,
    })
}

func (h *Handler) GetStatus(c *fiber.Ctx) error {
    messageID := c.Params("id")
    if messageID == "" {
        return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
            Error: "message_id is required",
        })
    }

    elog, err := h.emailLogRepo.FindByMessageID(c.UserContext(), messageID)
    if err != nil {
        return c.Status(fiber.StatusNotFound).JSON(ErrorResponse{
            Error: "email not found",
        })
    }

    return c.Status(fiber.StatusOK).JSON(StatusResponse{
        Status:    string(elog.Status),
        MessageID: elog.MessageID,
    })
}

func (h *Handler) WebhookSendGrid(c *fiber.Ctx) error {
    var events []map[string]interface{}
    if err := c.BodyParser(&events); err != nil {
        return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
            Error: "invalid webhook payload",
        })
    }

    for _, event := range events {
        emailEvent, _ := event["event"].(string)
        toEmail, _ := event["email"].(string)
        sgEventID, _ := event["sg_event_id"].(string)

        var status domain.EmailLogStatus
        switch emailEvent {
        case "delivered":
            status = domain.EmailLogDelivered
        case "bounce":
            status = domain.EmailLogBounce
        case "dropped":
            status = domain.EmailLogDrop
        case "deferred":
            status = domain.EmailLogDeferred
        case "open":
            status = domain.EmailLogOpen
        case "click":
            status = domain.EmailLogClick
        case "spam_report":
            status = domain.EmailLogSpam
        default:
            continue
        }

        if sgEventID != "" {
            if err := h.emailLogRepo.UpdateStatus(c.UserContext(), sgEventID, status, event); err != nil {
                continue
            }
        }

        _ = toEmail
    }

    return c.SendStatus(fiber.StatusOK)
}

func HealthCheck(c *fiber.Ctx) error {
    return c.JSON(fiber.Map{
        "status": "ok",
    })
}
