// This file defines the HealthProfileRepository interface and its GORM-backed implementation
// for persisting and querying HealthProfile records, historical WeightEntry logs, and ActivityEntry logs.
package repositories

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
	"nutrysync/go-api/models"
	"nutrysync/go-api/security"
)

// ErrDuplicateActivityTimestamp is returned when an ActivityEntry with the same UserID and RecordedAt already exists.
var ErrDuplicateActivityTimestamp = errors.New("duplicate activity entry for the same timestamp is not allowed")

// HealthProfileRepository defines the persistence operations for user health profiles,
// historical weight tracking, activity logging, wellness score snapshots, and versioned AI insights.
type HealthProfileRepository interface {
	FindHealthProfileByUserID(ctx context.Context, userID string) (*models.HealthProfile, error)
	UpsertHealthProfileWithWeightEntry(ctx context.Context, profile *models.HealthProfile, weightEntry *models.WeightEntry) error
	UpdateHealthProfileDietaryPreferencesAndRestrictionsForUser(ctx context.Context, userID string, dietaryPreferencesJSON string, dietaryRestrictionsJSON string) error
	CreateWeightEntry(ctx context.Context, entry *models.WeightEntry) error
	ListWeightEntriesByUserID(ctx context.Context, userID string) ([]models.WeightEntry, error)
	UpdateWeightEntryForUser(ctx context.Context, userID string, entryID string, updated *models.WeightEntry) (*models.WeightEntry, error)
	DeleteWeightEntryForUser(ctx context.Context, userID string, entryID string) (bool, error)
	CreateActivityEntry(ctx context.Context, entry *models.ActivityEntry) error
	ListActivityEntriesByUserID(ctx context.Context, userID string) ([]models.ActivityEntry, error)
	UpdateActivityEntryForUser(ctx context.Context, userID string, entryID string, updated *models.ActivityEntry) (*models.ActivityEntry, error)
	DeleteActivityEntryForUser(ctx context.Context, userID string, entryID string) (bool, error)
	CreateWellnessSnapshot(ctx context.Context, snapshot *models.WellnessSnapshot) error
	ListWellnessSnapshotsByUserID(ctx context.Context, userID string) ([]models.WellnessSnapshot, error)
	CreateAIInsightRecord(ctx context.Context, record *models.AIInsightRecord) error
	FindLatestAIInsightRecordByUserID(ctx context.Context, userID string) (*models.AIInsightRecord, error)
	ListAIInsightRecordsByUserID(ctx context.Context, userID string) ([]models.AIInsightRecord, error)
}

// GormHealthProfileRepository implements HealthProfileRepository using a GORM *gorm.DB connection.
type GormHealthProfileRepository struct {
	databaseConnection *gorm.DB
}

// NewGormHealthProfileRepository constructs a GormHealthProfileRepository after verifying databaseConnection is non-nil.
func NewGormHealthProfileRepository(databaseConnection *gorm.DB) (*GormHealthProfileRepository, error) {
	if databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	return &GormHealthProfileRepository{
		databaseConnection: databaseConnection,
	}, nil
}

