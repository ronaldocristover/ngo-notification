package template

import (
	"strings"
	"testing"
)

func TestRenderPasswordResetEN(t *testing.T) {
	r, err := Render("local-password-reset-en", map[string]string{
		"first_name": "Ana", "last_name": "Lee",
		"reset_url": "https://portal.test/en/reset-password?token=abc",
		"expires_in_minutes": "60",
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Subject != "Password reset" {
		t.Fatalf("subject %q", r.Subject)
	}
	if !strings.Contains(r.HTMLBody, "Ana Lee") || !strings.Contains(r.HTMLBody, "token=abc") {
		t.Fatalf("html %s", r.HTMLBody)
	}
	if !strings.Contains(r.Plain, "https://portal.test/en/reset-password?token=abc") {
		t.Fatalf("plain %s", r.Plain)
	}
}

func TestRenderWelcomeRequiresNothingButName(t *testing.T) {
	r, err := Render("local-welcome-en", map[string]string{"first_name": "Bo", "portal_url": "http://localhost:3000"})
	if err != nil || !strings.Contains(r.HTMLBody, "localhost:3000") || r.Subject != "Welcome" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestRenderUnknown(t *testing.T) {
	if _, err := Render("d-password-reset-en", nil); err == nil {
		t.Fatal("expected error")
	}
}

func TestRenderPasswordResetRequiresURL(t *testing.T) {
	if _, err := Render("local-password-reset-en", map[string]string{"first_name": "A"}); err == nil {
		t.Fatal("expected error")
	}
}

func TestIsLocal(t *testing.T) {
	if !IsLocal("local-welcome-en") || IsLocal("d-donation-paid") {
		t.Fatal("IsLocal mismatch")
	}
}

func TestRenderLoginAndFailed(t *testing.T) {
	login, err := Render("local-login-en", map[string]string{
		"first_name": "Ana", "last_name": "Lee", "email": "ana@donor.test",
		"logged_in_at": "Sat, 12 Dec 2026, 08:00 UTC", "portal_url": "http://localhost:3000",
	})
	if err != nil || login.Subject != "New sign-in" || !strings.Contains(login.HTMLBody, "ana@donor.test") {
		t.Fatalf("%+v %v", login, err)
	}
	don, err := Render("local-donation-failed-zh-hant", map[string]string{
		"donor_name": "Ana Lee", "donation_number": "DN1", "campaign_name": "Clean Water",
		"currency": "HKD", "amount": "50.00",
	})
	if err != nil || don.Subject != "捐款付款失敗" || !strings.Contains(don.Plain, "DN1") {
		t.Fatalf("%+v %v", don, err)
	}
	ord, err := Render("local-event-order-failed-zh", map[string]string{
		"orderer_name": "Ana Lee", "order_number": "EV1", "event_name": "Charity Run",
		"currency": "HKD", "amount": "120.00",
	})
	if err != nil || ord.Subject != "活动订单付款失败" || !strings.Contains(ord.HTMLBody, "EV1") {
		t.Fatalf("%+v %v", ord, err)
	}
}
