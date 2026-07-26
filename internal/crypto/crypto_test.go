package crypto_test

import (
    "testing"

    "github.com/ronaldo/notification-svc/internal/crypto"
)

func TestEncryptDecrypt_RoundTrip(t *testing.T) {
    key := make([]byte, 32)
    for i := range key {
        key[i] = byte(i)
    }

    plaintext := []byte(`{"api_key":"SG.xxxx","from_email":"test@test.com"}`)

    ciphertext, err := crypto.Encrypt(plaintext, key)
    if err != nil {
        t.Fatal(err)
    }

    decrypted, err := crypto.Decrypt(ciphertext, key)
    if err != nil {
        t.Fatal(err)
    }

    if string(decrypted) != string(plaintext) {
        t.Errorf("got %s, want %s", decrypted, plaintext)
    }
}

func TestDecrypt_WrongKey(t *testing.T) {
    key := make([]byte, 32)

    plaintext := []byte(`{"api_key":"secret"}`)
    ciphertext, err := crypto.Encrypt(plaintext, key)
    if err != nil {
        t.Fatal(err)
    }

    wrongKey := make([]byte, 32)
    wrongKey[0] = 0xFF

    _, err = crypto.Decrypt(ciphertext, wrongKey)
    if err == nil {
        t.Fatal("expected error with wrong key")
    }
}

func TestDecrypt_ShortCiphertext(t *testing.T) {
    key := make([]byte, 32)

    _, err := crypto.Decrypt([]byte("too_short"), key)
    if err == nil {
        t.Fatal("expected error for short ciphertext")
    }
}

func TestParseEncryptionKey(t *testing.T) {
    key, err := crypto.ParseEncryptionKey("")
    if err != nil {
        t.Fatal(err)
    }
    if key != nil {
        t.Fatal("expected nil for empty key")
    }
}

func TestParseEncryptionKey_InvalidHex(t *testing.T) {
    _, err := crypto.ParseEncryptionKey("not-hex")
    if err == nil {
        t.Fatal("expected error for invalid hex")
    }
}

func TestParseEncryptionKey_WrongLength(t *testing.T) {
    _, err := crypto.ParseEncryptionKey("abcdef")
    if err == nil {
        t.Fatal("expected error for wrong length")
    }
}

func TestParseEncryptionKey_Valid(t *testing.T) {
    hexKey := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
    key, err := crypto.ParseEncryptionKey(hexKey)
    if err != nil {
        t.Fatal(err)
    }
    if len(key) != 32 {
        t.Fatalf("expected 32 bytes, got %d", len(key))
    }
}
