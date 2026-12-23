// This file contains unit tests for GormNutritionPreferenceRepository using a GORM dry-run database (no live PostgreSQL).
package repositories

import (
	"context"
	"testing"
	"time"

	"nutrysync/go-api/models"
)

// TestNewGormNutritionPreferenceRepositoryValidatesDatabaseConnection verifies constructor validation and interface compliance.
func TestNewGormNutritionPreferenceRepositoryValidatesDatabaseConnection(testingInstance *testing.T) {
	if _, constructorError := NewGormNutritionPreferenceRepository(nil); constructorError == nil {
		testingInstance.Fatal("expected error when initializing NewGormNutritionPreferenceRepository with nil *gorm.DB")
	}

	repository, constructorError := NewGormNutritionPreferenceRepository(createTransactionalDryRunGormDatabase(testingInstance))
	if constructorError != nil {
		testingInstance.Fatalf("expected NewGormNutritionPreferenceRepository to succeed, got: %v", constructorError)
	}

	if repository == nil {
		testingInstance.Fatal("expected non-nil NutritionPreferenceRepository")
	}
	var _ NutritionPreferenceRepository = repository
}

// TestGormNutritionPreferenceRepositoryValidatesInputsAndSetsConfirmationTimestamp verifies empty user ID rejection,
// nil preference rejection, and that a first-time upsert stamps ConfirmedFromProfileAt.
func TestGormNutritionPreferenceRepositoryValidatesInputsAndSetsConfirmationTimestamp(testingInstance *testing.T) {
	ctx := context.Background()
	repository, _ := NewGormNutritionPreferenceRepository(createTransactionalDryRunGormDatabase(testingInstance))

	if _, findError := repository.FindNutritionPreferenceByUserID(ctx, "   "); findError == nil {
		testingInstance.Fatal("expected error when userID is blank in FindNutritionPreferenceByUserID")
	}
	if _, upsertError := repository.UpsertNutritionPreferenceForUser(ctx, nil); upsertError == nil {
		testingInstance.Fatal("expected error when preference is nil in UpsertNutritionPreferenceForUser")
	}
	if _, upsertError := repository.UpsertNutritionPreferenceForUser(ctx, &models.NutritionPreference{}); upsertError == nil {
		testingInstance.Fatal("expected error when preference user ID is empty in UpsertNutritionPreferenceForUser")
	}

	beforeUpsert := time.Now().UTC().Add(-time.Second)
	savedPreference, upsertError := repository.UpsertNutritionPreferenceForUser(ctx, &models.NutritionPreference{
		UserID:                  " user-1 ",
		Timezone:                "UTC",
		DietaryPreferencesJSON:  `["vegan"]`,
		AllergiesJSON:           `[]`,
		DislikedIngredientsJSON: `[]`,
		CuisinePreferencesJSON:  `[]`,
		CalorieTargetKcal:       2000,
		ProteinTargetG:          100,
		CarbsTargetG:            250,
		FatsTargetG:             60,
		MealsPerDay:             3,
		SnacksPerDay:            1,
		MealStructureJSON:       `["breakfast","lunch","dinner"]`,
		PreferredMealTimesJSON:  `{}`,
	})
	if upsertError != nil || savedPreference == nil {
		testingInstance.Fatalf("expected dry-run upsert to succeed, got preference=%+v err=%v", savedPreference, upsertError)
	}
	if savedPreference.UserID != "user-1" {
		testingInstance.Errorf("expected trimmed user ID %q, got %q", "user-1", savedPreference.UserID)
	}
	if savedPreference.ConfirmedFromProfileAt == nil || savedPreference.ConfirmedFromProfileAt.Before(beforeUpsert) {
		testingInstance.Errorf("expected ConfirmedFromProfileAt to be stamped on first save, got %v", savedPreference.ConfirmedFromProfileAt)
	}
}
