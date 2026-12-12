package api

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"ngo-notification/pkg/errs"
)

func (h *Handler) IntakeNotifications(c *fiber.Ctx) error {
	if h.intake == nil {
		return c.Status(fiber.StatusNotImplemented).JSON(ErrorResponse{Error: "intake not configured"})
	}
	apiKey := c.Get("X-API-Key")
	res, err := h.intake.Process(c.UserContext(), apiKey, c.Body())
	if err != nil {
		switch {
		case errors.Is(err, errs.ErrUnauthorized):
			return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "invalid API key"})
		case errors.Is(err, errs.ErrInvalidPayload):
			return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: err.Error()})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: err.Error()})
		}
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"inbox_id": res.InboxID})
}
