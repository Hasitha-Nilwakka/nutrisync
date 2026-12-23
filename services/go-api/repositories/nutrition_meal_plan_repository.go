// This file defines the user-scoped transactional GORM repository for Part 2 meal plans,
// immutable meal plan versions, and shopping lists. Every query scopes strictly by user_id
// so one authenticated user can never read or mutate another user's meal data.
package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"nutrysync/go-api/models"
)

// Sentinel repository errors returned when a user-scoped resource cannot be found.
var (
	ErrMealPlanNotFound        = errors.New("meal plan not found")
	ErrMealPlanVersionNotFound = errors.New("meal plan version not found")
	ErrShoppingListNotFound    = errors.New("shopping list not found")
)

// MealPlanRepository defines user-scoped CRUD and immutable versioning operations for meal plans.
type MealPlanRepository interface {
	CreateMealPlanWithInitialVersion(ctx context.Context, mealPlan *models.MealPlan, entries []models.MealPlanEntry, changeReason string) (*models.MealPlan, error)
	ReplaceMealPlanEntriesAsNewVersion(ctx context.Context, userID string, mealPlanID string, newEntries []models.MealPlanEntry, newDailyTotalsJSON string, newStrategySummary string, newPipelineStepsJSON string, changeReason string) (*models.MealPlan, error)
	RestoreMealPlanVersion(ctx context.Context, userID string, mealPlanID string, targetVersionNumber int) (*models.MealPlan, error)
	ListMealPlansByUserID(ctx context.Context, userID string) ([]models.MealPlan, error)
	FindMealPlanWithEntriesByIDForUser(ctx context.Context, mealPlanID string, userID string) (*models.MealPlan, []models.MealPlanEntry, error)
	ListMealPlanVersionsForUser(ctx context.Context, userID string, mealPlanID string) ([]models.MealPlanVersion, error)
	DeleteMealPlanForUser(ctx context.Context, userID string, mealPlanID string) (bool, error)
	FindMealPlanEntryByIDForUser(ctx context.Context, userID string, mealPlanID string, entryID string) (*models.MealPlanEntry, error)
}

// ShoppingListRepository defines user-scoped CRUD operations for generated shopping lists.
type ShoppingListRepository interface {
	ListShoppingListsByUserID(ctx context.Context, userID string) ([]models.ShoppingList, error)
	FindShoppingListByIDForUser(ctx context.Context, shoppingListID string, userID string) (*models.ShoppingList, error)
	CreateShoppingListForUser(ctx context.Context, shoppingList *models.ShoppingList) (*models.ShoppingList, error)
	UpdateShoppingListForUser(ctx context.Context, userID string, shoppingList *models.ShoppingList) (*models.ShoppingList, error)
	DeleteShoppingListForUser(ctx context.Context, userID string, shoppingListID string) (bool, error)
}

// GormNutritionMealPlanRepository implements both MealPlanRepository and ShoppingListRepository using GORM.
type GormNutritionMealPlanRepository struct {
	databaseConnection *gorm.DB
}

// NewGormNutritionMealPlanRepository constructs a GormNutritionMealPlanRepository after verifying databaseConnection is non-nil.
func NewGormNutritionMealPlanRepository(databaseConnection *gorm.DB) (*GormNutritionMealPlanRepository, error) {
	if databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	return &GormNutritionMealPlanRepository{
		databaseConnection: databaseConnection,
	}, nil
}

// validateNonBlankRepositoryValue returns a descriptive error when value is blank.
func validateNonBlankRepositoryValue(value string, fieldName string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s must not be empty", fieldName)
	}
	return nil
}

