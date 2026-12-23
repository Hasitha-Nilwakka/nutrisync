// Package database provides PostgreSQL connectivity and GORM schema migration helpers for the Go API service.
package database

import (
	"errors"
	"fmt"
	"strings"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"nutrysync/go-api/models"
	"nutrysync/go-api/security"
)

// ConnectToPostgreSQLDatabase opens a PostgreSQL database connection using GORM and the provided DSN/URL.
// Returns the initialized *gorm.DB instance or an error if the URL is blank or the connection attempt fails.
func ConnectToPostgreSQLDatabase(databaseURL string) (*gorm.DB, error) {
	// Reject empty or whitespace-only URLs early before attempting to initialize the PostgreSQL driver.
	if strings.TrimSpace(databaseURL) == "" {
		return nil, errors.New("database URL must not be empty")
	}

	databaseConnection, connectionError := gorm.Open(postgres.Open(databaseURL), &gorm.Config{})
	if connectionError != nil {
		return nil, connectionError
	}

	return databaseConnection, nil
}

// RunDatabaseMigrations enables the pgvector extension and runs GORM AutoMigrate for the application's domain models.
// Expects a non-nil *gorm.DB connection created by ConnectToPostgreSQLDatabase and returns any migration error.
func RunDatabaseMigrations(databaseConnection *gorm.DB) error {
	// Guard against nil pointer dereference if called before a valid database connection is established.
	if databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}

	if extensionError := databaseConnection.Exec("CREATE EXTENSION IF NOT EXISTS vector;").Error; extensionError != nil {
		return extensionError
	}

	if migrationError := databaseConnection.AutoMigrate(
		&models.User{},
		&models.Session{},
		&models.RefreshToken{},
		&models.Account{},
		&models.PasswordReset{},
		&models.HealthProfile{},
		&models.WeightEntry{},
		&models.ActivityEntry{},
		&models.WellnessSnapshot{},
		&models.AIInsightRecord{},
		&models.NutritionPreference{},
		&models.Ingredient{},
		&models.Recipe{},
		&models.MealPlan{},
		&models.MealPlanEntry{},
		&models.MealPlanVersion{},
		&models.ShoppingList{},
		&models.NutritionLog{},
		&models.NutritionFeedbackEvent{},
		&models.RecipeReview{},
	); migrationError != nil {
		return migrationError
	}

	return encryptLegacySensitiveData(databaseConnection)
}

type sensitiveDatabaseColumn struct {
	tableName  string
	columnName string
}

var encryptedSensitiveDatabaseColumns = []sensitiveDatabaseColumn{
	{tableName: "users", columnName: "two_factor_secret"},
	{tableName: "users", columnName: "two_factor_pending_secret"},
	{tableName: "accounts", columnName: "provider_email"},
	{tableName: "health_profiles", columnName: "exercise_types_json"},
	{tableName: "health_profiles", columnName: "dietary_preferences_json"},
	{tableName: "health_profiles", columnName: "dietary_restrictions_json"},
	{tableName: "health_profiles", columnName: "medical_conditions"},
	{tableName: "activity_entries", columnName: "notes"},
	{tableName: "wellness_snapshots", columnName: "milestones_json"},
	{tableName: "ai_insight_records", columnName: "health_status_analysis"},
	{tableName: "ai_insight_records", columnName: "progress_evaluation"},
	{tableName: "ai_insight_records", columnName: "recommendations_json"},
	{tableName: "ai_insight_records", columnName: "weekly_summary"},
	{tableName: "ai_insight_records", columnName: "monthly_summary"},
	{tableName: "nutrition_preferences", columnName: "dietary_preferences_json"},
	{tableName: "nutrition_preferences", columnName: "allergies_json"},
	{tableName: "nutrition_preferences", columnName: "disliked_ingredients_json"},
}

type legacySensitiveValue struct {
	ID    string
	Value string
}

// encryptLegacySensitiveData upgrades plaintext rows created before field-level
// encryption was introduced. Raw SQL deliberately bypasses model hooks so each
// value is encrypted exactly once, while already-versioned ciphertext is skipped.
func encryptLegacySensitiveData(databaseConnection *gorm.DB) error {
	if !security.EncryptionEnabled() {
		return nil
	}

	return databaseConnection.Transaction(func(transaction *gorm.DB) error {
		for _, sensitiveColumn := range encryptedSensitiveDatabaseColumns {
			selectStatement := fmt.Sprintf(
				"SELECT id, %s AS value FROM %s WHERE %s IS NOT NULL AND %s <> '' AND %s NOT LIKE 'enc:v1:%%'",
				sensitiveColumn.columnName,
				sensitiveColumn.tableName,
				sensitiveColumn.columnName,
				sensitiveColumn.columnName,
				sensitiveColumn.columnName,
			)
			var legacyValues []legacySensitiveValue
			if queryError := transaction.Raw(selectStatement).Scan(&legacyValues).Error; queryError != nil {
				return queryError
			}

			for _, legacyValue := range legacyValues {
				encryptedValue, encryptionError := security.EncryptString(legacyValue.Value)
				if encryptionError != nil {
					return encryptionError
				}
				updateStatement := fmt.Sprintf("UPDATE %s SET %s = ? WHERE id = ?", sensitiveColumn.tableName, sensitiveColumn.columnName)
				if updateError := transaction.Exec(updateStatement, encryptedValue, legacyValue.ID).Error; updateError != nil {
					return updateError
				}
			}
		}
		return nil
	})
}