// FindHealthProfileByUserID retrieves a HealthProfile record by UserID.
// Returns (nil, nil) when gorm.ErrRecordNotFound occurs.
func (repository *GormHealthProfileRepository) FindHealthProfileByUserID(
	ctx context.Context,
	userID string,
) (*models.HealthProfile, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	trimmedUserID := strings.TrimSpace(userID)
	if trimmedUserID == "" {
		return nil, errors.New("user ID must not be empty")
	}

	var profileRecord models.HealthProfile
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("user_id = ?", trimmedUserID).
		First(&profileRecord)
	if queryResult.Error != nil {
		if errors.Is(queryResult.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, queryResult.Error
	}

	return &profileRecord, nil
}

// UpsertHealthProfileWithWeightEntry creates or updates a user's HealthProfile and inserts a corresponding
// WeightEntry inside a single GORM transaction.
func (repository *GormHealthProfileRepository) UpsertHealthProfileWithWeightEntry(
	ctx context.Context,
	profile *models.HealthProfile,
	weightEntry *models.WeightEntry,
) error {
	if repository == nil || repository.databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}

	if profile == nil || strings.TrimSpace(profile.UserID) == "" {
		return errors.New("health profile with non-empty user ID is required")
	}

	if weightEntry == nil {
		return errors.New("weight entry must not be nil")
	}

	return repository.databaseConnection.WithContext(ctx).Transaction(func(transactionDB *gorm.DB) error {
		var existingProfile models.HealthProfile
		lookupResult := transactionDB.Where("user_id = ?", profile.UserID).First(&existingProfile)
		if lookupResult.Error != nil && !errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) {
			return lookupResult.Error
		}

		if errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) || strings.TrimSpace(existingProfile.ID) == "" {
			if profile.BaselineWeightKg <= 0 {
				profile.BaselineWeightKg = profile.CurrentWeightKg
			}
			if createProfileErr := transactionDB.Create(profile).Error; createProfileErr != nil {
				return createProfileErr
			}
		} else {
			profile.ID = existingProfile.ID
			if profile.BaselineWeightKg <= 0 && existingProfile.BaselineWeightKg > 0 {
				profile.BaselineWeightKg = existingProfile.BaselineWeightKg
			}
			exerciseTypesJSON := profile.ExerciseTypesJSON
			dietaryPreferencesJSON := profile.DietaryPreferencesJSON
			dietaryRestrictionsJSON := profile.DietaryRestrictionsJSON
			medicalConditions := profile.MedicalConditions
			if security.EncryptionEnabled() {
				var encryptionError error
				if exerciseTypesJSON, encryptionError = security.EncryptString(exerciseTypesJSON); encryptionError != nil {
					return encryptionError
				}
				if dietaryPreferencesJSON, encryptionError = security.EncryptString(dietaryPreferencesJSON); encryptionError != nil {
					return encryptionError
				}
				if dietaryRestrictionsJSON, encryptionError = security.EncryptString(dietaryRestrictionsJSON); encryptionError != nil {
					return encryptionError
				}
				if medicalConditions, encryptionError = security.EncryptString(medicalConditions); encryptionError != nil {
					return encryptionError
				}
			}

			profileUpdates := map[string]any{
				"age":                       profile.Age,
				"gender":                    profile.Gender,
				"height_cm":                 profile.HeightCm,
				"current_weight_kg":         profile.CurrentWeightKg,
				"baseline_weight_kg":        profile.BaselineWeightKg,
				"target_weight_kg":          profile.TargetWeightKg,
				"preferred_weight_unit":     profile.PreferredWeightUnit,
				"preferred_height_unit":     profile.PreferredHeightUnit,
				"occupation_type":           profile.OccupationType,
				"activity_level":            profile.ActivityLevel,
				"primary_goal":              profile.PrimaryGoal,
				"target_activity_level":     profile.TargetActivityLevel,
				"target_weekly_days":        profile.TargetWeeklyDays,
				"weekly_activity_days":      profile.WeeklyActivityDays,
				"exercise_types_json":       exerciseTypesJSON,
				"session_duration":          profile.SessionDuration,
				"fitness_level":             profile.FitnessLevel,
				"preferred_environment":     profile.PreferredEnvironment,
				"preferred_time_of_day":     profile.PreferredTimeOfDay,
				"endurance_minutes":         profile.EnduranceMinutes,
				"pushups_count":             profile.PushupsCount,
				"squats_count":              profile.SquatsCount,
				"dietary_preferences_json":  dietaryPreferencesJSON,
				"dietary_restrictions_json": dietaryRestrictionsJSON,
				"medical_conditions":        medicalConditions,
				"sleep_hours":               profile.SleepHours,
				"water_liters":              profile.WaterLiters,
				"allow_ai_processing":       profile.AllowAIProcessing,
				"public_profile_visible":    profile.PublicProfileVisible,
				"email_notifications":       profile.EmailNotifications,
			}

			if updateErr := transactionDB.Model(&models.HealthProfile{}).
				Where("user_id = ?", profile.UserID).
				Updates(profileUpdates).Error; updateErr != nil {
				return updateErr
			}
		}

		weightEntry.UserID = profile.UserID
		return transactionDB.Create(weightEntry).Error
	})
}