// buildMealPlanVersionSnapshotJSON marshals the immutable snapshot payload for a meal plan version.
func buildMealPlanVersionSnapshotJSON(
	entries []models.MealPlanEntry,
	dailyTotalsJSON string,
	strategySummary string,
	pipelineStepsJSON string,
) (string, error) {
	snapshotEntries := make([]models.MealPlanEntry, len(entries))
	copy(snapshotEntries, entries)
	snapshot := models.MealPlanVersionSnapshot{
		Entries:           snapshotEntries,
		DailyTotalsJSON:   dailyTotalsJSON,
		StrategySummary:   strategySummary,
		PipelineStepsJSON: pipelineStepsJSON,
	}
	encodedSnapshot, marshalError := json.Marshal(snapshot)
	if marshalError != nil {
		return "", marshalError
	}
	return string(encodedSnapshot), nil
}

// parseMealPlanVersionSnapshotJSON decodes a stored MealPlanVersion.SnapshotJSON payload.
func parseMealPlanVersionSnapshotJSON(snapshotJSON string) (*models.MealPlanVersionSnapshot, error) {
	if strings.TrimSpace(snapshotJSON) == "" {
		return nil, errors.New("meal plan version snapshot must not be empty")
	}
	var snapshot models.MealPlanVersionSnapshot
	if unmarshalError := json.Unmarshal([]byte(snapshotJSON), &snapshot); unmarshalError != nil {
		return nil, unmarshalError
	}
	if snapshot.Entries == nil {
		snapshot.Entries = []models.MealPlanEntry{}
	}
	return &snapshot, nil
}

// prepareMealPlanEntriesForVersion copies entries, attaches their plan ID/version, and resets timestamps for reinsertion.
func prepareMealPlanEntriesForVersion(
	entries []models.MealPlanEntry,
	mealPlanID string,
	version int,
	currentTime time.Time,
) []models.MealPlanEntry {
	prepared := make([]models.MealPlanEntry, 0, len(entries))
	for _, entry := range entries {
		entryCopy := entry
		entryCopy.MealPlanID = mealPlanID
		entryCopy.Version = version
		entryCopy.CreatedAt = currentTime
		entryCopy.UpdatedAt = currentTime
		prepared = append(prepared, entryCopy)
	}
	return prepared
}

// CreateMealPlanWithInitialVersion inserts a MealPlan (CurrentVersion=1), its entries, and version 1 in one transaction.
func (repository *GormNutritionMealPlanRepository) CreateMealPlanWithInitialVersion(
	ctx context.Context,
	mealPlan *models.MealPlan,
	entries []models.MealPlanEntry,
	changeReason string,
) (*models.MealPlan, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if mealPlan == nil {
		return nil, errors.New("meal plan must not be nil")
	}
	trimmedUserID := strings.TrimSpace(mealPlan.UserID)
	if trimmedUserID == "" {
		return nil, errors.New("meal plan user ID must not be empty")
	}
	mealPlan.UserID = trimmedUserID
	mealPlan.CurrentVersion = 1
	if strings.TrimSpace(mealPlan.Status) == "" {
		mealPlan.Status = "active"
	}

	currentTimeUTC := time.Now().UTC()
	transactionError := repository.databaseConnection.WithContext(ctx).Transaction(func(transactionDB *gorm.DB) error {
		if mealPlan.CreatedAt.IsZero() {
			mealPlan.CreatedAt = currentTimeUTC
		}
		mealPlan.UpdatedAt = currentTimeUTC
		if createError := transactionDB.Create(mealPlan).Error; createError != nil {
			return createError
		}

		preparedEntries := prepareMealPlanEntriesForVersion(entries, mealPlan.ID, 1, currentTimeUTC)
		if len(preparedEntries) > 0 {
			if createError := transactionDB.Create(&preparedEntries).Error; createError != nil {
				return createError
			}
		}

		snapshotJSON, snapshotError := buildMealPlanVersionSnapshotJSON(
			preparedEntries,
			mealPlan.DailyTotalsJSON,
			mealPlan.AIStrategySummary,
			mealPlan.PipelineStepsJSON,
		)
		if snapshotError != nil {
			return snapshotError
		}

		versionRecord := models.MealPlanVersion{
			MealPlanID:    mealPlan.ID,
			VersionNumber: 1,
			ChangeReason:  strings.TrimSpace(changeReason),
			SnapshotJSON:  snapshotJSON,
			CreatedAt:     currentTimeUTC,
		}
		return transactionDB.Create(&versionRecord).Error
	})
	if transactionError != nil {
		return nil, transactionError
	}

	return mealPlan, nil
}

