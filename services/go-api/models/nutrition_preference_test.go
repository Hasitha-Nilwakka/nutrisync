// This file contains unit tests for the NutritionPreference GORM model, canonical Part 2
// dietary/allergy taxonomies, and field-level AES-256-GCM encryption hooks (BeforeSave, AfterSave, AfterFind).
package models

import (
	"strings"
	"testing"
)

func TestNutritionPreferenceTableNameAndCanonicalTaxonomies(testingInstance *testing.T) {
	preference := NutritionPreference{}
	if preference.TableName() != "nutrition_preferences" {
		testingInstance.Fatalf("expected table name %q, got %q", "nutrition_preferences", preference.TableName())
	}

	if len(CanonicalDietaryPreferenceSlugs) != 16 {
		testingInstance.Fatalf("expected 16 canonical dietary preference slugs, got %d", len(CanonicalDietaryPreferenceSlugs))
	}
	if len(CanonicalAllergySlugs) != 12 {
		testingInstance.Fatalf("expected 12 canonical allergy slugs, got %d", len(CanonicalAllergySlugs))
	}

	for _, dietSlug := range CanonicalDietaryPreferenceSlugs {
		if !IsCanonicalDietaryPreferenceSlug(dietSlug) {
			testingInstance.Errorf("expected %q to be recognized as a canonical dietary preference slug", dietSlug)
		}
	}
	if IsCanonicalDietaryPreferenceSlug("unknown-diet") {
		testingInstance.Error("expected unknown-diet to be rejected")
	}

	for _, allergySlug := range CanonicalAllergySlugs {
		if !IsCanonicalAllergySlug(allergySlug) {
			testingInstance.Errorf("expected %q to be recognized as a canonical allergy slug", allergySlug)
		}
	}
	if IsCanonicalAllergySlug("unknown-allergy") {
		testingInstance.Error("expected unknown-allergy to be rejected")
	}
}

func TestNutritionPreferenceEncryptionHooksBeforeSaveAfterSaveAndAfterFind(testingInstance *testing.T) {
	setModelEncryptionKey(testingInstance)

	originalPreference := NutritionPreference{
		DietaryPreferencesJSON:  `["vegetarian","gluten-free"]`,
		AllergiesJSON:           `["peanuts","shellfish"]`,
		DislikedIngredientsJSON: `["mushrooms","cilantro"]`,
		CuisinePreferencesJSON:  `["Mediterranean","Italian"]`,
	}

	// 1. BeforeSave encrypts sensitive fields with enc:v1: ciphertext prefix.
	if beforeSaveError := originalPreference.BeforeSave(nil); beforeSaveError != nil {
		testingInstance.Fatalf("BeforeSave returned unexpected error: %v", beforeSaveError)
	}

	for fieldName, encryptedValue := range map[string]string{
		"DietaryPreferencesJSON":  originalPreference.DietaryPreferencesJSON,
		"AllergiesJSON":           originalPreference.AllergiesJSON,
		"DislikedIngredientsJSON": originalPreference.DislikedIngredientsJSON,
	} {
		if !strings.HasPrefix(encryptedValue, "enc:v1:") {
			testingInstance.Fatalf("expected %s to have enc:v1: prefix after BeforeSave, got %q", fieldName, encryptedValue)
		}
	}

	if strings.Contains(originalPreference.DietaryPreferencesJSON, "vegetarian") ||
		strings.Contains(originalPreference.AllergiesJSON, "peanuts") ||
		strings.Contains(originalPreference.DislikedIngredientsJSON, "mushrooms") {
		testingInstance.Fatalf("expected plaintext values to be concealed in ciphertext: %+v", originalPreference)
	}

	// Save a copy of the database ciphertext row before AfterSave decrypts the in-memory struct.
	persistedDatabaseCopy := originalPreference

	// 2. AfterSave restores plaintext on the freshly saved in-memory struct.
	if afterSaveError := originalPreference.AfterSave(nil); afterSaveError != nil {
		testingInstance.Fatalf("AfterSave returned unexpected error: %v", afterSaveError)
	}
	if originalPreference.DietaryPreferencesJSON != `["vegetarian","gluten-free"]` ||
		originalPreference.AllergiesJSON != `["peanuts","shellfish"]` ||
		originalPreference.DislikedIngredientsJSON != `["mushrooms","cilantro"]` {
		testingInstance.Fatalf("expected AfterSave to restore plaintext in memory, got %+v", originalPreference)
	}

	// 3. AfterFind decrypts ciphertext when loading the row from PostgreSQL.
	if afterFindError := persistedDatabaseCopy.AfterFind(nil); afterFindError != nil {
		testingInstance.Fatalf("AfterFind returned unexpected error: %v", afterFindError)
	}
	if persistedDatabaseCopy.DietaryPreferencesJSON != `["vegetarian","gluten-free"]` ||
		persistedDatabaseCopy.AllergiesJSON != `["peanuts","shellfish"]` ||
		persistedDatabaseCopy.DislikedIngredientsJSON != `["mushrooms","cilantro"]` {
		testingInstance.Fatalf("expected AfterFind to decrypt persisted ciphertext, got %+v", persistedDatabaseCopy)
	}
}