// CreateWeightEntry inserts a new WeightEntry and updates current_weight_kg on the user's HealthProfile inside a transaction.
func (repository *GormHealthProfileRepository) CreateWeightEntry(
	ctx context.Context,
	entry *models.WeightEntry,
) error {
	if repository == nil || repository.databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}

	if entry == nil || strings.TrimSpace(entry.UserID) == "" {
		return errors.New("weight entry with non-empty user ID is required")
	}

	return repository.databaseConnection.WithContext(ctx).Transaction(func(transactionDB *gorm.DB) error {
		if createErr := transactionDB.Create(entry).Error; createErr != nil {
			return createErr
		}

		return transactionDB.Model(&models.HealthProfile{}).
			Where("user_id = ?", entry.UserID).
			Update("current_weight_kg", entry.WeightKg).Error
	})
}

// ListWeightEntriesByUserID returns all WeightEntry records for userID ordered by recorded_at ASC.
func (repository *GormHealthProfileRepository) ListWeightEntriesByUserID(
	ctx context.Context,
	userID string,
) ([]models.WeightEntry, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	trimmedUserID := strings.TrimSpace(userID)
	if trimmedUserID == "" {
		return nil, errors.New("user ID must not be empty")
	}

	var entries []models.WeightEntry
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("user_id = ?", trimmedUserID).
		Order("recorded_at ASC").
		Find(&entries)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}

	return entries, nil
}