// ReplaceMealPlanEntriesAsNewVersion atomically increments CurrentVersion, replaces active entries,
// updates summary totals, and appends an immutable MealPlanVersion snapshot.
func (repository *GormNutritionMealPlanRepository) ReplaceMealPlanEntriesAsNewVersion(
	ctx context.Context,
	userID string,
	mealPlanID string,
	newEntries []models.MealPlanEntry,
	newDailyTotalsJSON string,
	newStrategySummary string,
	newPipelineStepsJSON string,
	changeReason string,
) (*models.MealPlan, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(mealPlanID, "meal plan ID"); validationError != nil {
		return nil, validationError
	}
	trimmedUserID := strings.TrimSpace(userID)
	trimmedMealPlanID := strings.TrimSpace(mealPlanID)

	var updatedPlan models.MealPlan
	transactionError := repository.databaseConnection.WithContext(ctx).Transaction(func(transactionDB *gorm.DB) error {
		var planRecord models.MealPlan
		lookupResult := transactionDB.Where("id = ? AND user_id = ?", trimmedMealPlanID, trimmedUserID).First(&planRecord)
		if lookupResult.Error != nil {
			if errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) {
				return ErrMealPlanNotFound
			}
			return lookupResult.Error
		}
		if strings.TrimSpace(planRecord.ID) == "" {
			return ErrMealPlanNotFound
		}

		currentTimeUTC := time.Now().UTC()
		newVersionNumber := planRecord.CurrentVersion + 1
		if newVersionNumber < 1 {
			newVersionNumber = 1
		}

		if deleteError := transactionDB.Where("meal_plan_id = ?", planRecord.ID).Delete(&models.MealPlanEntry{}).Error; deleteError != nil {
			return deleteError
		}

		preparedEntries := prepareMealPlanEntriesForVersion(newEntries, planRecord.ID, newVersionNumber, currentTimeUTC)
		if len(preparedEntries) > 0 {
			if createError := transactionDB.Create(&preparedEntries).Error; createError != nil {
				return createError
			}
		}

		updateResult := transactionDB.Model(&models.MealPlan{}).
			Where("id = ? AND user_id = ?", planRecord.ID, trimmedUserID).
			Updates(map[string]any{
				"current_version":     newVersionNumber,
				"daily_totals_json":   newDailyTotalsJSON,
				"ai_strategy_summary": newStrategySummary,
				"pipeline_steps_json": newPipelineStepsJSON,
				"updated_at":          currentTimeUTC,
			})
		if updateResult.Error != nil {
			return updateResult.Error
		}

		snapshotJSON, snapshotError := buildMealPlanVersionSnapshotJSON(
			preparedEntries,
			newDailyTotalsJSON,
			newStrategySummary,
			newPipelineStepsJSON,
		)
		if snapshotError != nil {
			return snapshotError
		}
		versionRecord := models.MealPlanVersion{
			MealPlanID:    planRecord.ID,
			VersionNumber: newVersionNumber,
			ChangeReason:  strings.TrimSpace(changeReason),
			SnapshotJSON:  snapshotJSON,
			CreatedAt:     currentTimeUTC,
		}
		if createVersionError := transactionDB.Create(&versionRecord).Error; createVersionError != nil {
			return createVersionError
		}

		planRecord.CurrentVersion = newVersionNumber
		planRecord.DailyTotalsJSON = newDailyTotalsJSON
		planRecord.AIStrategySummary = newStrategySummary
		planRecord.PipelineStepsJSON = newPipelineStepsJSON
		planRecord.UpdatedAt = currentTimeUTC
		updatedPlan = planRecord
		return nil
	})
	if transactionError != nil {
		return nil, transactionError
	}

	return &updatedPlan, nil
}

