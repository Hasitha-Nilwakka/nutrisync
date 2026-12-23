// This file defines the GORM NutritionPreference domain model mapped to the "nutrition_preferences"
// PostgreSQL table along with canonical Part 2 dietary preference and allergy taxonomies.
package models

import (
	"strings"
	"time"
)

// CanonicalDietaryPreferenceSlugs lists the 16 supported dietary preference identifiers
// shared across the Go Core API, Python AI service, and Next.js frontend.
var CanonicalDietaryPreferenceSlugs = []string{
	"omnivore",
	"vegetarian",
	"vegan",
	"pescatarian",
	"flexitarian",
	"keto",
	"paleo",
	"mediterranean",
	"low-carb",
	"low-fat",
	"high-protein",
	"gluten-free",
	"dairy-free",
	"halal",
	"kosher",
	"whole30",
}

// CanonicalAllergySlugs lists the 12 supported allergy and intolerance identifiers
// shared across the Go Core API, Python AI service, and Next.js frontend.
var CanonicalAllergySlugs = []string{
	"peanuts",
	"tree-nuts",
	"milk-dairy",
	"eggs",
	"wheat-gluten",
	"soy",
	"fish",
	"shellfish",
	"sesame",
	"mustard",
	"sulfites",
	"celery",
}

var canonicalDietaryPreferenceLookup = buildCanonicalSlugLookupMap(CanonicalDietaryPreferenceSlugs)
var canonicalAllergyLookup = buildCanonicalSlugLookupMap(CanonicalAllergySlugs)

// buildCanonicalSlugLookupMap builds a fast O(1) lookup set from a canonical slug slice.
func buildCanonicalSlugLookupMap(slugs []string) map[string]struct{} {
	lookup := make(map[string]struct{}, len(slugs))
	for _, slug := range slugs {
		lookup[slug] = struct{}{}
	}
	return lookup
}

// IsCanonicalDietaryPreferenceSlug reports whether candidateSlug matches one of the 16 canonical dietary preference slugs.
func IsCanonicalDietaryPreferenceSlug(candidateSlug string) bool {
	normalizedCandidate := strings.ToLower(strings.TrimSpace(candidateSlug))
	_, exists := canonicalDietaryPreferenceLookup[normalizedCandidate]
	return exists
}

// IsCanonicalAllergySlug reports whether candidateSlug matches one of the 12 canonical allergy/intolerance slugs.
func IsCanonicalAllergySlug(candidateSlug string) bool {
	normalizedCandidate := strings.ToLower(strings.TrimSpace(candidateSlug))
	_, exists := canonicalAllergyLookup[normalizedCandidate]
	return exists
}

// NutritionPreference stores a user's confirmed Part 2 personalized nutrition settings (1:1 with User),
// including canonical dietary preferences, allergies, disliked ingredients, cuisine preferences,
// daily calorie/macronutrient targets (kcal, gram), meal frequency/structure, ISO 8601 meal times, and IANA timezone.
type NutritionPreference struct {
	ID                      string     `gorm:"type:uuid;default:gen_random_uuid();primaryKey" json:"id"`
	UserID                  string     `gorm:"column:user_id;type:uuid;uniqueIndex;not null" json:"userId"`
	User                    User       `gorm:"foreignKey:UserID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
	Timezone                string     `gorm:"column:timezone;size:64;default:'UTC';not null" json:"timezone"`
	DietaryPreferencesJSON  string     `gorm:"column:dietary_preferences_json;type:text;not null" json:"dietaryPreferencesJson"`
	AllergiesJSON           string     `gorm:"column:allergies_json;type:text;not null" json:"allergiesJson"`
	DislikedIngredientsJSON string     `gorm:"column:disliked_ingredients_json;type:text;not null" json:"dislikedIngredientsJson"`
	CuisinePreferencesJSON  string     `gorm:"column:cuisine_preferences_json;type:text;not null" json:"cuisinePreferencesJson"`
	CalorieTargetKcal       int        `gorm:"column:calorie_target_kcal;not null" json:"calorieTarget"`
	ProteinTargetG          int        `gorm:"column:protein_target_g;not null" json:"proteinTargetG"`
	CarbsTargetG            int        `gorm:"column:carbs_target_g;not null" json:"carbsTargetG"`
	FatsTargetG             int        `gorm:"column:fats_target_g;not null" json:"fatsTargetG"`
	MealsPerDay             int        `gorm:"column:meals_per_day;not null" json:"mealsPerDay"`
	SnacksPerDay            int        `gorm:"column:snacks_per_day;not null" json:"snacksPerDay"`
	MealStructureJSON       string     `gorm:"column:meal_structure_json;type:text;not null" json:"mealStructureJson"`
	PreferredMealTimesJSON  string     `gorm:"column:preferred_meal_times_json;type:text;not null" json:"preferredMealTimesJson"`
	ConfirmedFromProfileAt  *time.Time `gorm:"column:confirmed_from_profile_at" json:"confirmedFromProfileAt"`
	CreatedAt               time.Time  `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
	UpdatedAt               time.Time  `gorm:"column:updated_at;autoUpdateTime" json:"updatedAt"`
}

// TableName specifies the PostgreSQL table name for NutritionPreference records.
func (NutritionPreference) TableName() string {
	return "nutrition_preferences"
}
