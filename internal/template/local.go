package template

import (
	"bytes"
	"fmt"
	"html"
	"strings"
)

type Rendered struct {
	Subject  string
	HTMLBody string
	Plain    string
}

func IsLocal(id string) bool {
	return strings.HasPrefix(id, "local-")
}

func Render(templateID string, vars map[string]string) (Rendered, error) {
	if vars == nil {
		vars = map[string]string{}
	}
	switch templateID {
	case "local-password-reset-en":
		return passwordReset("Password reset", "en", vars)
	case "local-password-reset-zh-hant", "local-password-reset-zh_hant":
		return passwordReset("重設密碼", "zh-hant", vars)
	case "local-password-reset-zh":
		return passwordReset("重置密码", "zh", vars)
	case "local-welcome-en":
		return welcome("Welcome", "en", vars)
	case "local-welcome-zh-hant", "local-welcome-zh_hant":
		return welcome("歡迎加入", "zh-hant", vars)
	case "local-welcome-zh":
		return welcome("欢迎加入", "zh", vars)
	case "local-register-otp-en":
		return registerOTP("Verification code", "en", vars)
	case "local-register-otp-zh-hant", "local-register-otp-zh_hant":
		return registerOTP("驗證碼", "zh-hant", vars)
	case "local-register-otp-zh":
		return registerOTP("验证码", "zh", vars)
	case "local-login-en":
		return loginNotice("New sign-in", "en", vars)
	case "local-login-zh-hant", "local-login-zh_hant":
		return loginNotice("新的登入", "zh-hant", vars)
	case "local-login-zh":
		return loginNotice("新的登录", "zh", vars)
	case "local-donation-paid-en":
		return donationPaid("Donation received", "en", vars)
	case "local-donation-paid-zh-hant", "local-donation-paid-zh_hant":
		return donationPaid("捐款成功", "zh-hant", vars)
	case "local-donation-paid-zh":
		return donationPaid("捐款成功", "zh", vars)
	case "local-donation-failed-en":
		return donationFailed("Donation payment failed", "en", vars)
	case "local-donation-failed-zh-hant", "local-donation-failed-zh_hant":
		return donationFailed("捐款付款失敗", "zh-hant", vars)
	case "local-donation-failed-zh":
		return donationFailed("捐款付款失败", "zh", vars)
	case "local-event-order-paid-en":
		return eventOrderPaid("Event order confirmed", "en", vars)
	case "local-event-order-paid-zh-hant", "local-event-order-paid-zh_hant":
		return eventOrderPaid("活動訂單已確認", "zh-hant", vars)
	case "local-event-order-paid-zh":
		return eventOrderPaid("活动订单已确认", "zh", vars)
	case "local-event-order-failed-en":
		return eventOrderFailed("Event order payment failed", "en", vars)
	case "local-event-order-failed-zh-hant", "local-event-order-failed-zh_hant":
		return eventOrderFailed("活動訂單付款失敗", "zh-hant", vars)
	case "local-event-order-failed-zh":
		return eventOrderFailed("活动订单付款失败", "zh", vars)
	default:
		return Rendered{}, fmt.Errorf("unknown local template %q", templateID)
	}
}

func registerOTP(subject, lang string, vars map[string]string) (Rendered, error) {
	name := displayName(vars)
	otp := vars["otp"]
	if otp == "" {
		return Rendered{}, fmt.Errorf("otp is required")
	}
	mins := vars["expires_in_minutes"]
	if mins == "" {
		mins = "10"
	}
	var body, plain string
	switch lang {
	case "zh-hant":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>你的註冊驗證碼是 <strong>%s</strong>（%s 分鐘內有效）。</p>`,
			esc(name), esc(otp), esc(mins))
		plain = fmt.Sprintf("你好 %s，註冊驗證碼：%s（%s 分鐘內有效）", name, otp, mins)
	case "zh":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>你的注册验证码是 <strong>%s</strong>（%s 分钟内有效）。</p>`,
			esc(name), esc(otp), esc(mins))
		plain = fmt.Sprintf("你好 %s，注册验证码：%s（%s 分钟内有效）", name, otp, mins)
	default:
		body = fmt.Sprintf(`<p>Hi %s,</p><p>Your registration verification code is <strong>%s</strong> (valid for %s minutes).</p>`,
			esc(name), esc(otp), esc(mins))
		plain = fmt.Sprintf("Hi %s, your registration code is %s (valid for %s minutes).", name, otp, mins)
	}
	return Rendered{Subject: subject, HTMLBody: wrap(body), Plain: plain}, nil
}

