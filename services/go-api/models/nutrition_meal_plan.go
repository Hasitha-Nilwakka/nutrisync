// This file defines the Part 2 GORM models for immutable meal plan versioning and shopping lists:
// MealPlan (meal_plans), MealPlanEntry (meal_plan_entries), MealPlanVersion (meal_plan_versions),
// and ShoppingList (shopping_lists), together with their JSON-serialized value helpers.
package models

import "time"

// MealPlan stores a user's generated meal plan header scoped strictly to UserID.
type MealPlan struct {
	ID                      string    `gorm:"type:uuid;default:gen_random_uuid();primaryKey" json:"id"`
	UserID                  string    `gorm:"column:user_id;type:uuid;index;not null" json:"userId"`
	User                    User      `gorm:"foreignKey:UserID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
	Title                   string    `gorm:"column:title;size:256;not null" json:"title"`
	Duration                string    `gorm:"column:duration;size:16;not null" json:"duration"`
	StartDate               string    `gorm:"column:start_date;size:10;not null" json:"startDate"`
	EndDate                 string    `gorm:"column:end_date;size:10;not null" json:"endDate"`
	CurrentVersion          int       `gorm:"column:current_version;not null;default:1" json:"currentVersion"`
	Status                  string    `gorm:"column:status;size:16;not null;default:'active'" json:"status"`
	PreferencesSnapshotJSON string    `gorm:"column:preferences_snapshot_json;type:text;not null" json:"preferencesSnapshotJson"`
	DailyTotalsJSON         string    `gorm:"column:daily_totals_json;type:text;not null" json:"dailyTotalsJson"`
	AIStrategySummary       string    `gorm:"column:ai_strategy_summary;type:text;not null" json:"strategySummary"`
	PipelineStepsJSON       string    `gorm:"column:pipeline_steps_json;type:text;not null" json:"pipelineStepsJson"`
	FallbackUsed            bool      `gorm:"column:fallback_used;not null;default:false" json:"fallbackUsed"`
	CreatedAt               time.Time `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
	UpdatedAt               time.Time `gorm:"column:updated_at;autoUpdateTime" json:"updatedAt"`
}

// TableName specifies the PostgreSQL table name for MealPlan records.
func (MealPlan) TableName() string {
	return "meal_plans"
}

// MealPlanIngredient is one ingredient line item stored inside a meal plan entry's IngredientsJSON.
type MealPlanIngredient struct {
	ID       string  `json:"id,omitempty"`
	Name     string  `json:"name"`
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit"`
}

// MealPlanAlternative stores an alternative meal candidate attached to an entry.
type MealPlanAlternative struct {
	RecipeID        string               `json:"recipeId"`
	Title           string               `json:"title"`
	Cuisine         string               `json:"cuisine,omitempty"`
	Servings        float64              `json:"servings"`
	TimeMinutes     int                  `json:"timeMinutes,omitempty"`
	DifficultyLevel string               `json:"difficultyLevel,omitempty"`
	Summary         string               `json:"summary,omitempty"`
	DietaryTags     []string             `json:"dietaryTags,omitempty"`
	Allergens       []string             `json:"allergens,omitempty"`
	Img             string               `json:"img,omitempty"`
	Ingredients     []MealPlanIngredient `json:"ingredients,omitempty"`
	Preparation     []PreparationStep    `json:"preparation,omitempty"`
	Nutrition       NutritionFacts       `json:"nutrition"`
	Micronutrients  map[string]float64   `json:"micronutrients,omitempty"`
}

