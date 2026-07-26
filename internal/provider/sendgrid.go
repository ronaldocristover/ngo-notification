package provider

import (
    "context"
    "fmt"
    "strings"

    sg "github.com/sendgrid/sendgrid-go"
    "github.com/sendgrid/sendgrid-go/helpers/mail"

    "github.com/ronaldo/notification-svc/internal/domain"
)

type SendGridProvider struct{}

func NewSendGrid() *SendGridProvider {
    return &SendGridProvider{}
}

func (p *SendGridProvider) Name() string {
    return "sendgrid"
}

func (p *SendGridProvider) Send(ctx context.Context, email *domain.Email, cfg domain.ProviderConfig) (string, error) {
    from := mail.NewEmail(cfg.FromName, cfg.FromEmail)

    personalization := mail.NewPersonalization()
    for _, addr := range email.To {
        personalization.AddTos(mail.NewEmail("", addr))
    }
    for _, addr := range email.Cc {
        personalization.AddCCs(mail.NewEmail("", addr))
    }
    for _, addr := range email.Bcc {
        personalization.AddBCCs(mail.NewEmail("", addr))
    }

    if email.TemplateData != nil {
        for k, v := range email.TemplateData {
            personalization.SetDynamicTemplateData(k, v)
        }
    }

    m := mail.NewV3Mail()
    m.SetFrom(from)
    m.Subject = email.Subject
    m.AddPersonalizations(personalization)

    tplID := email.TemplateID
    if tplID == "" {
        tplID = cfg.TemplateID
    }
    if tplID != "" {
        m.SetTemplateID(tplID)
    }

    if email.PlainBody != "" {
        m.AddContent(mail.NewContent("text/plain", email.PlainBody))
    }
    if email.HTMLBody != "" {
        m.AddContent(mail.NewContent("text/html", email.HTMLBody))
    }

    client := sg.NewSendClient(cfg.APIKey)
    resp, err := client.SendWithContext(ctx, m)
    if err != nil {
        return "", fmt.Errorf("sendgrid: %w", err)
    }

    if resp.StatusCode >= 400 {
        return "", fmt.Errorf("sendgrid: status %d body %s", resp.StatusCode, resp.Body)
    }

    messageID := ""
    if ids, ok := resp.Headers["X-Message-Id"]; ok && len(ids) > 0 {
        messageID = ids[0]
    }
    if messageID == "" {
        messageID = strings.TrimSpace(resp.Body)
    }

    return messageID, nil
}