func passwordReset(subject, lang string, vars map[string]string) (Rendered, error) {
	name := displayName(vars)
	link := vars["reset_url"]
	if link == "" {
		return Rendered{}, fmt.Errorf("reset_url is required")
	}
	mins := vars["expires_in_minutes"]
	if mins == "" {
		mins = "60"
	}
	var body, plain string
	switch lang {
	case "zh-hant":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>請點擊以下連結重設密碼（%s 分鐘內有效）：</p><p><a href="%s">重設密碼</a></p>`,
			esc(name), esc(mins), escAttr(link))
		plain = fmt.Sprintf("你好 %s，請開啟此連結重設密碼（%s 分鐘內有效）：%s", name, mins, link)
	case "zh":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>请点击以下链接重置密码（%s 分钟内有效）：</p><p><a href="%s">重置密码</a></p>`,
			esc(name), esc(mins), escAttr(link))
		plain = fmt.Sprintf("你好 %s，请打开此链接重置密码（%s 分钟内有效）：%s", name, mins, link)
	default:
		body = fmt.Sprintf(`<p>Hi %s,</p><p>Use the link below to reset your password (valid for %s minutes):</p><p><a href="%s">Reset password</a></p>`,
			esc(name), esc(mins), escAttr(link))
		plain = fmt.Sprintf("Hi %s, reset your password (valid for %s minutes): %s", name, mins, link)
	}
	return Rendered{Subject: subject, HTMLBody: wrap(body), Plain: plain}, nil
}

func welcome(subject, lang string, vars map[string]string) (Rendered, error) {
	name := displayName(vars)
	portal := vars["portal_url"]
	var body, plain string
	switch lang {
	case "zh-hant":
		if portal != "" {
			body = fmt.Sprintf(`<p>你好 %s，</p><p>歡迎加入。請前往 <a href="%s">會員入口</a> 開始使用。</p>`, esc(name), escAttr(portal))
			plain = fmt.Sprintf("你好 %s，歡迎加入：%s", name, portal)
		} else {
			body = fmt.Sprintf(`<p>你好 %s，</p><p>歡迎加入。</p>`, esc(name))
			plain = fmt.Sprintf("你好 %s，歡迎加入。", name)
		}
	case "zh":
		if portal != "" {
			body = fmt.Sprintf(`<p>你好 %s，</p><p>欢迎加入。请前往 <a href="%s">会员入口</a> 开始使用。</p>`, esc(name), escAttr(portal))
			plain = fmt.Sprintf("你好 %s，欢迎加入：%s", name, portal)
		} else {
			body = fmt.Sprintf(`<p>你好 %s，</p><p>欢迎加入。</p>`, esc(name))
			plain = fmt.Sprintf("你好 %s，欢迎加入。", name)
		}
	default:
		if portal != "" {
			body = fmt.Sprintf(`<p>Hi %s,</p><p>Welcome aboard. Visit the <a href="%s">member portal</a> to get started.</p>`, esc(name), escAttr(portal))
			plain = fmt.Sprintf("Hi %s, welcome aboard: %s", name, portal)
		} else {
			body = fmt.Sprintf(`<p>Hi %s,</p><p>Welcome aboard.</p>`, esc(name))
			plain = fmt.Sprintf("Hi %s, welcome aboard.", name)
		}
	}
	return Rendered{Subject: subject, HTMLBody: wrap(body), Plain: plain}, nil
}