// RestoreMealPlanVersion restores targetVersionNumber's immutable snapshot as a new version CurrentVersion+1.
func (repository *GormNutritionMealPlanRepository) RestoreMealPlanVersion(
	ctx context.Context,
	userID string,
	mealPlanID string,
	targetVersionNumber int,
) (*models.MealPlan, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(mealPlanID, "meal plan ID"); validationError != nil {
		return nil, validationError
	}
	if targetVersionNumber < 1 {
		return nil, errors.New("target version number must be at least 1")
	}
	trimmedUserID := strings.TrimSpace(userID)
	trimmedMealPlanID := strings.TrimSpace(mealPlanID)

	var restoredPlan models.MealPlan
	transactionError := repository.databaseConnection.WithContext(ctx).Transaction(func(transactionDB *gorm.DB) error {
		var planRecord models.MealPlan
		lookupResult := transactionDB.Where("id = ? AND user_id = ?", trimmedMealPlanID, trimmedUserID).First(&planRecord)
		if lookupResult.Error != nil {
			if errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) {
				return ErrMealPlanNotFound
			}
			return lookupResult.Error
		}
		if strings.TrimSpace(planRecord.ID) == "" {
			return ErrMealPlanNotFound
		}

		var targetVersion models.MealPlanVersion
		versionLookup := transactionDB.
			Where("meal_plan_id = ? AND version_number = ?", planRecord.ID, targetVersionNumber).
			First(&targetVersion)
		if versionLookup.Error != nil {
			if errors.Is(versionLookup.Error, gorm.ErrRecordNotFound) {
				return ErrMealPlanVersionNotFound
			}
			return versionLookup.Error
		}
		if strings.TrimSpace(targetVersion.ID) == "" && strings.TrimSpace(targetVersion.SnapshotJSON) == "" {
			return ErrMealPlanVersionNotFound
		}

		snapshot, snapshotError := parseMealPlanVersionSnapshotJSON(targetVersion.SnapshotJSON)
		if snapshotError != nil {
			return snapshotError
		}

		currentTimeUTC := time.Now().UTC()
		newVersionNumber := planRecord.CurrentVersion + 1
		if newVersionNumber < 1 {
			newVersionNumber = 1
		}

		if deleteError := transactionDB.Where("meal_plan_id = ?", planRecord.ID).Delete(&models.MealPlanEntry{}).Error; deleteError != nil {
			return deleteError
		}

		preparedEntries := prepareMealPlanEntriesForVersion(snapshot.Entries, planRecord.ID, newVersionNumber, currentTimeUTC)
		if len(preparedEntries) > 0 {
			if createError := transactionDB.Create(&preparedEntries).Error; createError != nil {
				return createError
			}
		}

		updateResult := transactionDB.Model(&models.MealPlan{}).
			Where("id = ? AND user_id = ?", planRecord.ID, trimmedUserID).
			Updates(map[string]any{
				"current_version":     newVersionNumber,
				"daily_totals_json":   snapshot.DailyTotalsJSON,
				"ai_strategy_summary": snapshot.StrategySummary,
				"pipeline_steps_json": snapshot.PipelineStepsJSON,
				"updated_at":          currentTimeUTC,
			})
		if updateResult.Error != nil {
			return updateResult.Error
		}

		snapshotJSON, snapshotBuildError := buildMealPlanVersionSnapshotJSON(
			preparedEntries,
			snapshot.DailyTotalsJSON,
			snapshot.StrategySummary,
			snapshot.PipelineStepsJSON,
		)
		if snapshotBuildError != nil {
			return snapshotBuildError
		}
		versionRecord := models.MealPlanVersion{
			MealPlanID:    planRecord.ID,
			VersionNumber: newVersionNumber,
			ChangeReason:  fmt.Sprintf("Restored from version %d", targetVersionNumber),
			SnapshotJSON:  snapshotJSON,
			CreatedAt:     currentTimeUTC,
		}
		if createVersionError := transactionDB.Create(&versionRecord).Error; createVersionError != nil {
			return createVersionError
		}

		planRecord.CurrentVersion = newVersionNumber
		planRecord.DailyTotalsJSON = snapshot.DailyTotalsJSON
		planRecord.AIStrategySummary = snapshot.StrategySummary
		planRecord.PipelineStepsJSON = snapshot.PipelineStepsJSON
		planRecord.UpdatedAt = currentTimeUTC
		restoredPlan = planRecord
		return nil
	})
	if transactionError != nil {
		return nil, transactionError
	}

	return &restoredPlan, nil
}

