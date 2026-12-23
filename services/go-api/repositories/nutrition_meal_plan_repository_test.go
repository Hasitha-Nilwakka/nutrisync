// This file contains unit tests for GormNutritionMealPlanRepository using a transactional
// GORM dry-run database (no live PostgreSQL), plus pure snapshot/entry helper tests and
// strict user-scoped input validation checks.
package repositories

import (
	"context"
	"errors"
	"testing"
	"time"

	"nutrysync/go-api/models"
)

// TestNewGormNutritionMealPlanRepositoryValidatesConnectionAndInterfaces verifies constructor and interface compliance.
func TestNewGormNutritionMealPlanRepositoryValidatesConnectionAndInterfaces(testingInstance *testing.T) {
	if _, constructorError := NewGormNutritionMealPlanRepository(nil); constructorError == nil {
		testingInstance.Fatal("expected error when initializing with nil *gorm.DB")
	}
	repository, constructorError := NewGormNutritionMealPlanRepository(createTransactionalDryRunGormDatabase(testingInstance))
	if constructorError != nil {
		testingInstance.Fatalf("expected constructor to succeed, got: %v", constructorError)
	}
	if repository == nil {
		testingInstance.Fatal("expected repository to implement both MealPlanRepository and ShoppingListRepository")
	}
	var _ MealPlanRepository = repository
	var _ ShoppingListRepository = repository
}

// TestMealPlanSnapshotHelpersRoundTripAndPreserveEntries verifies snapshot JSON marshaling/unmarshaling.
func TestMealPlanSnapshotHelpersRoundTripAndPreserveEntries(testingInstance *testing.T) {
	entries := []models.MealPlanEntry{
		{ID: "entry-1", Version: 1, DayDate: "2026-12-20", SlotIndex: 0, MealType: "breakfast", Title: "Oats"},
		{ID: "entry-2", Version: 1, DayDate: "2026-12-20", SlotIndex: 1, MealType: "lunch", Title: "Bowl"},
	}
	snapshotJSON, buildError := buildMealPlanVersionSnapshotJSON(entries, `{"2026-12-20":{"calories":900}}`, "Strategy", `[{"stepNumber":1}]`)
	if buildError != nil {
		testingInstance.Fatalf("expected snapshot build to succeed, got: %v", buildError)
	}
	parsedSnapshot, parseError := parseMealPlanVersionSnapshotJSON(snapshotJSON)
	if parseError != nil {
		testingInstance.Fatalf("expected snapshot parse to succeed, got: %v", parseError)
	}
	if len(parsedSnapshot.Entries) != 2 || parsedSnapshot.Entries[1].Title != "Bowl" {
		testingInstance.Errorf("unexpected parsed snapshot entries: %+v", parsedSnapshot.Entries)
	}
	if parsedSnapshot.StrategySummary != "Strategy" || parsedSnapshot.DailyTotalsJSON != `{"2026-12-20":{"calories":900}}` {
		testingInstance.Errorf("unexpected parsed snapshot metadata: %+v", parsedSnapshot)
	}
	if _, emptyParseError := parseMealPlanVersionSnapshotJSON("   "); emptyParseError == nil {
		testingInstance.Fatal("expected blank snapshot JSON to fail parsing")
	}

	currentTime := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	prepared := prepareMealPlanEntriesForVersion(entries, "plan-1", 3, currentTime)
	if prepared[0].MealPlanID != "plan-1" || prepared[0].Version != 3 {
		testingInstance.Errorf("expected prepared entry to be scoped to plan/version, got %+v", prepared[0])
	}
	if entries[0].Version != 1 {
		testingInstance.Errorf("expected original entries slice not to be mutated, got version %d", entries[0].Version)
	}
}