// UpdateWeightEntryForUser updates a WeightEntry owned by userID, returning (nil, nil) when no matching row exists.
func (repository *GormHealthProfileRepository) UpdateWeightEntryForUser(
	ctx context.Context,
	userID string,
	entryID string,
	updated *models.WeightEntry,
) (*models.WeightEntry, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if updated == nil {
		return nil, errors.New("weight entry must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(entryID, "weight entry ID"); validationError != nil {
		return nil, validationError
	}
	if updated.RecordedAt.IsZero() {
		return nil, errors.New("weight entry recordedAt timestamp is required")
	}

	trimmedUserID := strings.TrimSpace(userID)
	trimmedEntryID := strings.TrimSpace(entryID)

	var existingEntry models.WeightEntry
	lookupResult := repository.databaseConnection.WithContext(ctx).
		Where("id = ? AND user_id = ?", trimmedEntryID, trimmedUserID).
		First(&existingEntry)
	if lookupResult.Error != nil {
		if errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, lookupResult.Error
	}
	if strings.TrimSpace(existingEntry.ID) == "" {
		return nil, nil
	}

	updateResult := repository.databaseConnection.WithContext(ctx).
		Model(&models.WeightEntry{}).
		Where("id = ? AND user_id = ?", existingEntry.ID, trimmedUserID).
		Updates(map[string]any{
			"weight_kg":   updated.WeightKg,
			"raw_value":   updated.RawValue,
			"raw_unit":    updated.RawUnit,
			"recorded_at": updated.RecordedAt.UTC(),
		})
	if updateResult.Error != nil {
		return nil, updateResult.Error
	}
	if updateResult.RowsAffected == 0 {
		return nil, nil
	}

	existingEntry.WeightKg = updated.WeightKg
	existingEntry.RawValue = updated.RawValue
	existingEntry.RawUnit = updated.RawUnit
	existingEntry.RecordedAt = updated.RecordedAt.UTC()
	return &existingEntry, nil
}

// DeleteWeightEntryForUser deletes a WeightEntry owned by userID, returning false when no row matched.
func (repository *GormHealthProfileRepository) DeleteWeightEntryForUser(
	ctx context.Context,
	userID string,
	entryID string,
) (bool, error) {
	if repository == nil || repository.databaseConnection == nil {
		return false, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return false, validationError
	}
	if validationError := validateNonBlankRepositoryValue(entryID, "weight entry ID"); validationError != nil {
		return false, validationError
	}

	deleteResult := repository.databaseConnection.WithContext(ctx).
		Where("id = ? AND user_id = ?", strings.TrimSpace(entryID), strings.TrimSpace(userID)).
		Delete(&models.WeightEntry{})
	if deleteResult.Error != nil {
		return false, deleteResult.Error
	}
	return deleteResult.RowsAffected > 0, nil
}

// UpdateHealthProfileDietaryPreferencesAndRestrictionsForUser updates only the dietary preferences and restrictions
// JSON columns on the user's HealthProfile without creating a WeightEntry.
func (repository *GormHealthProfileRepository) UpdateHealthProfileDietaryPreferencesAndRestrictionsForUser(
	ctx context.Context,
	userID string,
	dietaryPreferencesJSON string,
	dietaryRestrictionsJSON string,
) error {
	if repository == nil || repository.databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return validationError
	}

	encryptedDietaryPreferencesJSON := dietaryPreferencesJSON
	encryptedDietaryRestrictionsJSON := dietaryRestrictionsJSON
	if security.EncryptionEnabled() {
		var encryptionError error
		if encryptedDietaryPreferencesJSON, encryptionError = security.EncryptString(dietaryPreferencesJSON); encryptionError != nil {
			return encryptionError
		}
		if encryptedDietaryRestrictionsJSON, encryptionError = security.EncryptString(dietaryRestrictionsJSON); encryptionError != nil {
			return encryptionError
		}
	}

	return repository.databaseConnection.WithContext(ctx).
		Model(&models.HealthProfile{}).
		Where("user_id = ?", strings.TrimSpace(userID)).
		Updates(map[string]any{
			"dietary_preferences_json":  encryptedDietaryPreferencesJSON,
			"dietary_restrictions_json": encryptedDietaryRestrictionsJSON,
		}).Error
}

// UpdateHealthProfileCurrentWeightForUser updates only current_weight_kg on the user's HealthProfile.
func (repository *GormHealthProfileRepository) UpdateHealthProfileCurrentWeightForUser(
	ctx context.Context,
	userID string,
	currentWeightKg float64,
) error {
	if repository == nil || repository.databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return validationError
	}
	if currentWeightKg <= 0 {
		return errors.New("current weight in kilograms must be positive")
	}

	return repository.databaseConnection.WithContext(ctx).
		Model(&models.HealthProfile{}).
		Where("user_id = ?", strings.TrimSpace(userID)).
		Update("current_weight_kg", currentWeightKg).Error
}

// CreateActivityEntry checks for an existing ActivityEntry with the same (UserID, RecordedAt),
// returning ErrDuplicateActivityTimestamp on collision, or inserts the new ActivityEntry.
func (repository *GormHealthProfileRepository) CreateActivityEntry(
	ctx context.Context,
	entry *models.ActivityEntry,
) error {
	if repository == nil || repository.databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}

	if entry == nil || strings.TrimSpace(entry.UserID) == "" {
		return errors.New("activity entry with non-empty user ID is required")
	}

	if entry.RecordedAt.IsZero() {
		return errors.New("activity recordedAt timestamp is required")
	}

	var existingCount int64
	if countError := repository.databaseConnection.WithContext(ctx).
		Model(&models.ActivityEntry{}).
		Where("user_id = ? AND recorded_at = ?", strings.TrimSpace(entry.UserID), entry.RecordedAt).
		Count(&existingCount).Error; countError != nil {
		return countError
	}

	if existingCount > 0 {
		return ErrDuplicateActivityTimestamp
	}

	if createError := repository.databaseConnection.WithContext(ctx).Create(entry).Error; createError != nil {
		if strings.Contains(strings.ToLower(createError.Error()), "duplicate") ||
			strings.Contains(strings.ToLower(createError.Error()), "unique") {
			return ErrDuplicateActivityTimestamp
		}
		return createError
	}

	return nil
}

