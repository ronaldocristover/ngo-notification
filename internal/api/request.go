package api

type SendRequest struct {
    To           []string               `json:"to"`
    Cc           []string               `json:"cc"`
    Bcc          []string               `json:"bcc"`
    Subject      string                 `json:"subject"`
    PlainBody    string                 `json:"plain_body"`
    HTMLBody     string                 `json:"html_body"`
    FromName     string                 `json:"from_name"`
    TemplateID   string                 `json:"template_id"`
    TemplateData map[string]interface{} `json:"template_data"`
    Provider     string                 `json:"provider"`
}

type SendResponse struct {
    Status    string `json:"status"`
    MessageID string `json:"message_id"`
    Provider  string `json:"provider"`
}

type ErrorResponse struct {
    Error string `json:"error"`
}

type StatusResponse struct {
    Status    string                   `json:"status"`
    MessageID string                   `json:"message_id"`
    Timeline  []StatusTimelineEntry    `json:"timeline,omitempty"`
}

type StatusTimelineEntry struct {
    Status string `json:"status"`
    At     string `json:"at"`
}