func loginNotice(subject, lang string, vars map[string]string) (Rendered, error) {
	name := displayName(vars)
	email := vars["email"]
	at := vars["logged_in_at"]
	portal := vars["portal_url"]
	var body, plain string
	switch lang {
	case "zh-hant":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>帳號 %s 剛剛登入成功`, esc(name), esc(email))
		plain = fmt.Sprintf("你好 %s，帳號 %s 剛剛登入成功", name, email)
		if at != "" {
			body += fmt.Sprintf(`（%s）`, esc(at))
			plain += fmt.Sprintf("（%s）", at)
		}
		body += `。</p>`
		plain += "。"
		if portal != "" {
			body += fmt.Sprintf(`<p>如非本人操作，請盡快前往 <a href="%s">會員入口</a> 變更密碼。</p>`, escAttr(portal))
			plain += fmt.Sprintf(" 如非本人操作，請前往：%s", portal)
		}
	case "zh":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>账号 %s 刚刚登录成功`, esc(name), esc(email))
		plain = fmt.Sprintf("你好 %s，账号 %s 刚刚登录成功", name, email)
		if at != "" {
			body += fmt.Sprintf(`（%s）`, esc(at))
			plain += fmt.Sprintf("（%s）", at)
		}
		body += `。</p>`
		plain += "。"
		if portal != "" {
			body += fmt.Sprintf(`<p>如非本人操作，请尽快前往 <a href="%s">会员入口</a> 修改密码。</p>`, escAttr(portal))
			plain += fmt.Sprintf(" 如非本人操作，请前往：%s", portal)
		}
	default:
		body = fmt.Sprintf(`<p>Hi %s,</p><p>Your account %s just signed in`, esc(name), esc(email))
		plain = fmt.Sprintf("Hi %s, your account %s just signed in", name, email)
		if at != "" {
			body += fmt.Sprintf(` at %s`, esc(at))
			plain += fmt.Sprintf(" at %s", at)
		}
		body += `.</p>`
		plain += "."
		if portal != "" {
			body += fmt.Sprintf(`<p>If this was not you, change your password in the <a href="%s">member portal</a>.</p>`, escAttr(portal))
			plain += fmt.Sprintf(" If this was not you, visit: %s", portal)
		}
	}
	return Rendered{Subject: subject, HTMLBody: wrap(body), Plain: plain}, nil
}

func donationPaid(subject, lang string, vars map[string]string) (Rendered, error) {
	name := firstNonEmpty(vars["donor_name"], displayName(vars))
	number := vars["donation_number"]
	campaign := vars["campaign_name"]
	amount := strings.TrimSpace(vars["currency"] + " " + vars["amount"])
	var body, plain string
	switch lang {
	case "zh-hant":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>感謝你的捐款 %s`, esc(name), esc(number))
		plain = fmt.Sprintf("你好 %s，感謝你的捐款 %s", name, number)
		if campaign != "" {
			body += fmt.Sprintf(`（%s）`, esc(campaign))
			plain += fmt.Sprintf("（%s）", campaign)
		}
		body += ` 已成功收款。</p>`
		plain += " 已成功收款。"
		if amount != "" {
			body += fmt.Sprintf(`<p>金額：%s</p>`, esc(amount))
			plain += fmt.Sprintf(" 金額：%s", amount)
		}
	case "zh":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>感谢你的捐款 %s`, esc(name), esc(number))
		plain = fmt.Sprintf("你好 %s，感谢你的捐款 %s", name, number)
		if campaign != "" {
			body += fmt.Sprintf(`（%s）`, esc(campaign))
			plain += fmt.Sprintf("（%s）", campaign)
		}
		body += ` 已成功收款。</p>`
		plain += " 已成功收款。"
		if amount != "" {
			body += fmt.Sprintf(`<p>金额：%s</p>`, esc(amount))
			plain += fmt.Sprintf(" 金额：%s", amount)
		}
	default:
		body = fmt.Sprintf(`<p>Hi %s,</p><p>Thank you for donation %s`, esc(name), esc(number))
		plain = fmt.Sprintf("Hi %s, thank you for donation %s", name, number)
		if campaign != "" {
			body += fmt.Sprintf(` (%s)`, esc(campaign))
			plain += fmt.Sprintf(" (%s)", campaign)
		}
		body += `. Payment received.</p>`
		plain += ". Payment received."
		if amount != "" {
			body += fmt.Sprintf(`<p>Amount: %s</p>`, esc(amount))
			plain += fmt.Sprintf(" Amount: %s", amount)
		}
	}
	return Rendered{Subject: subject, HTMLBody: wrap(body), Plain: plain}, nil
}

