package ctxkey

type ctxKey string

func (k ctxKey) String() string {
    return "ctxkey:" + string(k)
}

const (
    RequestID ctxKey = "request_id"
    TenantID  ctxKey = "tenant_id"
    Tenant    ctxKey = "tenant"
)
