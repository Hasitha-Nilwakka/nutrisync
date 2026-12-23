// This file defines the NutritionPreferenceRepository interface and its GORM-backed implementation
// for user-scoped persistence and retrieval of Part 2 NutritionPreference records.
package repositories

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"nutrysync/go-api/models"
)

// NutritionPreferenceRepository defines user-scoped read and upsert operations for NutritionPreference records.
type NutritionPreferenceRepository interface {
	FindNutritionPreferenceByUserID(ctx context.Context, userID string) (*models.NutritionPreference, error)
	UpsertNutritionPreferenceForUser(ctx context.Context, preference *models.NutritionPreference) (*models.NutritionPreference, error)
}

// GormNutritionPreferenceRepository implements NutritionPreferenceRepository using a GORM *gorm.DB connection.
type GormNutritionPreferenceRepository struct {
	databaseConnection *gorm.DB
}

// NewGormNutritionPreferenceRepository constructs a GormNutritionPreferenceRepository after verifying databaseConnection is non-nil.
func NewGormNutritionPreferenceRepository(databaseConnection *gorm.DB) (*GormNutritionPreferenceRepository, error) {
	if databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	return &GormNutritionPreferenceRepository{
		databaseConnection: databaseConnection,
	}, nil
}

// FindNutritionPreferenceByUserID retrieves the NutritionPreference record scoped strictly to userID.
// Returns (nil, nil) when gorm.ErrRecordNotFound occurs.
func (repository *GormNutritionPreferenceRepository) FindNutritionPreferenceByUserID(
	ctx context.Context,
	userID string,
) (*models.NutritionPreference, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	trimmedUserID := strings.TrimSpace(userID)
	if trimmedUserID == "" {
		return nil, errors.New("user ID must not be empty")
	}

	var preferenceRecord models.NutritionPreference
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("user_id = ?", trimmedUserID).
		First(&preferenceRecord)
	if queryResult.Error != nil {
		if errors.Is(queryResult.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, queryResult.Error
	}

	return &preferenceRecord, nil
}

// UpsertNutritionPreferenceForUser creates or updates the user's NutritionPreference inside a single GORM transaction,
// preserving ConfirmedFromProfileAt when an existing record already has a confirmation timestamp.
func (repository *GormNutritionPreferenceRepository) UpsertNutritionPreferenceForUser(
	ctx context.Context,
	preference *models.NutritionPreference,
) (*models.NutritionPreference, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	if preference == nil || strings.TrimSpace(preference.UserID) == "" {
		return nil, errors.New("nutrition preference with non-empty user ID is required")
	}

	trimmedUserID := strings.TrimSpace(preference.UserID)
	preference.UserID = trimmedUserID

	transactionError := repository.databaseConnection.WithContext(ctx).Transaction(func(transactionDB *gorm.DB) error {
		var existingPreference models.NutritionPreference
		lookupResult := transactionDB.Where("user_id = ?", trimmedUserID).First(&existingPreference)
		if lookupResult.Error != nil && !errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) {
			return lookupResult.Error
		}

		currentTimestampUTC := time.Now().UTC()
		if errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) || strings.TrimSpace(existingPreference.ID) == "" {
			if preference.ConfirmedFromProfileAt == nil {
				preference.ConfirmedFromProfileAt = &currentTimestampUTC
			} else {
				normalizedConfirmedAt := preference.ConfirmedFromProfileAt.UTC()
				preference.ConfirmedFromProfileAt = &normalizedConfirmedAt
			}
			return transactionDB.Create(preference).Error
		}

		preference.ID = existingPreference.ID
		preference.UserID = existingPreference.UserID
		preference.CreatedAt = existingPreference.CreatedAt
		if existingPreference.ConfirmedFromProfileAt != nil {
			preservedConfirmedAt := existingPreference.ConfirmedFromProfileAt.UTC()
			preference.ConfirmedFromProfileAt = &preservedConfirmedAt
		} else if preference.ConfirmedFromProfileAt == nil {
			preference.ConfirmedFromProfileAt = &currentTimestampUTC
		} else {
			normalizedConfirmedAt := preference.ConfirmedFromProfileAt.UTC()
			preference.ConfirmedFromProfileAt = &normalizedConfirmedAt
		}
		preference.UpdatedAt = currentTimestampUTC

		return transactionDB.Where("user_id = ?", existingPreference.UserID).Save(preference).Error
	})
	if transactionError != nil {
		return nil, transactionError
	}

	return preference, nil
}