// MealPlanEntry stores one active meal slot within a MealPlan at its current Version.
type MealPlanEntry struct {
	ID                 string    `gorm:"type:uuid;default:gen_random_uuid();primaryKey" json:"id"`
	MealPlanID         string    `gorm:"column:meal_plan_id;type:uuid;index;not null" json:"mealPlanId"`
	MealPlan           MealPlan  `gorm:"foreignKey:MealPlanID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
	Version            int       `gorm:"column:version;not null;index" json:"version"`
	DayDate            string    `gorm:"column:day_date;size:10;not null;index" json:"dayDate"`
	SlotIndex          int       `gorm:"column:slot_index;not null" json:"slotIndex"`
	MealType           string    `gorm:"column:meal_type;size:16;not null" json:"mealType"`
	ScheduledTime      string    `gorm:"column:scheduled_time;size:64;not null" json:"scheduledTime"`
	RecipeID           *string   `gorm:"column:recipe_id;size:64" json:"recipeId,omitempty"`
	Title              string    `gorm:"column:title;size:256;not null" json:"title"`
	Cuisine            string    `gorm:"column:cuisine;size:128" json:"cuisine"`
	Servings           float64   `gorm:"column:servings;not null;default:1" json:"servings"`
	TimeMinutes        int       `gorm:"column:time_minutes;not null" json:"timeMinutes"`
	DifficultyLevel    string    `gorm:"column:difficulty_level;size:32" json:"difficultyLevel"`
	Summary            string    `gorm:"column:summary;type:text" json:"summary"`
	DietaryTagsJSON    string    `gorm:"column:dietary_tags_json;type:text;not null" json:"dietaryTagsJson"`
	AllergensJSON      string    `gorm:"column:allergens_json;type:text;not null" json:"allergensJson"`
	ImagePath          string    `gorm:"column:image_path;size:256" json:"imagePath"`
	IngredientsJSON    string    `gorm:"column:ingredients_json;type:text;not null" json:"ingredientsJson"`
	PreparationJSON    string    `gorm:"column:preparation_json;type:text;not null" json:"preparationJson"`
	NutritionJSON      string    `gorm:"column:nutrition_json;type:text;not null" json:"nutritionJson"`
	MicronutrientsJSON string    `gorm:"column:micronutrients_json;type:text;not null" json:"micronutrientsJson"`
	IsManual           bool      `gorm:"column:is_manual;not null;default:false" json:"isManual"`
	AlternativesJSON   string    `gorm:"column:alternatives_json;type:text;not null" json:"alternativesJson"`
	CreatedAt          time.Time `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
	UpdatedAt          time.Time `gorm:"column:updated_at;autoUpdateTime" json:"updatedAt"`
}

// TableName specifies the PostgreSQL table name for MealPlanEntry records.
func (MealPlanEntry) TableName() string {
	return "meal_plan_entries"
}

// MealPlanVersionSnapshot is the immutable JSON payload stored inside MealPlanVersion.SnapshotJSON.
type MealPlanVersionSnapshot struct {
	Entries           []MealPlanEntry `json:"entries"`
	DailyTotalsJSON   string          `json:"dailyTotalsJson"`
	StrategySummary   string          `json:"strategySummary"`
	PipelineStepsJSON string          `json:"pipelineStepsJson"`
}

// MealPlanVersion stores an immutable snapshot of a meal plan's entries and totals for every version.
type MealPlanVersion struct {
	ID            string    `gorm:"type:uuid;default:gen_random_uuid();primaryKey" json:"id"`
	MealPlanID    string    `gorm:"column:meal_plan_id;type:uuid;index;not null" json:"mealPlanId"`
	MealPlan      MealPlan  `gorm:"foreignKey:MealPlanID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
	VersionNumber int       `gorm:"column:version_number;not null;index" json:"versionNumber"`
	ChangeReason  string    `gorm:"column:change_reason;type:text;not null" json:"changeReason"`
	SnapshotJSON  string    `gorm:"column:snapshot_json;type:text;not null" json:"snapshotJson"`
	CreatedAt     time.Time `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
}

// TableName specifies the PostgreSQL table name for MealPlanVersion records.
func (MealPlanVersion) TableName() string {
	return "meal_plan_versions"
}

// ShoppingList stores a user-scoped generated grocery list with serialized item edits.
type ShoppingList struct {
	ID         string    `gorm:"type:uuid;default:gen_random_uuid();primaryKey" json:"id"`
	UserID     string    `gorm:"column:user_id;type:uuid;index;not null" json:"userId"`
	User       User      `gorm:"foreignKey:UserID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
	Title      string    `gorm:"column:title;size:256;not null" json:"title"`
	SourceType string    `gorm:"column:source_type;size:16;not null" json:"sourceType"`
	SourceID   string    `gorm:"column:source_id;size:64;not null" json:"sourceId"`
	ItemsJSON  string    `gorm:"column:items_json;type:text;not null" json:"itemsJson"`
	CreatedAt  time.Time `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
	UpdatedAt  time.Time `gorm:"column:updated_at;autoUpdateTime" json:"updatedAt"`
}

// TableName specifies the PostgreSQL table name for ShoppingList records.
func (ShoppingList) TableName() string {
	return "shopping_lists"
}