// ListActivityEntriesByUserID returns all ActivityEntry records for userID ordered by recorded_at ASC.
func (repository *GormHealthProfileRepository) ListActivityEntriesByUserID(
	ctx context.Context,
	userID string,
) ([]models.ActivityEntry, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	trimmedUserID := strings.TrimSpace(userID)
	if trimmedUserID == "" {
		return nil, errors.New("user ID must not be empty")
	}

	var entries []models.ActivityEntry
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("user_id = ?", trimmedUserID).
		Order("recorded_at ASC").
		Find(&entries)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}

	return entries, nil
}

// UpdateActivityEntryForUser updates an ActivityEntry owned by userID, returning (nil, nil) when no matching row exists
// and ErrDuplicateActivityTimestamp when another entry for the same user already uses the requested timestamp.
func (repository *GormHealthProfileRepository) UpdateActivityEntryForUser(
	ctx context.Context,
	userID string,
	entryID string,
	updated *models.ActivityEntry,
) (*models.ActivityEntry, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if updated == nil {
		return nil, errors.New("activity entry must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(entryID, "activity entry ID"); validationError != nil {
		return nil, validationError
	}
	if updated.RecordedAt.IsZero() {
		return nil, errors.New("activity recordedAt timestamp is required")
	}

	trimmedUserID := strings.TrimSpace(userID)
	trimmedEntryID := strings.TrimSpace(entryID)

	var existingEntry models.ActivityEntry
	lookupResult := repository.databaseConnection.WithContext(ctx).
		Where("id = ? AND user_id = ?", trimmedEntryID, trimmedUserID).
		First(&existingEntry)
	if lookupResult.Error != nil {
		if errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, lookupResult.Error
	}
	if strings.TrimSpace(existingEntry.ID) == "" {
		return nil, nil
	}

	var duplicateTimestampCount int64
	if countError := repository.databaseConnection.WithContext(ctx).
		Model(&models.ActivityEntry{}).
		Where("user_id = ? AND recorded_at = ? AND id <> ?", trimmedUserID, updated.RecordedAt.UTC(), existingEntry.ID).
		Count(&duplicateTimestampCount).Error; countError != nil {
		return nil, countError
	}
	if duplicateTimestampCount > 0 {
		return nil, ErrDuplicateActivityTimestamp
	}

	updateResult := repository.databaseConnection.WithContext(ctx).
		Model(&models.ActivityEntry{}).
		Where("id = ? AND user_id = ?", existingEntry.ID, trimmedUserID).
		Updates(map[string]any{
			"exercise_type":    updated.ExerciseType,
			"duration_minutes": updated.DurationMinutes,
			"intensity":        updated.Intensity,
			"notes":            updated.Notes,
			"recorded_at":      updated.RecordedAt.UTC(),
		})
	if updateResult.Error != nil {
		loweredError := strings.ToLower(updateResult.Error.Error())
		if strings.Contains(loweredError, "duplicate") || strings.Contains(loweredError, "unique") {
			return nil, ErrDuplicateActivityTimestamp
		}
		return nil, updateResult.Error
	}
	if updateResult.RowsAffected == 0 {
		return nil, nil
	}

	existingEntry.ExerciseType = updated.ExerciseType
	existingEntry.DurationMinutes = updated.DurationMinutes
	existingEntry.Intensity = updated.Intensity
	existingEntry.Notes = updated.Notes
	existingEntry.RecordedAt = updated.RecordedAt.UTC()
	return &existingEntry, nil
}

// DeleteActivityEntryForUser deletes an ActivityEntry owned by userID, returning false when no row matched.
func (repository *GormHealthProfileRepository) DeleteActivityEntryForUser(
	ctx context.Context,
	userID string,
	entryID string,
) (bool, error) {
	if repository == nil || repository.databaseConnection == nil {
		return false, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return false, validationError
	}
	if validationError := validateNonBlankRepositoryValue(entryID, "activity entry ID"); validationError != nil {
		return false, validationError
	}

	deleteResult := repository.databaseConnection.WithContext(ctx).
		Where("id = ? AND user_id = ?", strings.TrimSpace(entryID), strings.TrimSpace(userID)).
		Delete(&models.ActivityEntry{})
	if deleteResult.Error != nil {
		return false, deleteResult.Error
	}
	return deleteResult.RowsAffected > 0, nil
}

// CreateWellnessSnapshot inserts a new historical models.WellnessSnapshot record for a user.
func (repository *GormHealthProfileRepository) CreateWellnessSnapshot(
	ctx context.Context,
	snapshot *models.WellnessSnapshot,
) error {
	if repository == nil || repository.databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}

	if snapshot == nil || strings.TrimSpace(snapshot.UserID) == "" {
		return errors.New("wellness snapshot with non-empty user ID is required")
	}

	return repository.databaseConnection.WithContext(ctx).Create(snapshot).Error
}

