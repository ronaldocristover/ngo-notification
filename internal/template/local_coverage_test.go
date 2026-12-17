package template

import (
	"strings"
	"testing"
)

func allTemplateVars() map[string]string {
	return map[string]string{
		"first_name":         "Ana",
		"last_name":          "Lee",
		"reset_url":          "https://portal.test/reset?token=abc",
		"expires_in_minutes": "15",
		"portal_url":         "http://localhost:3000",
		"otp":                "123456",
		"email":              "ana@test.com",
		"logged_in_at":       "Sat, 12 Dec 2026, 08:00 UTC",
		"donor_name":         "Donor Name",
		"donation_number":    "DN-1",
		"campaign_name":      "Clean Water",
		"currency":           "HKD",
		"amount":             "50.00",
		"orderer_name":       "Orderer Name",
		"order_number":       "EV-1",
		"event_name":         "Charity Run",
	}
}

func TestRender_AllTemplates(t *testing.T) {
	templates := []struct {
		prefix   string
		snippet  string
		subjects map[string]string
	}{
		{
			prefix:  "local-password-reset",
			snippet: "https://portal.test/reset?token=abc",
			subjects: map[string]string{
				"-en":      "Password reset",
				"-zh-hant": "重設密碼",
				"-zh_hant": "重設密碼",
				"-zh":      "重置密码",
			},
		},
		{
			prefix:  "local-welcome",
			snippet: "http://localhost:3000",
			subjects: map[string]string{
				"-en":      "Welcome",
				"-zh-hant": "歡迎加入",
				"-zh_hant": "歡迎加入",
				"-zh":      "欢迎加入",
			},
		},
		{
			prefix:  "local-register-otp",
			snippet: "123456",
			subjects: map[string]string{
				"-en":      "Verification code",
				"-zh-hant": "驗證碼",
				"-zh_hant": "驗證碼",
				"-zh":      "验证码",
			},
		},
		{
			prefix:  "local-login",
			snippet: "ana@test.com",
			subjects: map[string]string{
				"-en":      "New sign-in",
				"-zh-hant": "新的登入",
				"-zh_hant": "新的登入",
				"-zh":      "新的登录",
			},
		},
		{
			prefix:  "local-donation-paid",
			snippet: "DN-1",
			subjects: map[string]string{
				"-en":      "Donation received",
				"-zh-hant": "捐款成功",
				"-zh_hant": "捐款成功",
				"-zh":      "捐款成功",
			},
		},
		{
			prefix:  "local-donation-failed",
			snippet: "DN-1",
			subjects: map[string]string{
				"-en":      "Donation payment failed",
				"-zh-hant": "捐款付款失敗",
				"-zh_hant": "捐款付款失敗",
				"-zh":      "捐款付款失败",
			},
		},
		{
			prefix:  "local-event-order-paid",
			snippet: "EV-1",
			subjects: map[string]string{
				"-en":      "Event order confirmed",
				"-zh-hant": "活動訂單已確認",
				"-zh_hant": "活動訂單已確認",
				"-zh":      "活动订单已确认",
			},
		},
		{
			prefix:  "local-event-order-failed",
			snippet: "EV-1",
			subjects: map[string]string{
				"-en":      "Event order payment failed",
				"-zh-hant": "活動訂單付款失敗",
				"-zh_hant": "活動訂單付款失敗",
				"-zh":      "活动订单付款失败",
			},
		},
	}

	for _, tpl := range templates {
		for suffix, wantSubject := range tpl.subjects {
			t.Run(tpl.prefix+suffix, func(t *testing.T) {
				rendered, err := Render(tpl.prefix+suffix, allTemplateVars())
				if err != nil {
					t.Fatalf("Render: %v", err)
				}
				if rendered.Subject != wantSubject {
					t.Fatalf("subject: got %q want %q", rendered.Subject, wantSubject)
				}
				if rendered.HTMLBody == "" || rendered.Plain == "" {
					t.Fatalf("empty body: %+v", rendered)
				}
				if !strings.Contains(rendered.HTMLBody, tpl.snippet) {
					t.Fatalf("HTML missing %q: %s", tpl.snippet, rendered.HTMLBody)
				}
				if !strings.Contains(rendered.Plain, tpl.snippet) {
					t.Fatalf("plain missing %q: %s", tpl.snippet, rendered.Plain)
				}
			})
		}
	}
}