// ListMealPlansByUserID returns all meal plans belonging to userID, newest first.
func (repository *GormNutritionMealPlanRepository) ListMealPlansByUserID(
	ctx context.Context,
	userID string,
) ([]models.MealPlan, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}

	var plans []models.MealPlan
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("user_id = ?", strings.TrimSpace(userID)).
		Order("created_at DESC").
		Find(&plans)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}
	if plans == nil {
		plans = []models.MealPlan{}
	}
	return plans, nil
}

// FindMealPlanWithEntriesByIDForUser returns a user-owned meal plan and its current active entries,
// or (nil, nil, nil) when the plan does not exist or belongs to a different user.
func (repository *GormNutritionMealPlanRepository) FindMealPlanWithEntriesByIDForUser(
	ctx context.Context,
	mealPlanID string,
	userID string,
) (*models.MealPlan, []models.MealPlanEntry, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(mealPlanID, "meal plan ID"); validationError != nil {
		return nil, nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, nil, validationError
	}

	var planRecord models.MealPlan
	planResult := repository.databaseConnection.WithContext(ctx).
		Where("id = ? AND user_id = ?", strings.TrimSpace(mealPlanID), strings.TrimSpace(userID)).
		First(&planRecord)
	if planResult.Error != nil {
		if errors.Is(planResult.Error, gorm.ErrRecordNotFound) {
			return nil, nil, nil
		}
		return nil, nil, planResult.Error
	}

	var entries []models.MealPlanEntry
	entriesResult := repository.databaseConnection.WithContext(ctx).
		Where("meal_plan_id = ? AND version = ?", planRecord.ID, planRecord.CurrentVersion).
		Order("day_date ASC, slot_index ASC, created_at ASC").
		Find(&entries)
	if entriesResult.Error != nil {
		return nil, nil, entriesResult.Error
	}
	if entries == nil {
		entries = []models.MealPlanEntry{}
	}
	return &planRecord, entries, nil
}

// ListMealPlanVersionsForUser returns a user-owned plan's immutable versions ordered by version number.
func (repository *GormNutritionMealPlanRepository) ListMealPlanVersionsForUser(
	ctx context.Context,
	userID string,
	mealPlanID string,
) ([]models.MealPlanVersion, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(mealPlanID, "meal plan ID"); validationError != nil {
		return nil, validationError
	}

	var versions []models.MealPlanVersion
	queryResult := repository.databaseConnection.WithContext(ctx).
		Model(&models.MealPlanVersion{}).
		Select("meal_plan_versions.*").
		Joins("JOIN meal_plans ON meal_plans.id = meal_plan_versions.meal_plan_id").
		Where("meal_plan_versions.meal_plan_id = ? AND meal_plans.user_id = ?", strings.TrimSpace(mealPlanID), strings.TrimSpace(userID)).
		Order("meal_plan_versions.version_number ASC").
		Find(&versions)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}
	if versions == nil {
		versions = []models.MealPlanVersion{}
	}
	return versions, nil
}

