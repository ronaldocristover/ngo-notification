package intake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"ngo-notification/internal/domain"
	"ngo-notification/internal/engine"
	"ngo-notification/internal/repository"
	localtpl "ngo-notification/internal/template"
	"ngo-notification/pkg/errs"
)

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
	InboxID  string
	Provider string
}

type Processor struct {
	Engine     *engine.Engine
	TenantRepo repository.TenantRepository
}

func (p *Processor) Process(ctx context.Context, apiKey string, body []byte) (Result, error) {
	if apiKey == "" {
		return Result{}, errs.ErrUnauthorized
	}
	tenant, err := p.TenantRepo.FindByAPIKey(ctx, apiKey)
	if err != nil || tenant == nil {
		return Result{}, errs.ErrUnauthorized
	}
	if !tenant.IsActive {
		return Result{}, errs.ErrUnauthorized
	}

	var req Request
	if err := json.Unmarshal(body, &req); err != nil {
		return Result{}, fmt.Errorf("%w: %v", errs.ErrInvalidPayload, err)
	}
	if len(req.Email.To) == 0 || req.Email.TemplateID == "" {
		return Result{}, fmt.Errorf("%w: email.to and email.template_id are required", errs.ErrInvalidPayload)
	}

	email := &domain.Email{
		TenantID:  tenant.ID,
		To:        req.Email.To,
		TemplateID: req.Email.TemplateID,
		CreatedAt: time.Now(),
	}
	if req.Email.Variables != nil {
		email.TemplateData = stringMapToAny(req.Email.Variables)
	}

	if localtpl.IsLocal(req.Email.TemplateID) {
		rendered, err := localtpl.Render(req.Email.TemplateID, req.Email.Variables)
		if err != nil {
			return Result{}, fmt.Errorf("%w: %v", errs.ErrInvalidPayload, err)
		}
		email.Subject = rendered.Subject
		email.HTMLBody = rendered.HTMLBody
		email.PlainBody = rendered.Plain
	} else {
		email.Subject = "(templated)"
	}

	res, err := p.Engine.Send(ctx, email)
	if err != nil {
		return Result{}, err
	}
	return Result{InboxID: res.MessageID, Provider: res.Provider}, nil
}

func Permanent(err error) bool {
	return errors.Is(err, errs.ErrUnauthorized) || errors.Is(err, errs.ErrInvalidPayload)
}

func stringMapToAny(in map[string]string) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