func TestRender_OptionalVariablesAndDefaults(t *testing.T) {
	tests := []struct {
		name        string
		id          string
		vars        map[string]string
		wantSubject string
		wantHTML    string
	}{
		{
			name:        "welcome without portal",
			id:          "local-welcome-en",
			vars:        map[string]string{"first_name": "Ana"},
			wantSubject: "Welcome",
			wantHTML:    "Welcome aboard.",
		},
		{
			name:        "welcome without name",
			id:          "local-welcome-en",
			vars:        nil,
			wantSubject: "Welcome",
			wantHTML:    "Hi there",
		},
		{
			name:        "login without optional fields",
			id:          "local-login-en",
			vars:        map[string]string{"first_name": "Ana", "email": "ana@test.com"},
			wantSubject: "New sign-in",
			wantHTML:    "ana@test.com",
		},
		{
			name:        "donation without amount",
			id:          "local-donation-paid-en",
			vars:        map[string]string{"donor_name": "Donor"},
			wantSubject: "Donation received",
			wantHTML:    "Donor",
		},
		{
			name:        "event order without amount",
			id:          "local-event-order-failed-en",
			vars:        map[string]string{"orderer_name": "Orderer"},
			wantSubject: "Event order payment failed",
			wantHTML:    "Orderer",
		},
		{
			name:        "password reset default expiry",
			id:          "local-password-reset-en",
			vars:        map[string]string{"reset_url": "https://portal.test/reset"},
			wantSubject: "Password reset",
			wantHTML:    "60 minutes",
		},
		{
			name:        "register otp default expiry",
			id:          "local-register-otp-en",
			vars:        map[string]string{"otp": "999999"},
			wantSubject: "Verification code",
			wantHTML:    "10 minutes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rendered, err := Render(tt.id, tt.vars)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			if rendered.Subject != tt.wantSubject {
				t.Fatalf("subject: got %q want %q", rendered.Subject, tt.wantSubject)
			}
			if !strings.Contains(rendered.HTMLBody, tt.wantHTML) {
				t.Fatalf("HTML missing %q: %s", tt.wantHTML, rendered.HTMLBody)
			}
		})
	}
}

func TestRender_RequiresPasswordResetURL(t *testing.T) {
	for _, id := range []string{"local-password-reset-en", "local-password-reset-zh-hant", "local-password-reset-zh"} {
		if _, err := Render(id, map[string]string{"first_name": "Ana"}); err == nil {
			t.Fatalf("%s: expected error without reset_url", id)
		}
	}
}

func TestRender_RequiresOTP(t *testing.T) {
	for _, id := range []string{"local-register-otp-en", "local-register-otp-zh-hant", "local-register-otp-zh"} {
		if _, err := Render(id, map[string]string{"first_name": "Ana"}); err == nil {
			t.Fatalf("%s: expected error without otp", id)
		}
	}
}

func TestRender_EscapesHTML(t *testing.T) {
	rendered, err := Render("local-password-reset-en", map[string]string{
		"first_name": `<script>alert("x")</script>`,
		"reset_url":  `https://portal.test/reset?q="><script>`,
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if strings.Contains(rendered.HTMLBody, "<script>") {
		t.Fatalf("HTML not escaped: %s", rendered.HTMLBody)
	}
	if !strings.Contains(rendered.HTMLBody, "&lt;script&gt;") {
		t.Fatalf("expected escaped name: %s", rendered.HTMLBody)
	}
}

func TestIsLocal_AllCases(t *testing.T) {
	tests := []struct {
		id   string
		want bool
	}{
		{"local-welcome-en", true},
		{"local-", true},
		{"d-welcome-en", false},
		{"Local-welcome-en", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := IsLocal(tt.id); got != tt.want {
			t.Fatalf("IsLocal(%q): got %v want %v", tt.id, got, tt.want)
		}
	}
}
