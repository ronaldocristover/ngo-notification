package intake

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"ngo-notification/internal/domain"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/repository"
	localtpl "ngo-notification/internal/template"
	"ngo-notification/pkg/errs"
)

const defaultIdempotencyTTL = 7 * 24 * time.Hour

type Request struct {
	IdempotencyKey string       `json:"idempotency_key"`
	Channel        string       `json:"channel"`
	Account        string       `json:"account,omitempty"`
	Email          EmailRequest `json:"email"`
}

type EmailRequest struct {
	To         []string          `json:"to"`
	TemplateID string            `json:"template_id"`
	Variables  map[string]string `json:"variables"`
}

type Result struct {
	InboxID   string
	Provider  string
	OutboxID  string
	Duplicate bool
}

type storedResponse struct {
	Result Result `json:"result"`
	Error  string `json:"error,omitempty"`
}

type Processor struct {
	Engine          *engine.Engine
	TenantRepo      repository.TenantLookup
	IdempotencyRepo repository.IdempotencyRepository
	IdempotencyTTL  time.Duration
}

func (p *Processor) Process(ctx context.Context, apiKey, idempotencyKey string, body []byte) (Result, error) {
	tenant, err := p.tenantByAPIKey(ctx, apiKey)
	if err != nil {
		return Result{}, err
	}
	return p.handle(ctx, tenant, idempotencyKey, body, false)
}

func (p *Processor) Enqueue(ctx context.Context, tenantID, idempotencyKey string, body []byte) (Result, error) {
	tenant, err := p.tenantByID(ctx, tenantID)
	if err != nil {
		return Result{}, err
	}
	return p.handle(ctx, tenant, idempotencyKey, body, true)
}

func (p *Processor) tenantByAPIKey(ctx context.Context, apiKey string) (*domain.Tenant, error) {
	if apiKey == "" {
		return nil, errs.ErrUnauthorized
	}
	tenant, err := p.TenantRepo.FindByAPIKey(ctx, apiKey)
	return activeTenant(tenant, err)
}

func (p *Processor) tenantByID(ctx context.Context, tenantID string) (*domain.Tenant, error) {
	if tenantID == "" {
		return nil, errs.ErrUnauthorized
	}
	tenant, err := p.TenantRepo.FindByID(ctx, tenantID)
	return activeTenant(tenant, err)
}

func activeTenant(tenant *domain.Tenant, err error) (*domain.Tenant, error) {
	if err != nil || tenant == nil || !tenant.IsActive {
		return nil, errs.ErrUnauthorized
	}
	return tenant, nil
}

func (p *Processor) handle(ctx context.Context, tenant *domain.Tenant, idempotencyKey string, body []byte, async bool) (Result, error) {
	email, requestKey, requestHash, err := p.prepare(tenant, body)
	if err != nil {
		return Result{}, err
	}
	if idempotencyKey == "" {
		idempotencyKey = requestKey
	}
	if idempotencyKey == "" || p.IdempotencyRepo == nil {
		return p.dispatch(ctx, email, async)
	}

	ttl := p.IdempotencyTTL
	if ttl <= 0 {
		ttl = defaultIdempotencyTTL
	}
	expiresAt := time.Now().UTC().Add(ttl)

	record, claimed, err := p.IdempotencyRepo.Claim(ctx, tenant.ID, idempotencyKey, requestHash, expiresAt)
	if err != nil {
		return Result{}, err
	}
	if !claimed {
		if record.RequestHash != requestHash {
			return Result{}, errs.ErrConflict
		}
		if record.Status != domain.IdempotencyCompleted || len(record.ResponseJSON) == 0 {
			return Result{}, errs.ErrConflict
		}
		var stored storedResponse
		if err := json.Unmarshal(record.ResponseJSON, &stored); err != nil {
			return Result{}, fmt.Errorf("unmarshal idempotent response: %w", err)
		}
		stored.Result.Duplicate = true
		if stored.Error != "" {
			return stored.Result, errors.New(stored.Error)
		}
		return stored.Result, nil
	}

	result, dispatchErr := p.dispatch(ctx, email, async)
	if dispatchErr != nil {
		if result.OutboxID != "" {
			p.complete(ctx, tenant.ID, idempotencyKey, result, dispatchErr)
		} else if err := p.IdempotencyRepo.Release(ctx, tenant.ID, idempotencyKey); err != nil {
			slog.ErrorContext(ctx, "release idempotency failed", "error", err)
		}
		return result, dispatchErr
	}

	p.complete(ctx, tenant.ID, idempotencyKey, result, nil)
	return result, nil
}

func (p *Processor) complete(ctx context.Context, tenantID, key string, result Result, dispatchErr error) {
	payload, err := json.Marshal(storedResponse{Result: result, Error: errorString(dispatchErr)})
	if err != nil {
		slog.ErrorContext(ctx, "marshal idempotent response failed", "error", err)
		return
	}
	if err := p.IdempotencyRepo.Complete(ctx, tenantID, key, result.OutboxID, payload); err != nil {
		slog.ErrorContext(ctx, "complete idempotency failed", "error", err)
	}
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (p *Processor) dispatch(ctx context.Context, email *domain.Email, async bool) (Result, error) {
	if async {
		outbox, err := p.Engine.Enqueue(ctx, email)
		if err != nil {
			return Result{}, err
		}
		return Result{InboxID: outbox.ID, OutboxID: outbox.ID}, nil
	}

	sent, err := p.Engine.Send(ctx, email)
	if sent == nil {
		return Result{}, err
	}
	result := Result{
		InboxID:  sent.MessageID,
		Provider: sent.Provider,
		OutboxID: sent.OutboxID,
	}
	return result, err
}

func (p *Processor) prepare(tenant *domain.Tenant, body []byte) (*domain.Email, string, string, error) {
	var req Request
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, "", "", fmt.Errorf("%w: %v", errs.ErrInvalidPayload, err)
	}
	if len(req.Email.To) == 0 || req.Email.TemplateID == "" {
		return nil, "", "", fmt.Errorf("%w: email.to and email.template_id are required", errs.ErrInvalidPayload)
	}

	email := &domain.Email{
		TenantID:   tenant.ID,
		To:         req.Email.To,
		TemplateID: req.Email.TemplateID,
		CreatedAt:  time.Now(),
	}
	if req.Email.Variables != nil {
		email.TemplateData = stringMapToAny(req.Email.Variables)
	}

	if localtpl.IsLocal(req.Email.TemplateID) {
		rendered, err := localtpl.Render(req.Email.TemplateID, req.Email.Variables)
		if err != nil {
			return nil, "", "", fmt.Errorf("%w: %v", errs.ErrInvalidPayload, err)
		}
		email.Subject = rendered.Subject
		email.HTMLBody = rendered.HTMLBody
		email.PlainBody = rendered.Plain
	} else {
		email.Subject = "(templated)"
	}

	sum := sha256.Sum256(body)
	return email, req.IdempotencyKey, hex.EncodeToString(sum[:]), nil
}

func Permanent(err error) bool {
	return errors.Is(err, errs.ErrUnauthorized) || errors.Is(err, errs.ErrInvalidPayload) || errors.Is(err, errs.ErrConflict)
}

func stringMapToAny(in map[string]string) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
