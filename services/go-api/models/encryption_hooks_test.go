package models

import (
	"encoding/base64"
	"strings"
	"testing"
)

func setModelEncryptionKey(testingInstance *testing.T) {
	testingInstance.Helper()
	testingInstance.Setenv("DATA_ENCRYPTION_KEY_FILE", "")
	testingInstance.Setenv("DATA_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
}

func TestHealthProfileEncryptionHooksProtectAndRestoreSensitiveFields(testingInstance *testing.T) {
	setModelEncryptionKey(testingInstance)
	profile := HealthProfile{
		ExerciseTypesJSON:       `["cardio"]`,
		DietaryPreferencesJSON:  `["balanced"]`,
		DietaryRestrictionsJSON: `[]`,
		MedicalConditions:       "mild asthma",
	}

	if encryptionError := profile.BeforeSave(nil); encryptionError != nil {
		testingInstance.Fatalf("BeforeSave returned an error: %v", encryptionError)
	}
	if !strings.HasPrefix(profile.MedicalConditions, "enc:v1:") || strings.Contains(profile.ExerciseTypesJSON, "cardio") {
		testingInstance.Fatalf("expected sensitive profile fields to be encrypted: %+v", profile)
	}
	if decryptionError := profile.AfterFind(nil); decryptionError != nil {
		testingInstance.Fatalf("AfterFind returned an error: %v", decryptionError)
	}
	if profile.MedicalConditions != "mild asthma" || profile.ExerciseTypesJSON != `["cardio"]` {
		testingInstance.Fatalf("expected sensitive fields to be restored after reading: %+v", profile)
	}
}

func TestUserEncryptionHooksProtectTOTPSecrets(testingInstance *testing.T) {
	setModelEncryptionKey(testingInstance)
	secret := "JBSWY3DPEHPK3PXP"
	user := User{TwoFactorSecret: &secret}

	if encryptionError := user.BeforeSave(nil); encryptionError != nil {
		testingInstance.Fatalf("BeforeSave returned an error: %v", encryptionError)
	}
	if user.TwoFactorSecret == nil || !strings.HasPrefix(*user.TwoFactorSecret, "enc:v1:") {
		testingInstance.Fatal("expected TOTP secret ciphertext")
	}
	if decryptionError := user.AfterFind(nil); decryptionError != nil {
		testingInstance.Fatalf("AfterFind returned an error: %v", decryptionError)
	}
	if user.TwoFactorSecret == nil || *user.TwoFactorSecret != "JBSWY3DPEHPK3PXP" {
		testingInstance.Fatal("expected decrypted TOTP secret")
	}
}
