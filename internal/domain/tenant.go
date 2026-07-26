package domain

import "time"

type Tenant struct {
    ID        string
    Name      string
    APIKey    string
    IsActive  bool
    CreatedAt time.Time
    UpdatedAt time.Time
}

type TenantProviderConfig struct {
    ID         string
    TenantID   string
    Provider   string
    IsDefault  bool
    Config     ProviderConfig
    CreatedAt  time.Time
}

type ProviderConfig struct {
    APIKey     string `json:"api_key"`
    FromEmail  string `json:"from_email"`
    FromName   string `json:"from_name"`
    TemplateID string `json:"template_id,omitempty"`
    Host       string `json:"host,omitempty"`
    Port       string `json:"port,omitempty"`
}