// DeleteMealPlanForUser deletes a user-owned meal plan and its entries/versions, returning false when not found.
func (repository *GormNutritionMealPlanRepository) DeleteMealPlanForUser(
	ctx context.Context,
	userID string,
	mealPlanID string,
) (bool, error) {
	if repository == nil || repository.databaseConnection == nil {
		return false, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return false, validationError
	}
	if validationError := validateNonBlankRepositoryValue(mealPlanID, "meal plan ID"); validationError != nil {
		return false, validationError
	}
	trimmedUserID := strings.TrimSpace(userID)
	trimmedMealPlanID := strings.TrimSpace(mealPlanID)

	deleted := false
	transactionError := repository.databaseConnection.WithContext(ctx).Transaction(func(transactionDB *gorm.DB) error {
		var planRecord models.MealPlan
		lookupResult := transactionDB.Where("id = ? AND user_id = ?", trimmedMealPlanID, trimmedUserID).First(&planRecord)
		if lookupResult.Error != nil {
			if errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) {
				return nil
			}
			return lookupResult.Error
		}
		if strings.TrimSpace(planRecord.ID) == "" {
			return nil
		}

		if deleteEntriesError := transactionDB.Where("meal_plan_id = ?", planRecord.ID).Delete(&models.MealPlanEntry{}).Error; deleteEntriesError != nil {
			return deleteEntriesError
		}
		if deleteVersionsError := transactionDB.Where("meal_plan_id = ?", planRecord.ID).Delete(&models.MealPlanVersion{}).Error; deleteVersionsError != nil {
			return deleteVersionsError
		}
		if deletePlanError := transactionDB.Where("id = ? AND user_id = ?", planRecord.ID, trimmedUserID).Delete(&models.MealPlan{}).Error; deletePlanError != nil {
			return deletePlanError
		}
		deleted = true
		return nil
	})
	if transactionError != nil {
		return false, transactionError
	}

	return deleted, nil
}

// FindMealPlanEntryByIDForUser returns a user-owned entry; an empty mealPlanID searches across all user plans.
func (repository *GormNutritionMealPlanRepository) FindMealPlanEntryByIDForUser(
	ctx context.Context,
	userID string,
	mealPlanID string,
	entryID string,
) (*models.MealPlanEntry, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(entryID, "entry ID"); validationError != nil {
		return nil, validationError
	}

	queryBuilder := repository.databaseConnection.WithContext(ctx).
		Where("id = ?", strings.TrimSpace(entryID)).
		Where("EXISTS (SELECT 1 FROM meal_plans WHERE meal_plans.id = meal_plan_entries.meal_plan_id AND meal_plans.user_id = ?)", strings.TrimSpace(userID))
	if trimmedMealPlanID := strings.TrimSpace(mealPlanID); trimmedMealPlanID != "" {
		queryBuilder = queryBuilder.Where("meal_plan_id = ?", trimmedMealPlanID)
	}

	var entryRecord models.MealPlanEntry
	queryResult := queryBuilder.First(&entryRecord)
	if queryResult.Error != nil {
		if errors.Is(queryResult.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, queryResult.Error
	}
	return &entryRecord, nil
}

// ListShoppingListsByUserID returns all shopping lists belonging to userID, newest first.
func (repository *GormNutritionMealPlanRepository) ListShoppingListsByUserID(
	ctx context.Context,
	userID string,
) ([]models.ShoppingList, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}

	var lists []models.ShoppingList
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("user_id = ?", strings.TrimSpace(userID)).
		Order("created_at DESC").
		Find(&lists)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}
	if lists == nil {
		lists = []models.ShoppingList{}
	}
	return lists, nil
}

