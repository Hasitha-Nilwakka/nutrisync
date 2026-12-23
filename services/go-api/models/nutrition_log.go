// This file defines the Part 2 NutritionLog GORM domain model mapped to the
// "nutrition_logs" PostgreSQL table for user-scoped daily meal and macro intake tracking.
package models

import "time"

// NutritionLog stores a single user-owned meal or macro intake record for an ISO 8601 date.
// Optional SourceEntryID links logs created from an accepted MealPlanEntry.
type NutritionLog struct {
	ID                 string    `gorm:"type:uuid;default:gen_random_uuid();primaryKey" json:"id"`
	UserID             string    `gorm:"column:user_id;type:uuid;index;not null" json:"userId"`
	User               User      `gorm:"foreignKey:UserID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
	LogDate            string    `gorm:"column:log_date;size:10;index;not null" json:"logDate"`
	MealType           string    `gorm:"column:meal_type;size:32;not null" json:"mealType"`
	Title              string    `gorm:"column:title;size:256;not null" json:"title"`
	CaloriesKcal       float64   `gorm:"column:calories_kcal" json:"calories"`
	ProteinG           float64   `gorm:"column:protein_g" json:"protein"`
	CarbsG             float64   `gorm:"column:carbs_g" json:"carbs"`
	FatsG              float64   `gorm:"column:fats_g" json:"fats"`
	MicronutrientsJSON string    `gorm:"column:micronutrients_json;type:text;not null;default:'{}'" json:"micronutrientsJson"`
	SourceEntryID      *string   `gorm:"column:source_entry_id;size:64" json:"sourceEntryId,omitempty"`
	LoggedAt           time.Time `gorm:"column:logged_at" json:"loggedAt"`
	CreatedAt          time.Time `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
}

// TableName specifies the PostgreSQL table name for NutritionLog records.
func (NutritionLog) TableName() string {
	return "nutrition_logs"
}
