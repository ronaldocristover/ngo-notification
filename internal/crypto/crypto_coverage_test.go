package crypto_test

import (
	"testing"

	"ngo-notification/internal/crypto"
)

func TestEncrypt_InvalidKeyLength(t *testing.T) {
	if _, err := crypto.Encrypt([]byte("plaintext"), []byte("short")); err == nil {
		t.Fatal("expected error for invalid key length")
	}
}

func TestDecrypt_InvalidKeyLength(t *testing.T) {
	if _, err := crypto.Decrypt([]byte("012345678901"), []byte("short")); err == nil {
		t.Fatal("expected error for invalid key length")
	}
}
