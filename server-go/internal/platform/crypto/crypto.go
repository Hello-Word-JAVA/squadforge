package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	EnvelopePrefix = "enc:v1:"
	KeyBytes       = 32
	NonceBytes     = 12
	TagBytes       = 16
)

var knownDemoMasterKeys = [][]byte{
	[]byte("0123456789abcdef0123456789abcdef"),
	[]byte("autowonder-default-master-key-32"),
	[]byte("changeme-changeme-changeme-32byt"),
}

// SecretCrypto implements AutoWonder's AesGcmSecretCrypto wire envelope (`enc:v1:<base64url_nopad(nonce||ciphertext||tag)>`)
// with multi-key rotation support (new writes seal with primary; reads authenticate against primary then previous keys).
type SecretCrypto struct {
	primary   cipher.AEAD
	fallbacks []cipher.AEAD
}

func decodeBase64MasterKey(encoded string) ([]byte, error) {
	trimmed := strings.TrimSpace(encoded)
	if trimmed == "" {
		return nil, errors.New("secret crypto master key is required")
	}
	rawKey, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		rawKey, err = base64.RawStdEncoding.DecodeString(trimmed)
		if err != nil {
			return nil, fmt.Errorf("secret crypto master key must be valid Base64: %w", err)
		}
	}
	if len(rawKey) != KeyBytes {
		clearBytes(rawKey)
		return nil, fmt.Errorf("secret crypto master key must decode to %d bytes, got %d", KeyBytes, len(rawKey))
	}
	return rawKey, nil
}

func buildAEAD(base64MasterKey string) (cipher.AEAD, error) {
	rawKey, err := decodeBase64MasterKey(base64MasterKey)
	if err != nil {
		return nil, err
	}
	defer clearBytes(rawKey)
	keyCopy := make([]byte, KeyBytes)
	copy(keyCopy, rawKey)
	block, err := aes.NewCipher(keyCopy)
	clearBytes(keyCopy)
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	aead, err := cipher.NewGCMWithNonceSize(block, NonceBytes)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}
	return aead, nil
}

func NewSecretCrypto(base64MasterKey string) (*SecretCrypto, error) {
	return NewSecretCryptoWithRotation(base64MasterKey)
}

func NewSecretCryptoWithRotation(primaryBase64 string, previousBase64Keys ...string) (*SecretCrypto, error) {
	primary, err := buildAEAD(primaryBase64)
	if err != nil {
		return nil, err
	}
	fallbacks := make([]cipher.AEAD, 0, len(previousBase64Keys))
	for _, prev := range previousBase64Keys {
		trimmed := strings.TrimSpace(prev)
		if trimmed == "" || trimmed == strings.TrimSpace(primaryBase64) {
			continue
		}
		aead, err := buildAEAD(trimmed)
		if err != nil {
			return nil, fmt.Errorf("previous master key invalid: %w", err)
		}
		fallbacks = append(fallbacks, aead)
	}
	return &SecretCrypto{primary: primary, fallbacks: fallbacks}, nil
}

// ParseBase64KeyList splits comma-separated Base64 master keys for key rotation (`AUTOWONDER_SECRET_PREVIOUS_KEYS`).
func ParseBase64KeyList(csv string) []string {
	var out []string
	for _, part := range strings.Split(csv, ",") {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// IsKnownInsecureMasterKey detects missing, invalid, low-entropy, or documentation-placeholder master keys.
func IsKnownInsecureMasterKey(base64MasterKey string) bool {
	rawKey, err := decodeBase64MasterKey(base64MasterKey)
	if err != nil {
		return true
	}
	defer clearBytes(rawKey)
	for _, demo := range knownDemoMasterKeys {
		if bytes.Equal(rawKey, demo) {
			return true
		}
	}
	allSame := true
	allSeq := true
	for i := 1; i < len(rawKey); i++ {
		if rawKey[i] != rawKey[0] {
			allSame = false
		}
		if rawKey[i] != rawKey[i-1]+1 {
			allSeq = false
		}
	}
	return allSame || allSeq
}

// GenerateMasterKeyBase64 generates a fresh 32-byte random master key encoded in standard Base64.
func GenerateMasterKeyBase64() (string, error) {
	buf := make([]byte, KeyBytes)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	defer clearBytes(buf)
	return base64.StdEncoding.EncodeToString(buf), nil
}

func (c *SecretCrypto) Encrypt(plaintext string) (string, error) {
	nonce := make([]byte, NonceBytes)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	sealed := c.primary.Seal(nil, nonce, []byte(plaintext), nil)
	envelope := make([]byte, NonceBytes+len(sealed))
	copy(envelope[:NonceBytes], nonce)
	copy(envelope[NonceBytes:], sealed)
	return EnvelopePrefix + base64.RawURLEncoding.EncodeToString(envelope), nil
}

func (c *SecretCrypto) decryptWithIndex(ciphertext string) (string, int, error) {
	if !strings.HasPrefix(ciphertext, EnvelopePrefix) {
		return "", -1, errors.New("invalid encrypted secret envelope")
	}
	encoded := strings.TrimPrefix(ciphertext, EnvelopePrefix)
	envelope, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(envelope) < NonceBytes+TagBytes {
		return "", -1, errors.New("invalid encrypted secret envelope")
	}
	nonce := envelope[:NonceBytes]
	encrypted := envelope[NonceBytes:]
	if plain, err := c.primary.Open(nil, nonce, encrypted, nil); err == nil {
		return string(plain), 0, nil
	}
	for idx, fb := range c.fallbacks {
		if plain, err := fb.Open(nil, nonce, encrypted, nil); err == nil {
			return string(plain), idx + 1, nil
		}
	}
	return "", -1, errors.New("encrypted secret authentication failed")
}

func (c *SecretCrypto) Decrypt(ciphertext string) (string, error) {
	plain, _, err := c.decryptWithIndex(ciphertext)
	return plain, err
}

// Reencrypt upgrades ciphertexts sealed with a previous master key to the active primary master key.
// If the ciphertext is already sealed with the primary key, it returns `(ciphertext, false, nil)`.
func (c *SecretCrypto) Reencrypt(ciphertext string) (string, bool, error) {
	plain, keyIdx, err := c.decryptWithIndex(ciphertext)
	if err != nil {
		return "", false, err
	}
	if keyIdx == 0 {
		return ciphertext, false, nil
	}
	upgraded, err := c.Encrypt(plain)
	if err != nil {
		return "", false, err
	}
	return upgraded, true, nil
}

func Mask(value string) string {
	runes := []rune(value)
	if len(runes) <= 4 {
		return "****"
	}
	return string(runes[:2]) + "****" + string(runes[len(runes)-2:])
}

func clearBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
