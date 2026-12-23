package security

import (
	"encoding/base64"
	"strings"
	"testing"
)

func configureTestKey(testingInstance *testing.T, fill byte) {
	testingInstance.Helper()
	testingInstance.Setenv("DATA_ENCRYPTION_KEY_FILE", "")
	testingInstance.Setenv("DATA_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(bytesOf(fill, 32)))
}

func bytesOf(value byte, count int) []byte {
	result := make([]byte, count)
	for index := range result {
		result[index] = value
	}
	return result
}

func TestEncryptAndDecryptStringRoundTrip(testingInstance *testing.T) {
	configureTestKey(testingInstance, 7)

	encrypted, encryptionError := EncryptString("sensitive health detail")
	if encryptionError != nil {
		testingInstance.Fatalf("EncryptString returned an error: %v", encryptionError)
	}
	if encrypted == "sensitive health detail" || !strings.HasPrefix(encrypted, encryptedValuePrefix) {
		testingInstance.Fatalf("expected a versioned ciphertext, got %q", encrypted)
	}

	decrypted, decryptionError := DecryptString(encrypted)
	if decryptionError != nil {
		testingInstance.Fatalf("DecryptString returned an error: %v", decryptionError)
	}
	if decrypted != "sensitive health detail" {
		testingInstance.Fatalf("expected round trip plaintext, got %q", decrypted)
	}
}

func TestDecryptStringRejectsTampering(testingInstance *testing.T) {
	configureTestKey(testingInstance, 9)
	encrypted, _ := EncryptString("do not alter")
	tamperIndex := len(encrypted) - 5
	replacement := byte('A')
	if encrypted[tamperIndex] == replacement {
		replacement = 'B'
	}
	tampered := encrypted[:tamperIndex] + string(replacement) + encrypted[tamperIndex+1:]

	if _, decryptionError := DecryptString(tampered); decryptionError == nil {
		testingInstance.Fatal("expected tampered ciphertext to fail authentication")
	}
}

func TestDecryptStringAcceptsLegacyPlaintext(testingInstance *testing.T) {
	decrypted, decryptionError := DecryptString("legacy value")
	if decryptionError != nil || decrypted != "legacy value" {
		testingInstance.Fatalf("expected legacy plaintext compatibility, got %q and %v", decrypted, decryptionError)
	}
}
