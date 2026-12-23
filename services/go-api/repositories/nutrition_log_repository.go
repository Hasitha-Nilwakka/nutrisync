// This file defines the user-scoped NutritionLogRepository interface and its GORM implementation
// for Part 2 daily nutrition intake logs. Every query filters strictly by user_id.
package repositories

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"nutrysync/go-api/models"
)

// NutritionLogRepository defines user-scoped create, delete, and query operations for NutritionLog records.
type NutritionLogRepository interface {
	CreateNutritionLogForUser(ctx context.Context, nutritionLog *models.NutritionLog) (*models.NutritionLog, error)
	DeleteNutritionLogForUser(ctx context.Context, userID string, nutritionLogID string) (bool, error)
	ListNutritionLogsByUserAndDate(ctx context.Context, userID string, logDate string) ([]models.NutritionLog, error)
	ListNutritionLogsByUserAndDateRange(ctx context.Context, userID string, startDate string, endDate string) ([]models.NutritionLog, error)
	ListAllNutritionLogsByUserID(ctx context.Context, userID string) ([]models.NutritionLog, error)
}

// GormNutritionLogRepository implements NutritionLogRepository using a GORM *gorm.DB connection.
type GormNutritionLogRepository struct {
	databaseConnection *gorm.DB
}

// NewGormNutritionLogRepository constructs a GormNutritionLogRepository after verifying databaseConnection is non-nil.
func NewGormNutritionLogRepository(databaseConnection *gorm.DB) (*GormNutritionLogRepository, error) {
	if databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	return &GormNutritionLogRepository{
		databaseConnection: databaseConnection,
	}, nil
}

// CreateNutritionLogForUser inserts a NutritionLog scoped to its non-empty UserID.
func (repository *GormNutritionLogRepository) CreateNutritionLogForUser(
	ctx context.Context,
	nutritionLog *models.NutritionLog,
) (*models.NutritionLog, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if nutritionLog == nil {
		return nil, errors.New("nutrition log must not be nil")
	}

	trimmedUserID := strings.TrimSpace(nutritionLog.UserID)
	if trimmedUserID == "" {
		return nil, errors.New("nutrition log user ID must not be empty")
	}
	nutritionLog.UserID = trimmedUserID

	if strings.TrimSpace(nutritionLog.MicronutrientsJSON) == "" {
		nutritionLog.MicronutrientsJSON = "{}"
	}
	if nutritionLog.LoggedAt.IsZero() {
		nutritionLog.LoggedAt = time.Now().UTC()
	}
	if nutritionLog.CreatedAt.IsZero() {
		nutritionLog.CreatedAt = time.Now().UTC()
	}

	if createError := repository.databaseConnection.WithContext(ctx).Create(nutritionLog).Error; createError != nil {
		return nil, createError
	}
	return nutritionLog, nil
}

// DeleteNutritionLogForUser deletes a user-owned nutrition log, returning false when no row matched.
func (repository *GormNutritionLogRepository) DeleteNutritionLogForUser(
	ctx context.Context,
	userID string,
	nutritionLogID string,
) (bool, error) {
	if repository == nil || repository.databaseConnection == nil {
		return false, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return false, validationError
	}
	if validationError := validateNonBlankRepositoryValue(nutritionLogID, "nutrition log ID"); validationError != nil {
		return false, validationError
	}

	deleteResult := repository.databaseConnection.WithContext(ctx).
		Where("id = ? AND user_id = ?", strings.TrimSpace(nutritionLogID), strings.TrimSpace(userID)).
		Delete(&models.NutritionLog{})
	if deleteResult.Error != nil {
		return false, deleteResult.Error
	}
	return deleteResult.RowsAffected > 0, nil
}

// ListNutritionLogsByUserAndDate returns all nutrition logs for userID on the given ISO 8601 date.
func (repository *GormNutritionLogRepository) ListNutritionLogsByUserAndDate(
	ctx context.Context,
	userID string,
	logDate string,
) ([]models.NutritionLog, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(logDate, "log date"); validationError != nil {
		return nil, validationError
	}

	var logs []models.NutritionLog
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("user_id = ? AND log_date = ?", strings.TrimSpace(userID), strings.TrimSpace(logDate)).
		Order("logged_at ASC, created_at ASC").
		Find(&logs)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}
	if logs == nil {
		logs = []models.NutritionLog{}
	}
	return logs, nil
}

// ListNutritionLogsByUserAndDateRange returns userID's nutrition logs with inclusive startDate/endDate bounds.
func (repository *GormNutritionLogRepository) ListNutritionLogsByUserAndDateRange(
	ctx context.Context,
	userID string,
	startDate string,
	endDate string,
) ([]models.NutritionLog, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(startDate, "start date"); validationError != nil {
		return nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(endDate, "end date"); validationError != nil {
		return nil, validationError
	}

	var logs []models.NutritionLog
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where(
			"user_id = ? AND log_date >= ? AND log_date <= ?",
			strings.TrimSpace(userID),
			strings.TrimSpace(startDate),
			strings.TrimSpace(endDate),
		).
		Order("log_date ASC, logged_at ASC, created_at ASC").
		Find(&logs)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}
	if logs == nil {
		logs = []models.NutritionLog{}
	}
	return logs, nil
}

// ListAllNutritionLogsByUserID returns all nutrition logs belonging to userID, most recent date first.
func (repository *GormNutritionLogRepository) ListAllNutritionLogsByUserID(
	ctx context.Context,
	userID string,
) ([]models.NutritionLog, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}

	var logs []models.NutritionLog
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("user_id = ?", strings.TrimSpace(userID)).
		Order("log_date DESC, logged_at DESC, created_at DESC").
		Find(&logs)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}
	if logs == nil {
		logs = []models.NutritionLog{}
	}
	return logs, nil
}
