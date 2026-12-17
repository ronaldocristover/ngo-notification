package ctxkey_test

import (
	"testing"

	"ngo-notification/internal/api/ctxkey"
)

func TestString(t *testing.T) {
	tests := []struct {
		got  string
		want string
	}{
		{ctxkey.RequestID.String(), "ctxkey:request_id"},
		{ctxkey.TenantID.String(), "ctxkey:tenant_id"},
		{ctxkey.Tenant.String(), "ctxkey:tenant"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Fatalf("String(): got %q want %q", tt.got, tt.want)
		}
	}
}
