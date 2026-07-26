package domain

import "time"

type Email struct {
    ID           string
    TenantID     string
    From         string
    To           []string
    Cc           []string
    Bcc          []string
    Subject      string
    PlainBody    string
    HTMLBody     string
    TemplateID   string
    TemplateData map[string]interface{}
    Provider     string
    CreatedAt    time.Time
}
