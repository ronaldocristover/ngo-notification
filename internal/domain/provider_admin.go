package domain

type ProviderConfigSummary struct {
	Provider         string `json:"provider"`
	APIKeyConfigured bool   `json:"api_key_configured"`
	APIKeyLast4      string `json:"api_key_last4,omitempty"`
	FromEmail        string `json:"from_email"`
	FromName         string `json:"from_name"`
}

type ProviderConfigInput struct {
	APIKey    string
	FromEmail string
	FromName  string
}
