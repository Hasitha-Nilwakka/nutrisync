// Package security provides application-level protection for sensitive values.
package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

const encryptedValuePrefix = "enc:v1:"

// DataEncryptionKey loads the 32-byte AES key from DATA_ENCRYPTION_KEY or
// DATA_ENCRYPTION_KEY_FILE. The value must be base64 encoded.
func DataEncryptionKey() ([]byte, error) {
	encodedKey := strings.TrimSpace(os.Getenv("DATA_ENCRYPTION_KEY"))
	if encodedKey == "" {
		keyFile := strings.TrimSpace(os.Getenv("DATA_ENCRYPTION_KEY_FILE"))
		if keyFile != "" {
			keyBytes, readError := os.ReadFile(keyFile)
			if readError != nil {
				return nil, fmt.Errorf("read data encryption key: %w", readError)
			}
			encodedKey = strings.TrimSpace(string(keyBytes))
		}
	}
	if encodedKey == "" {
		return nil, errors.New("data encryption key is not configured")
	}

	key, decodeError := base64.StdEncoding.DecodeString(encodedKey)
	if decodeError != nil {
		return nil, fmt.Errorf("decode data encryption key: %w", decodeError)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("data encryption key must decode to 32 bytes, got %d", len(key))
	}
	return key, nil
}

// EncryptionEnabled reports whether an encryption key source is configured.
func EncryptionEnabled() bool {
	return strings.TrimSpace(os.Getenv("DATA_ENCRYPTION_KEY")) != "" ||
		strings.TrimSpace(os.Getenv("DATA_ENCRYPTION_KEY_FILE")) != ""
}

// EncryptString encrypts plaintext with AES-256-GCM. Empty strings remain
// empty and already-encrypted values are returned unchanged.
func EncryptString(plaintext string) (string, error) {
	if plaintext == "" || strings.HasPrefix(plaintext, encryptedValuePrefix) {
		return plaintext, nil
	}
	key, keyError := DataEncryptionKey()
	if keyError != nil {
		return "", keyError
	}
	block, cipherError := aes.NewCipher(key)
	if cipherError != nil {
		return "", cipherError
	}
	gcm, gcmError := cipher.NewGCM(block)
	if gcmError != nil {
		return "", gcmError
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, randomError := rand.Read(nonce); randomError != nil {
		return "", fmt.Errorf("generate encryption nonce: %w", randomError)
	}
	ciphertext := gcm.Seal(nil, nonce, []byte(plaintext), nil)
	payload := append(nonce, ciphertext...)
	return encryptedValuePrefix + base64.RawStdEncoding.EncodeToString(payload), nil
}

// DecryptString decrypts an AES-256-GCM value. Unprefixed values are treated
// as legacy plaintext so deployments can migrate existing rows gradually.
func DecryptString(value string) (string, error) {
	if value == "" || !strings.HasPrefix(value, encryptedValuePrefix) {
		return value, nil
	}
	key, keyError := DataEncryptionKey()
	if keyError != nil {
		return "", keyError
	}
	payload, decodeError := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(value, encryptedValuePrefix))
	if decodeError != nil {
		return "", fmt.Errorf("decode encrypted value: %w", decodeError)
	}
	block, cipherError := aes.NewCipher(key)
	if cipherError != nil {
		return "", cipherError
	}
	gcm, gcmError := cipher.NewGCM(block)
	if gcmError != nil {
		return "", gcmError
	}
	if len(payload) < gcm.NonceSize() {
		return "", errors.New("encrypted value is shorter than its nonce")
	}
	plaintext, openError := gcm.Open(nil, payload[:gcm.NonceSize()], payload[gcm.NonceSize():], nil)
	if openError != nil {
		return "", errors.New("encrypted value authentication failed")
	}
	return string(plaintext), nil
}