// ListWellnessSnapshotsByUserID returns all models.WellnessSnapshot records for userID ordered by recorded_at ASC.
func (repository *GormHealthProfileRepository) ListWellnessSnapshotsByUserID(
	ctx context.Context,
	userID string,
) ([]models.WellnessSnapshot, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	trimmedUserID := strings.TrimSpace(userID)
	if trimmedUserID == "" {
		return nil, errors.New("user ID must not be empty")
	}

	var snapshots []models.WellnessSnapshot
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("user_id = ?", trimmedUserID).
		Order("recorded_at ASC").
		Find(&snapshots)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}

	return snapshots, nil
}

// CreateAIInsightRecord inserts a new versioned models.AIInsightRecord for a user.
func (repository *GormHealthProfileRepository) CreateAIInsightRecord(
	ctx context.Context,
	record *models.AIInsightRecord,
) error {
	if repository == nil || repository.databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}

	if record == nil || strings.TrimSpace(record.UserID) == "" {
		return errors.New("AI insight record with non-empty user ID is required")
	}

	return repository.databaseConnection.WithContext(ctx).Create(record).Error
}

// FindLatestAIInsightRecordByUserID retrieves the highest-version models.AIInsightRecord for userID.
// Returns (nil, nil) when gorm.ErrRecordNotFound occurs.
func (repository *GormHealthProfileRepository) FindLatestAIInsightRecordByUserID(
	ctx context.Context,
	userID string,
) (*models.AIInsightRecord, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	trimmedUserID := strings.TrimSpace(userID)
	if trimmedUserID == "" {
		return nil, errors.New("user ID must not be empty")
	}

	var latestRecord models.AIInsightRecord
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("user_id = ?", trimmedUserID).
		Order("version DESC, created_at DESC").
		First(&latestRecord)
	if queryResult.Error != nil {
		if errors.Is(queryResult.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, queryResult.Error
	}

	return &latestRecord, nil
}

// ListAIInsightRecordsByUserID returns all models.AIInsightRecord rows for userID ordered by version DESC.
func (repository *GormHealthProfileRepository) ListAIInsightRecordsByUserID(
	ctx context.Context,
	userID string,
) ([]models.AIInsightRecord, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	trimmedUserID := strings.TrimSpace(userID)
	if trimmedUserID == "" {
		return nil, errors.New("user ID must not be empty")
	}

	var records []models.AIInsightRecord
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("user_id = ?", trimmedUserID).
		Order("version DESC").
		Find(&records)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}

	return records, nil
}