// TestCreateMealPlanWithInitialVersionValidatesAndRunsDry verifies validation and initial version 1 persistence.
func TestCreateMealPlanWithInitialVersionValidatesAndRunsDry(testingInstance *testing.T) {
	repository, _ := NewGormNutritionMealPlanRepository(createTransactionalDryRunGormDatabase(testingInstance))
	ctx := context.Background()

	if _, createError := repository.CreateMealPlanWithInitialVersion(ctx, nil, nil, "reason"); createError == nil {
		testingInstance.Fatal("expected error for nil meal plan")
	}
	if _, createError := repository.CreateMealPlanWithInitialVersion(ctx, &models.MealPlan{Title: "No User"}, nil, "reason"); createError == nil {
		testingInstance.Fatal("expected error for blank user ID")
	}

	plan, createError := repository.CreateMealPlanWithInitialVersion(ctx, &models.MealPlan{
		ID: "plan-dry-run", UserID: " user-1 ", Title: "Weekly", Duration: "weekly", StartDate: "2026-12-20", EndDate: "2026-12-26",
	}, []models.MealPlanEntry{{ID: "entry-1", Title: "Oats", DayDate: "2026-12-20", MealType: "breakfast"}}, "Initial")
	if createError != nil {
		testingInstance.Fatalf("expected dry-run create to succeed, got: %v", createError)
	}
	if plan.CurrentVersion != 1 || plan.Status != "active" || plan.UserID != "user-1" {
		testingInstance.Errorf("expected version 1 active trimmed plan, got %+v", plan)
	}
}

// TestReplaceAndRestoreMealPlanVersionValidateInputsAndDryRunNotFound verifies scoped validation and missing-plan handling.
func TestReplaceAndRestoreMealPlanVersionValidateInputsAndDryRunNotFound(testingInstance *testing.T) {
	repository, _ := NewGormNutritionMealPlanRepository(createTransactionalDryRunGormDatabase(testingInstance))
	ctx := context.Background()

	if _, replaceError := repository.ReplaceMealPlanEntriesAsNewVersion(ctx, " ", "plan-1", nil, "{}", "", "", "reason"); replaceError == nil {
		testingInstance.Fatal("expected error for blank user ID in replace")
	}
	if _, replaceError := repository.ReplaceMealPlanEntriesAsNewVersion(ctx, "user-1", " ", nil, "{}", "", "", "reason"); replaceError == nil {
		testingInstance.Fatal("expected error for blank meal plan ID in replace")
	}
	if _, replaceError := repository.ReplaceMealPlanEntriesAsNewVersion(ctx, "user-1", "plan-1", nil, "{}", "", "", "reason"); !errors.Is(replaceError, ErrMealPlanNotFound) {
		testingInstance.Fatalf("expected dry-run replace to report ErrMealPlanNotFound, got: %v", replaceError)
	}

	if _, restoreError := repository.RestoreMealPlanVersion(ctx, " ", "plan-1", 1); restoreError == nil {
		testingInstance.Fatal("expected error for blank user ID in restore")
	}
	if _, restoreError := repository.RestoreMealPlanVersion(ctx, "user-1", "plan-1", 0); restoreError == nil {
		testingInstance.Fatal("expected error for non-positive target version")
	}
	if _, restoreError := repository.RestoreMealPlanVersion(ctx, "user-1", "plan-1", 1); !errors.Is(restoreError, ErrMealPlanNotFound) {
		testingInstance.Fatalf("expected dry-run restore to report ErrMealPlanNotFound, got: %v", restoreError)
	}
}