// FindShoppingListByIDForUser returns a user-scoped shopping list or (nil, nil) when not found.
func (repository *GormNutritionMealPlanRepository) FindShoppingListByIDForUser(
	ctx context.Context,
	shoppingListID string,
	userID string,
) (*models.ShoppingList, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(shoppingListID, "shopping list ID"); validationError != nil {
		return nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}

	var listRecord models.ShoppingList
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("id = ? AND user_id = ?", strings.TrimSpace(shoppingListID), strings.TrimSpace(userID)).
		First(&listRecord)
	if queryResult.Error != nil {
		if errors.Is(queryResult.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, queryResult.Error
	}
	return &listRecord, nil
}

// CreateShoppingListForUser inserts a shopping list scoped to its non-empty UserID inside a transaction.
func (repository *GormNutritionMealPlanRepository) CreateShoppingListForUser(
	ctx context.Context,
	shoppingList *models.ShoppingList,
) (*models.ShoppingList, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if shoppingList == nil {
		return nil, errors.New("shopping list must not be nil")
	}
	trimmedUserID := strings.TrimSpace(shoppingList.UserID)
	if trimmedUserID == "" {
		return nil, errors.New("shopping list user ID must not be empty")
	}
	shoppingList.UserID = trimmedUserID

	transactionError := repository.databaseConnection.WithContext(ctx).Transaction(func(transactionDB *gorm.DB) error {
		return transactionDB.Create(shoppingList).Error
	})
	if transactionError != nil {
		return nil, transactionError
	}
	return shoppingList, nil
}

// UpdateShoppingListForUser updates a user-owned shopping list's title/source/items, returning ErrShoppingListNotFound if absent.
func (repository *GormNutritionMealPlanRepository) UpdateShoppingListForUser(
	ctx context.Context,
	userID string,
	shoppingList *models.ShoppingList,
) (*models.ShoppingList, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if shoppingList == nil {
		return nil, errors.New("shopping list must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(shoppingList.ID, "shopping list ID"); validationError != nil {
		return nil, validationError
	}
	trimmedUserID := strings.TrimSpace(userID)

	updatedList := *shoppingList
	transactionError := repository.databaseConnection.WithContext(ctx).Transaction(func(transactionDB *gorm.DB) error {
		var existingList models.ShoppingList
		lookupResult := transactionDB.
			Where("id = ? AND user_id = ?", strings.TrimSpace(shoppingList.ID), trimmedUserID).
			First(&existingList)
		if lookupResult.Error != nil {
			if errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) {
				return ErrShoppingListNotFound
			}
			return lookupResult.Error
		}
		if strings.TrimSpace(existingList.ID) == "" {
			return ErrShoppingListNotFound
		}

		currentTimeUTC := time.Now().UTC()
		updateResult := transactionDB.Model(&models.ShoppingList{}).
			Where("id = ? AND user_id = ?", existingList.ID, trimmedUserID).
			Updates(map[string]any{
				"title":       shoppingList.Title,
				"source_type": shoppingList.SourceType,
				"source_id":   shoppingList.SourceID,
				"items_json":  shoppingList.ItemsJSON,
				"updated_at":  currentTimeUTC,
			})
		if updateResult.Error != nil {
			return updateResult.Error
		}

		updatedList.ID = existingList.ID
		updatedList.UserID = existingList.UserID
		updatedList.CreatedAt = existingList.CreatedAt
		updatedList.UpdatedAt = currentTimeUTC
		return nil
	})
	if transactionError != nil {
		return nil, transactionError
	}
	return &updatedList, nil
}

// DeleteShoppingListForUser deletes a user-owned shopping list, returning false when not found.
func (repository *GormNutritionMealPlanRepository) DeleteShoppingListForUser(
	ctx context.Context,
	userID string,
	shoppingListID string,
) (bool, error) {
	if repository == nil || repository.databaseConnection == nil {
		return false, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return false, validationError
	}
	if validationError := validateNonBlankRepositoryValue(shoppingListID, "shopping list ID"); validationError != nil {
		return false, validationError
	}

	deleteResult := repository.databaseConnection.WithContext(ctx).
		Where("id = ? AND user_id = ?", strings.TrimSpace(shoppingListID), strings.TrimSpace(userID)).
		Delete(&models.ShoppingList{})
	if deleteResult.Error != nil {
		return false, deleteResult.Error
	}
	return deleteResult.RowsAffected > 0, nil
}
