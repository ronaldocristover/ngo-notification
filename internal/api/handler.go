package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v2"
	"ngo-notification/internal/api/ctxkey"
	"ngo-notification/internal/domain"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/intake"
	"ngo-notification/internal/repository"
	"ngo-notification/pkg/errs"
)

const defaultHandlerIdempotencyTTL = 7 * 24 * time.Hour

type Handler struct {
	engine          *engine.Engine
	emailLogRepo    repository.EmailLogRepository
	intake          *intake.Processor
	idempotencyRepo repository.IdempotencyRepository
	idempotencyTTL  time.Duration
	webhookVerifier *WebhookVerifier
}

type HandlerOption func(*Handler)

func WithHandlerWebhookVerifier(verifier *WebhookVerifier) HandlerOption {
	return func(h *Handler) {
		h.webhookVerifier = verifier
	}
}

func WithHandlerIdempotency(repo repository.IdempotencyRepository, ttl time.Duration) HandlerOption {
	return func(h *Handler) {
		h.idempotencyRepo = repo
		h.idempotencyTTL = ttl
	}
}

func NewHandler(eng *engine.Engine, emailLogRepo repository.EmailLogRepository, proc *intake.Processor, opts ...HandlerOption) *Handler {
	h := &Handler{
		engine:       eng,
		emailLogRepo: emailLogRepo,
		intake:       proc,
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

func (h *Handler) Send(c *fiber.Ctx) error {
	rawBody := c.Body()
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

	ctx := c.UserContext()
	idempotencyKey := c.Get("Idempotency-Key")
	if idempotencyKey != "" && h.idempotencyRepo != nil {
		requestHash := sha256Hex(rawBody)
		ttl := h.idempotencyTTL
		if ttl <= 0 {
			ttl = defaultHandlerIdempotencyTTL
		}
		record, claimed, err := h.idempotencyRepo.Claim(
			ctx, tenant.ID, idempotencyKey, requestHash, time.Now().UTC().Add(ttl),
		)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: err.Error()})
		}
		if !claimed {
			if record.RequestHash != requestHash ||
				record.Status != domain.IdempotencyCompleted ||
				len(record.ResponseJSON) == 0 {
				return c.Status(fiber.StatusConflict).JSON(ErrorResponse{Error: errs.ErrConflict.Error()})
			}
			var stored sendStoredResponse
			if err := json.Unmarshal(record.ResponseJSON, &stored); err != nil {
				return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: err.Error()})
			}
			if stored.Error != "" {
				return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: stored.Error})
			}
			return c.Status(fiber.StatusOK).JSON(stored.Response)
		}

		result, sendErr := h.engine.Send(ctx, email)
		if sendErr != nil {
			if result != nil && result.OutboxID != "" {
				h.completeSendIdempotency(ctx, tenant.ID, idempotencyKey, result.OutboxID, SendResponse{}, sendErr)
			} else if err := h.idempotencyRepo.Release(ctx, tenant.ID, idempotencyKey); err != nil {
				slog.ErrorContext(ctx, "release send idempotency failed", "error", err)
			}
			return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: sendErr.Error()})
		}
		response := SendResponse{
			Status:    "accepted",
			MessageID: result.MessageID,
			Provider:  result.Provider,
		}
		h.completeSendIdempotency(ctx, tenant.ID, idempotencyKey, result.OutboxID, response, nil)
		return c.Status(fiber.StatusOK).JSON(response)
	}

	result, err := h.engine.Send(ctx, email)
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

type sendStoredResponse struct {
	Response SendResponse `json:"response"`
	Error    string       `json:"error,omitempty"`
}

func (h *Handler) completeSendIdempotency(ctx context.Context, tenantID, key, outboxID string, response SendResponse, sendErr error) {
	errText := ""
	if sendErr != nil {
		errText = sendErr.Error()
	}
	payload, err := json.Marshal(sendStoredResponse{Response: response, Error: errText})
	if err != nil {
		slog.ErrorContext(ctx, "marshal send idempotency response failed", "error", err)
		return
	}
	if err := h.idempotencyRepo.Complete(ctx, tenantID, key, outboxID, payload); err != nil {
		slog.ErrorContext(ctx, "complete send idempotency failed", "error", err)
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (h *Handler) GetStatus(c *fiber.Ctx) error {
    messageID := c.Params("id")
    if messageID == "" {
        return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{
            Error: "message_id is required",
        })
    }

    tenant, ok := c.UserContext().Value(ctxkey.Tenant).(*domain.Tenant)
    if !ok {
        return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{
            Error: "tenant not found in context",
        })
    }

    elog, err := h.emailLogRepo.FindByMessageID(c.UserContext(), tenant.ID, messageID)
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
	rawBody := c.Body()
	if err := h.webhookVerifier.Verify(
		c.Get(sendGridSignatureHeader),
		c.Get(sendGridTimestampHeader),
		rawBody,
	); err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{
			Error: "invalid webhook signature",
		})
	}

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

