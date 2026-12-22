package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"ngo-notification/internal/api/ctxkey"
	"ngo-notification/internal/domain"
	"ngo-notification/internal/provider"
	"ngo-notification/internal/repository"
)

const (
	providerSendGrid           = "sendgrid"
	maxProviderFromNameLen     = 100
	maxProviderAPIKeyLen       = 512
	maxProviderTestErrorLen    = 200
	providerTestEmailSubject   = "SendGrid test email"
	providerTestEmailPlainBody = "This is a test email sent from your notification provider configuration."
)

type providerAdminHandler struct {
	repo   repository.ProviderConfigRepository
	sender provider.Provider
}

func newProviderAdminHandler(repo repository.ProviderConfigRepository, sender provider.Provider) *providerAdminHandler {
	if sender == nil {
		sender = provider.NewSendGrid()
	}
	return &providerAdminHandler{repo: repo, sender: sender}
}

type providerListResponse struct {
	Providers []domain.ProviderConfigSummary `json:"providers"`
}

type providerUpsertRequest struct {
	APIKey    string `json:"api_key"`
	FromEmail string `json:"from_email"`
	FromName  string `json:"from_name"`
}

type providerTestRequest struct {
	To string `json:"to"`
}

type providerTestResponse struct {
	Status    string `json:"status"`
	MessageID string `json:"message_id"`
}

func (h *providerAdminHandler) ListProviders(c *fiber.Ctx) error {
	tenantID, ok := providerTenantID(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "tenant not found in context"})
	}

	summaries, err := h.repo.ListProviderConfigs(c.UserContext(), tenantID)
	if err != nil {
		slog.ErrorContext(c.UserContext(), "list provider configs failed", "tenant_id", tenantID, "error", safeProviderErrorDetail(err, ""))
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: "failed to load provider configuration"})
	}
	if summaries == nil {
		summaries = make([]domain.ProviderConfigSummary, 0)
	}
	return c.Status(fiber.StatusOK).JSON(providerListResponse{Providers: summaries})
}

func (h *providerAdminHandler) UpsertSendGrid(c *fiber.Ctx) error {
	tenantID, ok := providerTenantID(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "tenant not found in context"})
	}

	var req providerUpsertRequest
	if err := decodeStrictJSON(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "invalid request body"})
	}

	fromEmail := strings.TrimSpace(req.FromEmail)
	if !validProviderEmail(fromEmail) {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "from_email must be a valid email address"})
	}
	fromName := strings.TrimSpace(req.FromName)
	if fromName == "" {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "from_name is required"})
	}
	if utf8.RuneCountInString(fromName) > maxProviderFromNameLen {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "from_name is too long"})
	}
	apiKey := strings.TrimSpace(req.APIKey)
	if len(apiKey) > maxProviderAPIKeyLen {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "api_key is too long"})
	}

	summary, err := h.repo.UpsertProviderConfig(
		c.UserContext(),
		tenantID,
		providerSendGrid,
		domain.ProviderConfigInput{
			APIKey:    apiKey,
			FromEmail: fromEmail,
			FromName:  fromName,
		},
	)
	switch {
	case errors.Is(err, repository.ErrProviderAPIKeyRequired):
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "api_key is required"})
	case errors.Is(err, repository.ErrEncryptionKeyUnavailable):
		slog.ErrorContext(c.UserContext(), "provider config encryption unavailable", "tenant_id", tenantID)
		return c.Status(fiber.StatusServiceUnavailable).JSON(ErrorResponse{Error: "provider configuration encryption unavailable"})
	case err != nil:
		slog.ErrorContext(c.UserContext(), "upsert provider config failed", "tenant_id", tenantID, "error", safeProviderErrorDetail(err, apiKey))
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: "failed to save provider configuration"})
	}

	return c.Status(fiber.StatusOK).JSON(summary)
}

func (h *providerAdminHandler) TestSendGrid(c *fiber.Ctx) error {
	tenantID, ok := providerTenantID(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(ErrorResponse{Error: "tenant not found in context"})
	}

	var req providerTestRequest
	if err := decodeStrictJSON(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "invalid request body"})
	}
	to := strings.TrimSpace(req.To)
	if !validProviderEmail(to) {
		return c.Status(fiber.StatusBadRequest).JSON(ErrorResponse{Error: "to must be a valid email address"})
	}

	cfg, err := h.repo.GetProviderConfig(c.UserContext(), tenantID, providerSendGrid)
	if errors.Is(err, repository.ErrProviderConfigNotFound) {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(ErrorResponse{Error: "provider not configured"})
	}
	if err != nil {
		slog.ErrorContext(c.UserContext(), "get provider config for test failed", "tenant_id", tenantID, "provider", providerSendGrid, "error", safeProviderErrorDetail(err, ""))
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: "failed to load provider configuration"})
	}
	if cfg == nil || cfg.Config.APIKey == "" {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(ErrorResponse{Error: "provider not configured"})
	}

	email := &domain.Email{
		TenantID:  tenantID,
		From:      cfg.Config.FromEmail,
		To:        []string{to},
		Subject:   providerTestEmailSubject,
		PlainBody: providerTestEmailPlainBody,
		Provider:  providerSendGrid,
		CreatedAt: time.Now().UTC(),
	}

	messageID, err := h.sender.Send(c.UserContext(), email, cfg.Config)
	if err != nil {
		safeError := sanitizeProviderSendError(err, cfg.Config.APIKey)
		slog.ErrorContext(c.UserContext(), "provider test send failed", "tenant_id", tenantID, "provider", providerSendGrid, "error", safeError)
		return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{Error: safeError})
	}

	return c.Status(fiber.StatusOK).JSON(providerTestResponse{
		Status:    "sent",
		MessageID: messageID,
	})
}

func providerTenantID(c *fiber.Ctx) (string, bool) {
	if tenant, ok := c.UserContext().Value(ctxkey.Tenant).(*domain.Tenant); ok && tenant != nil && tenant.ID != "" {
		return tenant.ID, true
	}
	if tenantID, ok := c.UserContext().Value(ctxkey.TenantID).(string); ok && tenantID != "" {
		return tenantID, true
	}
	return "", false
}

func decodeStrictJSON(body []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected trailing JSON")
		}
		return err
	}
	return nil
}

func validProviderEmail(value string) bool {
	if value == "" || len(value) > 254 || strings.TrimSpace(value) != value {
		return false
	}
	addr, err := mail.ParseAddress(value)
	return err == nil && addr.Name == "" && addr.Address == value
}

func safeProviderErrorDetail(err error, secret string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if secret != "" {
		msg = strings.ReplaceAll(msg, secret, "[redacted]")
	}
	msg = strings.TrimSpace(msg)
	return truncateRunes(msg, maxProviderTestErrorLen)
}

func sanitizeProviderSendError(err error, secret string) string {
	const fallback = "test email send failed"
	if err == nil {
		return fallback
	}
	detail := safeProviderErrorDetail(err, secret)
	if detail == "" {
		return fallback
	}
	return truncateRunes("test email send failed: "+detail, maxProviderTestErrorLen)
}

func truncateRunes(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max])
}
