package api

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	sendGridSignatureHeader = "X-Twilio-Email-Event-Webhook-Signature"
	sendGridTimestampHeader = "X-Twilio-Email-Event-Webhook-Timestamp"
	defaultWebhookMaxAge    = 5 * time.Minute
)

type WebhookVerifier struct {
	PublicKey     *ecdsa.PublicKey
	MaxAge        time.Duration
	AllowUnsigned bool
}

func NewWebhookVerifier(publicKey string, maxAge time.Duration, allowUnsigned bool) (*WebhookVerifier, error) {
	if maxAge <= 0 {
		maxAge = defaultWebhookMaxAge
	}
	if strings.TrimSpace(publicKey) == "" {
		return &WebhookVerifier{MaxAge: maxAge, AllowUnsigned: allowUnsigned}, nil
	}
	key, err := parseWebhookPublicKey(publicKey)
	if err != nil {
		return nil, err
	}
	return &WebhookVerifier{PublicKey: key, MaxAge: maxAge, AllowUnsigned: allowUnsigned}, nil
}

func AllowUnsignedWebhookVerifier() *WebhookVerifier {
	return &WebhookVerifier{MaxAge: defaultWebhookMaxAge, AllowUnsigned: true}
}

func (v *WebhookVerifier) Verify(signature, timestamp string, body []byte) error {
	if v == nil {
		return errors.New("webhook verifier not configured")
	}
	if v.AllowUnsigned {
		return nil
	}
	if v.PublicKey == nil {
		return errors.New("webhook public key not configured")
	}
	if signature == "" || timestamp == "" {
		return errors.New("missing webhook signature headers")
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid webhook timestamp: %w", err)
	}
	maxAge := v.MaxAge
	if maxAge <= 0 {
		maxAge = defaultWebhookMaxAge
	}
	now := time.Now()
	eventTime := time.Unix(ts, 0)
	if eventTime.Before(now.Add(-maxAge)) || eventTime.After(now.Add(maxAge)) {
		return errors.New("webhook timestamp outside allowed window")
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return fmt.Errorf("decode webhook signature: %w", err)
	}
	payload := make([]byte, 0, len(timestamp)+len(body))
	payload = append(payload, timestamp...)
	payload = append(payload, body...)
	sum := sha256.Sum256(payload)
	if !ecdsa.VerifyASN1(v.PublicKey, sum[:], sig) {
		return errors.New("invalid webhook signature")
	}
	return nil
}

func parseWebhookPublicKey(raw string) (*ecdsa.PublicKey, error) {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), `\n`, "\n")
	var der []byte
	if block, _ := pem.Decode([]byte(raw)); block != nil {
		der = block.Bytes
	} else {
		decoded, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return nil, fmt.Errorf("decode webhook public key: %w", err)
		}
		der = decoded
	}
	keyAny, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, fmt.Errorf("parse webhook public key: %w", err)
	}
	key, ok := keyAny.(*ecdsa.PublicKey)
	if !ok {
		return nil, errors.New("webhook public key is not ECDSA")
	}
	return key, nil
}
