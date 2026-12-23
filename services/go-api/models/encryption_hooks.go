package models

import (
	"nutrysync/go-api/security"

	"gorm.io/gorm"
)

func encryptSensitiveString(value *string) error {
	if !security.EncryptionEnabled() {
		return nil
	}
	encrypted, encryptionError := security.EncryptString(*value)
	if encryptionError == nil {
		*value = encrypted
	}
	return encryptionError
}

func decryptSensitiveString(value *string) error {
	decrypted, decryptionError := security.DecryptString(*value)
	if decryptionError == nil {
		*value = decrypted
	}
	return decryptionError
}

func encryptOptionalSensitiveString(value **string) error {
	if *value == nil {
		return nil
	}
	return encryptSensitiveString(*value)
}

func decryptOptionalSensitiveString(value **string) error {
	if *value == nil {
		return nil
	}
	return decryptSensitiveString(*value)
}

// BeforeSave encrypts TOTP secrets before the User row is persisted.
func (user *User) BeforeSave(_ *gorm.DB) error {
	if encryptionError := encryptOptionalSensitiveString(&user.TwoFactorSecret); encryptionError != nil {
		return encryptionError
	}
	return encryptOptionalSensitiveString(&user.TwoFactorPendingSecret)
}

func (user *User) decryptSensitiveFields() error {
	if decryptionError := decryptOptionalSensitiveString(&user.TwoFactorSecret); decryptionError != nil {
		return decryptionError
	}
	return decryptOptionalSensitiveString(&user.TwoFactorPendingSecret)
}

func (user *User) AfterSave(_ *gorm.DB) error { return user.decryptSensitiveFields() }
func (user *User) AfterFind(_ *gorm.DB) error { return user.decryptSensitiveFields() }

// BeforeSave encrypts OAuth provider email addresses before persistence.
func (account *Account) BeforeSave(_ *gorm.DB) error {
	return encryptSensitiveString(&account.ProviderEmail)
}
func (account *Account) AfterSave(_ *gorm.DB) error {
	return decryptSensitiveString(&account.ProviderEmail)
}
func (account *Account) AfterFind(_ *gorm.DB) error {
	return decryptSensitiveString(&account.ProviderEmail)
}

func (profile *HealthProfile) transformSensitiveFields(transform func(*string) error) error {
	fields := []*string{
		&profile.ExerciseTypesJSON,
		&profile.DietaryPreferencesJSON,
		&profile.DietaryRestrictionsJSON,
		&profile.MedicalConditions,
	}
	for _, field := range fields {
		if transformationError := transform(field); transformationError != nil {
			return transformationError
		}
	}
	return nil
}

// BeforeSave encrypts free-text and JSON health-profile fields at the application layer.
func (profile *HealthProfile) BeforeSave(_ *gorm.DB) error {
	return profile.transformSensitiveFields(encryptSensitiveString)
}
func (profile *HealthProfile) AfterSave(_ *gorm.DB) error {
	return profile.transformSensitiveFields(decryptSensitiveString)
}
func (profile *HealthProfile) AfterFind(_ *gorm.DB) error {
	return profile.transformSensitiveFields(decryptSensitiveString)
}

func (entry *ActivityEntry) BeforeSave(_ *gorm.DB) error {
	return encryptSensitiveString(&entry.Notes)
}
func (entry *ActivityEntry) AfterSave(_ *gorm.DB) error { return decryptSensitiveString(&entry.Notes) }
func (entry *ActivityEntry) AfterFind(_ *gorm.DB) error { return decryptSensitiveString(&entry.Notes) }

func (snapshot *WellnessSnapshot) BeforeSave(_ *gorm.DB) error {
	return encryptSensitiveString(&snapshot.MilestonesJSON)
}
func (snapshot *WellnessSnapshot) AfterSave(_ *gorm.DB) error {
	return decryptSensitiveString(&snapshot.MilestonesJSON)
}
func (snapshot *WellnessSnapshot) AfterFind(_ *gorm.DB) error {
	return decryptSensitiveString(&snapshot.MilestonesJSON)
}

func (record *AIInsightRecord) transformSensitiveFields(transform func(*string) error) error {
	fields := []*string{
		&record.HealthStatusAnalysis,
		&record.ProgressEvaluation,
		&record.RecommendationsJSON,
		&record.WeeklySummary,
		&record.MonthlySummary,
	}
	for _, field := range fields {
		if transformationError := transform(field); transformationError != nil {
			return transformationError
		}
	}
	return nil
}

// BeforeSave encrypts generated health narratives and recommendation payloads.
func (record *AIInsightRecord) BeforeSave(_ *gorm.DB) error {
	return record.transformSensitiveFields(encryptSensitiveString)
}
func (record *AIInsightRecord) AfterSave(_ *gorm.DB) error {
	return record.transformSensitiveFields(decryptSensitiveString)
}
func (record *AIInsightRecord) AfterFind(_ *gorm.DB) error {
	return record.transformSensitiveFields(decryptSensitiveString)
}

func (preference *NutritionPreference) transformSensitiveFields(transform func(*string) error) error {
	fields := []*string{
		&preference.DietaryPreferencesJSON,
		&preference.AllergiesJSON,
		&preference.DislikedIngredientsJSON,
	}
	for _, field := range fields {
		if transformationError := transform(field); transformationError != nil {
			return transformationError
		}
	}
	return nil
}

// BeforeSave encrypts sensitive nutrition preference JSON fields at the application layer before persistence.
func (preference *NutritionPreference) BeforeSave(_ *gorm.DB) error {
	return preference.transformSensitiveFields(encryptSensitiveString)
}

// AfterSave decrypts sensitive nutrition preference JSON fields back into plaintext in memory after persistence.
func (preference *NutritionPreference) AfterSave(_ *gorm.DB) error {
	return preference.transformSensitiveFields(decryptSensitiveString)
}

// AfterFind decrypts sensitive nutrition preference JSON fields after loading a NutritionPreference row.
func (preference *NutritionPreference) AfterFind(_ *gorm.DB) error {
	return preference.transformSensitiveFields(decryptSensitiveString)
}