func donationFailed(subject, lang string, vars map[string]string) (Rendered, error) {
	name := firstNonEmpty(vars["donor_name"], displayName(vars))
	number := vars["donation_number"]
	campaign := vars["campaign_name"]
	amount := strings.TrimSpace(vars["currency"] + " " + vars["amount"])
	var body, plain string
	switch lang {
	case "zh-hant":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>捐款 %s`, esc(name), esc(number))
		plain = fmt.Sprintf("你好 %s，捐款 %s", name, number)
		if campaign != "" {
			body += fmt.Sprintf(`（%s）`, esc(campaign))
			plain += fmt.Sprintf("（%s）", campaign)
		}
		body += ` 付款失敗。</p>`
		plain += " 付款失敗。"
		if amount != "" {
			body += fmt.Sprintf(`<p>金額：%s</p>`, esc(amount))
			plain += fmt.Sprintf(" 金額：%s", amount)
		}
	case "zh":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>捐款 %s`, esc(name), esc(number))
		plain = fmt.Sprintf("你好 %s，捐款 %s", name, number)
		if campaign != "" {
			body += fmt.Sprintf(`（%s）`, esc(campaign))
			plain += fmt.Sprintf("（%s）", campaign)
		}
		body += ` 付款失败。</p>`
		plain += " 付款失败。"
		if amount != "" {
			body += fmt.Sprintf(`<p>金额：%s</p>`, esc(amount))
			plain += fmt.Sprintf(" 金额：%s", amount)
		}
	default:
		body = fmt.Sprintf(`<p>Hi %s,</p><p>Donation %s`, esc(name), esc(number))
		plain = fmt.Sprintf("Hi %s, donation %s", name, number)
		if campaign != "" {
			body += fmt.Sprintf(` (%s)`, esc(campaign))
			plain += fmt.Sprintf(" (%s)", campaign)
		}
		body += ` could not be completed.</p>`
		plain += " could not be completed."
		if amount != "" {
			body += fmt.Sprintf(`<p>Amount: %s</p>`, esc(amount))
			plain += fmt.Sprintf(" Amount: %s", amount)
		}
	}
	return Rendered{Subject: subject, HTMLBody: wrap(body), Plain: plain}, nil
}

func eventOrderPaid(subject, lang string, vars map[string]string) (Rendered, error) {
	name := firstNonEmpty(vars["orderer_name"], displayName(vars))
	number := vars["order_number"]
	event := vars["event_name"]
	amount := strings.TrimSpace(vars["currency"] + " " + vars["amount"])
	var body, plain string
	switch lang {
	case "zh-hant":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>活動訂單 %s`, esc(name), esc(number))
		plain = fmt.Sprintf("你好 %s，活動訂單 %s", name, number)
		if event != "" {
			body += fmt.Sprintf(`（%s）`, esc(event))
			plain += fmt.Sprintf("（%s）", event)
		}
		body += ` 已確認。</p>`
		plain += " 已確認。"
		if amount != "" {
			body += fmt.Sprintf(`<p>金額：%s</p>`, esc(amount))
			plain += fmt.Sprintf(" 金額：%s", amount)
		}
	case "zh":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>活动订单 %s`, esc(name), esc(number))
		plain = fmt.Sprintf("你好 %s，活动订单 %s", name, number)
		if event != "" {
			body += fmt.Sprintf(`（%s）`, esc(event))
			plain += fmt.Sprintf("（%s）", event)
		}
		body += ` 已确认。</p>`
		plain += " 已确认。"
		if amount != "" {
			body += fmt.Sprintf(`<p>金额：%s</p>`, esc(amount))
			plain += fmt.Sprintf(" 金额：%s", amount)
		}
	default:
		body = fmt.Sprintf(`<p>Hi %s,</p><p>Event order %s`, esc(name), esc(number))
		plain = fmt.Sprintf("Hi %s, event order %s", name, number)
		if event != "" {
			body += fmt.Sprintf(` (%s)`, esc(event))
			plain += fmt.Sprintf(" (%s)", event)
		}
		body += ` is confirmed.</p>`
		plain += " is confirmed."
		if amount != "" {
			body += fmt.Sprintf(`<p>Amount: %s</p>`, esc(amount))
			plain += fmt.Sprintf(" Amount: %s", amount)
		}
	}
	return Rendered{Subject: subject, HTMLBody: wrap(body), Plain: plain}, nil
}