// TestMealPlanReadAndDeleteQueriesValidateUserScopingAndRunDry verifies lookup/list/delete contracts.
func TestMealPlanReadAndDeleteQueriesValidateUserScopingAndRunDry(testingInstance *testing.T) {
	repository, _ := NewGormNutritionMealPlanRepository(createTransactionalDryRunGormDatabase(testingInstance))
	ctx := context.Background()

	if _, listError := repository.ListMealPlansByUserID(ctx, "  "); listError == nil {
		testingInstance.Fatal("expected error for blank user ID in ListMealPlansByUserID")
	}
	if _, _, findError := repository.FindMealPlanWithEntriesByIDForUser(ctx, " ", "user-1"); findError == nil {
		testingInstance.Fatal("expected error for blank meal plan ID")
	}
	if _, _, findError := repository.FindMealPlanWithEntriesByIDForUser(ctx, "plan-1", " "); findError == nil {
		testingInstance.Fatal("expected error for blank user ID")
	}
	if _, versionsError := repository.ListMealPlanVersionsForUser(ctx, "user-1", " "); versionsError == nil {
		testingInstance.Fatal("expected error for blank meal plan ID in ListMealPlanVersionsForUser")
	}
	if _, entryError := repository.FindMealPlanEntryByIDForUser(ctx, "user-1", "plan-1", " "); entryError == nil {
		testingInstance.Fatal("expected error for blank entry ID")
	}
	if _, deleteError := repository.DeleteMealPlanForUser(ctx, "", "plan-1"); deleteError == nil {
		testingInstance.Fatal("expected error for blank user ID in DeleteMealPlanForUser")
	}

	if plans, listError := repository.ListMealPlansByUserID(ctx, "user-1"); listError != nil || len(plans) != 0 {
		testingInstance.Fatalf("expected dry-run empty list, got plans=%v err=%v", plans, listError)
	}
	if _, entries, findError := repository.FindMealPlanWithEntriesByIDForUser(ctx, "plan-1", "user-1"); findError != nil || len(entries) != 0 {
		testingInstance.Fatalf("expected dry-run lookup to succeed with no entries, got entries=%v err=%v", entries, findError)
	}
	if versions, versionsError := repository.ListMealPlanVersionsForUser(ctx, "user-1", "plan-1"); versionsError != nil || len(versions) != 0 {
		testingInstance.Fatalf("expected dry-run empty versions, got versions=%v err=%v", versions, versionsError)
	}
	if _, entryLookupError := repository.FindMealPlanEntryByIDForUser(ctx, "user-1", "plan-1", "entry-1"); entryLookupError != nil {
		testingInstance.Fatalf("expected dry-run entry lookup to succeed, got: %v", entryLookupError)
	}
	if deleted, deleteError := repository.DeleteMealPlanForUser(ctx, "user-1", "plan-1"); deleteError != nil || deleted {
		testingInstance.Fatalf("expected dry-run delete to report not found, got deleted=%v err=%v", deleted, deleteError)
	}
}

// TestShoppingListRepositoryValidatesScopingAndRunsDry verifies shopping list CRUD contracts.
func TestShoppingListRepositoryValidatesScopingAndRunsDry(testingInstance *testing.T) {
	repository, _ := NewGormNutritionMealPlanRepository(createTransactionalDryRunGormDatabase(testingInstance))
	ctx := context.Background()

	if _, listError := repository.ListShoppingListsByUserID(ctx, " "); listError == nil {
		testingInstance.Fatal("expected error for blank user ID in ListShoppingListsByUserID")
	}
	if _, findError := repository.FindShoppingListByIDForUser(ctx, "list-1", " "); findError == nil {
		testingInstance.Fatal("expected error for blank user ID in FindShoppingListByIDForUser")
	}
	if _, createError := repository.CreateShoppingListForUser(ctx, nil); createError == nil {
		testingInstance.Fatal("expected error for nil shopping list")
	}
	if _, createError := repository.CreateShoppingListForUser(ctx, &models.ShoppingList{Title: "No User"}); createError == nil {
		testingInstance.Fatal("expected error for blank shopping list user ID")
	}
	if _, createError := repository.CreateShoppingListForUser(ctx, &models.ShoppingList{
		ID: "list-dry-run", UserID: " user-1 ", Title: "Groceries", SourceType: "meal_plan", SourceID: "plan-1", ItemsJSON: "[]",
	}); createError != nil {
		testingInstance.Fatalf("expected dry-run shopping list create to succeed, got: %v", createError)
	}
	if _, updateError := repository.UpdateShoppingListForUser(ctx, "user-1", nil); updateError == nil {
		testingInstance.Fatal("expected error for nil shopping list in update")
	}
	if _, updateError := repository.UpdateShoppingListForUser(ctx, "user-1", &models.ShoppingList{ID: "list-1", Title: "Updated"}); !errors.Is(updateError, ErrShoppingListNotFound) {
		testingInstance.Fatalf("expected dry-run update to report ErrShoppingListNotFound, got: %v", updateError)
	}
	if _, deleteError := repository.DeleteShoppingListForUser(ctx, "user-1", " "); deleteError == nil {
		testingInstance.Fatal("expected error for blank shopping list ID in delete")
	}
	if deleted, deleteError := repository.DeleteShoppingListForUser(ctx, "user-1", "list-1"); deleteError != nil || deleted {
		testingInstance.Fatalf("expected dry-run delete to report not found, got deleted=%v err=%v", deleted, deleteError)
	}
}
