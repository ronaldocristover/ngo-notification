package provider

import (
    "context"
    "crypto/rand"
    "encoding/hex"
    "fmt"
    "net/smtp"
    "strings"

    "github.com/ronaldo/notification-svc/internal/domain"
)

type SMTPProvider struct{}

func NewSMTP() *SMTPProvider {
    return &SMTPProvider{}
}

func (p *SMTPProvider) Name() string {
    return "smtp"
}

func (p *SMTPProvider) Send(ctx context.Context, email *domain.Email, cfg domain.ProviderConfig) (string, error) {
    host := cfg.Host
    if host == "" {
        host = "localhost"
    }
    port := cfg.Port
    if port == "" {
        port = "1025"
    }
    addr := fmt.Sprintf("%s:%s", host, port)

    auth := smtp.PlainAuth("", cfg.FromEmail, cfg.APIKey, host)

    to := make([]string, len(email.To))
    copy(to, email.To)
    to = append(to, email.Cc...)
    to = append(to, email.Bcc...)

    b := strings.Builder{}
    b.WriteString(fmt.Sprintf("From: %s <%s>\r\n", cfg.FromName, cfg.FromEmail))
    b.WriteString(fmt.Sprintf("To: %s\r\n", strings.Join(email.To, ", ")))
    if len(email.Cc) > 0 {
        b.WriteString(fmt.Sprintf("Cc: %s\r\n", strings.Join(email.Cc, ", ")))
    }
    b.WriteString(fmt.Sprintf("Subject: %s\r\n", email.Subject))
    b.WriteString("MIME-Version: 1.0\r\n")
    if email.HTMLBody != "" {
        b.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
    } else {
        b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
    }
    b.WriteString("\r\n")
    if email.HTMLBody != "" {
        b.WriteString(email.HTMLBody)
    } else {
        b.WriteString(email.PlainBody)
    }

    err := smtp.SendMail(addr, auth, cfg.FromEmail, to, []byte(b.String()))
    if err != nil {
        return "", fmt.Errorf("smtp: %w", err)
    }

    id := make([]byte, 16)
    rand.Read(id)
    return hex.EncodeToString(id), nil
}
