package crypto

import (
	"strings"
	"testing"
)

func TestSecretCryptoRoundTripAndTamperDetection(t *testing.T) {
	key, err := GenerateMasterKeyBase64()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	sc, err := NewSecretCrypto(key)
	if err != nil {
		t.Fatalf("new crypto: %v", err)
	}

	plain := "sk-autowonder-secret-凭据-123456"
	enc, err := sc.Encrypt(plain)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if !strings.HasPrefix(enc, "enc:v1:") {
		t.Fatalf("missing enc:v1: prefix: %s", enc)
	}
	dec, err := sc.Decrypt(enc)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if dec != plain {
		t.Fatalf("roundtrip mismatch: got %q want %q", dec, plain)
	}

	// Tamper a middle character (avoiding trailing base64 unused low bits)
	mid := len(enc) / 2
	replacement := "A"
	if enc[mid] == 'A' {
		replacement = "Z"
	}
	tampered := enc[:mid] + replacement + enc[mid+1:]
	if _, err := sc.Decrypt(tampered); err == nil {
		t.Fatalf("expected authentication error on tampered ciphertext")
	}

	if got := Mask("abcd"); got != "****" {
		t.Fatalf("mask short string got %q", got)
	}
	if got := Mask("abcdef"); got != "ab****ef" {
		t.Fatalf("mask normal string got %q", got)
	}
}