func eventOrderFailed(subject, lang string, vars map[string]string) (Rendered, error) {
	name := firstNonEmpty(vars["orderer_name"], displayName(vars))
	number := vars["order_number"]
	event := vars["event_name"]
	amount := strings.TrimSpace(vars["currency"] + " " + vars["amount"])
	var body, plain string
	switch lang {
	case "zh-hant":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>活動訂單 %s`, esc(name), esc(number))
		plain = fmt.Sprintf("你好 %s，活動訂單 %s", name, number)
		if event != "" {
			body += fmt.Sprintf(`（%s）`, esc(event))
			plain += fmt.Sprintf("（%s）", event)
		}
		body += ` 付款失敗。</p>`
		plain += " 付款失敗。"
		if amount != "" {
			body += fmt.Sprintf(`<p>金額：%s</p>`, esc(amount))
			plain += fmt.Sprintf(" 金額：%s", amount)
		}
	case "zh":
		body = fmt.Sprintf(`<p>你好 %s，</p><p>活动订单 %s`, esc(name), esc(number))
		plain = fmt.Sprintf("你好 %s，活动订单 %s", name, number)
		if event != "" {
			body += fmt.Sprintf(`（%s）`, esc(event))
			plain += fmt.Sprintf("（%s）", event)
		}
		body += ` 付款失败。</p>`
		plain += " 付款失败。"
		if amount != "" {
			body += fmt.Sprintf(`<p>金额：%s</p>`, esc(amount))
			plain += fmt.Sprintf(" 金额：%s", amount)
		}
	default:
		body = fmt.Sprintf(`<p>Hi %s,</p><p>Event order %s`, esc(name), esc(number))
		plain = fmt.Sprintf("Hi %s, event order %s", name, number)
		if event != "" {
			body += fmt.Sprintf(` (%s)`, esc(event))
			plain += fmt.Sprintf(" (%s)", event)
		}
		body += ` could not be completed.</p>`
		plain += " could not be completed."
		if amount != "" {
			body += fmt.Sprintf(`<p>Amount: %s</p>`, esc(amount))
			plain += fmt.Sprintf(" Amount: %s", amount)
		}
	}
	return Rendered{Subject: subject, HTMLBody: wrap(body), Plain: plain}, nil
}

func displayName(vars map[string]string) string {
	if n := strings.TrimSpace(vars["first_name"] + " " + vars["last_name"]); n != "" {
		return n
	}
	if n := firstNonEmpty(vars["donor_name"], vars["orderer_name"]); n != "" {
		return n
	}
	return "there"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if n := strings.TrimSpace(v); n != "" {
			return n
		}
	}
	return ""
}

func wrap(inner string) string {
	var b bytes.Buffer
	b.WriteString(`<!DOCTYPE html><html><body style="font-family:sans-serif;line-height:1.5">`)
	b.WriteString(inner)
	b.WriteString(`</body></html>`)
	return b.String()
}

func esc(s string) string { return html.EscapeString(s) }

func escAttr(s string) string { return html.EscapeString(s) }
