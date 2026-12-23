// This file defines the shared NutritionCatalog domain models (Ingredient and Recipe)
// mapped to the "ingredients" and "recipes" PostgreSQL tables, including the nullable
// pgvector Embedding column (vector(384)) used for cosine similarity search.
package models

import (
	"strconv"
	"strings"
	"time"

	"github.com/pgvector/pgvector-go"
)

// NutritionEmbeddingDimensionCount is the canonical embedding vector width produced by
// py-ai's fastembed model (BAAI/bge-small-en-v1.5). It is shared by the Go models, the
// outbound embedding client, the auto-seeder backfill, and the repository search helpers.
const NutritionEmbeddingDimensionCount = 384

// NutritionFacts stores the canonical per-100g / per-serving macronutrient profile (kcal, gram).
type NutritionFacts struct {
	Calories float64 `json:"calories"`
	Carbs    float64 `json:"carbs"`
	Protein  float64 `json:"protein"`
	Fats     float64 `json:"fats"`
}

// Micronutrients stores the optional per-100g vitamin, mineral, and fiber breakdown for an Ingredient.
type Micronutrients struct {
	VitaminDMcg   float64 `json:"vitamin_d_mcg"`
	VitaminB12Mcg float64 `json:"vitamin_b12_mcg"`
	VitaminCMg    float64 `json:"vitamin_c_mg"`
	IronMg        float64 `json:"iron_mg"`
	CalciumMg     float64 `json:"calcium_mg"`
	MagnesiumMg   float64 `json:"magnesium_mg"`
	PotassiumMg   float64 `json:"potassium_mg"`
	SodiumMg      float64 `json:"sodium_mg"`
	FiberG        float64 `json:"fiber_g"`
}

// RecipeIngredient references one Ingredient used in a Recipe, capturing its display name and gram/milliliter quantity.
type RecipeIngredient struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Quantity float64 `json:"quantity"`
}

// PreparationStep describes a single ordered cooking instruction and the ingredient IDs it references.
type PreparationStep struct {
	Step        string   `json:"step"`
	Description string   `json:"description"`
	Ingredients []string `json:"ingredients"`
}

// AntioxidantProfile describes qualitative polyphenol, flavonoid, and carotenoid levels for a Recipe.
type AntioxidantProfile struct {
	Polyphenols string `json:"polyphenols"`
	Flavonoids  string `json:"flavonoids"`
	Carotenoids string `json:"carotenoids"`
}

// EnvironmentalImpact describes the qualitative carbon footprint and water usage of a Recipe.
type EnvironmentalImpact struct {
	CarbonFootprint string `json:"carbon_footprint"`
	WaterUsage      string `json:"water_usage"`
}

// EnhancedNutrition stores the optional richer nutrition metadata attached to a Recipe.
type EnhancedNutrition struct {
	GlycemicIndex        int                 `json:"glycemic_index"`
	AntioxidantProfile   AntioxidantProfile  `json:"antioxidant_profile"`
	NutrientDensityScore float64             `json:"nutrient_density_score"`
	ProcessingLevel      string              `json:"processing_level"`
	EnvironmentalImpact  EnvironmentalImpact `json:"environmental_impact"`
	SatietyIndex         int                 `json:"satiety_index"`
}

// Ingredient is a shared catalog ingredient (not user data) persisted in the "ingredients" table.
// Allergens, Nutrition, and Micronutrients are serialized to JSON text columns via GORM's built-in JSON serializer.
type Ingredient struct {
	ID             string           `gorm:"column:id;primaryKey;size:16" json:"id"`
	Label          string           `gorm:"column:label;size:128;not null;index" json:"label"`
	Unit           string           `gorm:"column:unit;size:16;not null" json:"unit"`
	Quantity       float64          `gorm:"column:quantity;not null" json:"quantity"`
	Category       string           `gorm:"column:category;size:64;not null;index" json:"category"`
	Allergens      []string         `gorm:"column:allergens_json;type:text;not null;serializer:json" json:"allergens"`
	Nutrition      NutritionFacts   `gorm:"column:nutrition_json;type:text;not null;serializer:json" json:"nutrition"`
	Micronutrients Micronutrients   `gorm:"column:micronutrients_json;type:text;not null;serializer:json" json:"micronutrients"`
	Embedding      *pgvector.Vector `gorm:"column:embedding;type:vector(384)" json:"-"`
	CreatedAt      time.Time        `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
	UpdatedAt      time.Time        `gorm:"column:updated_at;autoUpdateTime" json:"updatedAt"`
}

// TableName specifies the PostgreSQL table name for Ingredient records.
func (Ingredient) TableName() string {
	return "ingredients"
}

// BuildEmbeddingText renders the canonical Section 2.4 ingredient embedding text used at seed and query time.
func (ingredient Ingredient) BuildEmbeddingText() string {
	return strings.TrimSpace(ingredient.Label) + " (" + strings.TrimSpace(ingredient.Category) + "): " +
		formatNutritionScalar(ingredient.Nutrition.Calories) + " kcal, " +
		formatNutritionScalar(ingredient.Nutrition.Protein) + "g protein, " +
		formatNutritionScalar(ingredient.Nutrition.Carbs) + "g carbs, " +
		formatNutritionScalar(ingredient.Nutrition.Fats) + "g fats"
}

// Recipe is a catalog recipe persisted in the "recipes" table. Shared seeded recipes carry a nil
// OwnerUserID (readable by all authenticated users); private user-created / AI-generated recipes carry
// a non-nil OwnerUserID and are readable only by that owner. Nested list/object fields are serialized
// to JSON text columns via GORM's built-in JSON serializer.
type Recipe struct {
	ID                string             `gorm:"column:id;primaryKey;size:64" json:"id"`
	OwnerUserID       *string            `gorm:"column:owner_user_id;type:uuid;index" json:"ownerUserId,omitempty"`
	Title             string             `gorm:"column:title;size:256;not null" json:"title"`
	Cuisine           string             `gorm:"column:cuisine;size:64;not null;index" json:"cuisine"`
	Meal              string             `gorm:"column:meal;size:32;not null;index" json:"meal"`
	Servings          int                `gorm:"column:servings;not null" json:"servings"`
	Ingredients       []RecipeIngredient `gorm:"column:ingredients_json;type:text;not null;serializer:json" json:"ingredients"`
	Summary           string             `gorm:"column:summary;type:text;not null" json:"summary"`
	TimeMinutes       int                `gorm:"column:time_minutes;not null" json:"time"`
	DifficultyLevel   string             `gorm:"column:difficulty_level;size:32;not null" json:"difficulty_level"`
	DietaryTags       []string           `gorm:"column:dietary_tags_json;type:text;not null;serializer:json" json:"dietary_tags"`
	Allergens         []string           `gorm:"column:allergens_json;type:text;not null;serializer:json" json:"allergens"`
	Source            string             `gorm:"column:source;size:64;not null" json:"source"`
	ImagePath         string             `gorm:"column:img;size:256;not null" json:"img"`
	Preparation       []PreparationStep  `gorm:"column:preparation_json;type:text;not null;serializer:json" json:"preparation"`
	Nutrition         NutritionFacts     `gorm:"column:nutrition_json;type:text;not null;serializer:json" json:"nutrition"`
	EnhancedNutrition EnhancedNutrition  `gorm:"column:enhanced_nutrition_json;type:text;not null;serializer:json" json:"enhanced_nutrition"`
	Micronutrients    Micronutrients     `gorm:"column:micronutrients_json;type:text;not null;default:'{}';serializer:json" json:"micronutrients"`
	IsVerified        bool               `gorm:"column:is_verified;default:true;not null" json:"isVerified"`
	AverageRating     float64            `gorm:"column:average_rating;default:0;not null" json:"averageRating"`
	ReviewCount       int                `gorm:"column:review_count;default:0;not null" json:"reviewCount"`
	ModerationStatus  string             `gorm:"column:moderation_status;size:24;default:'approved';not null" json:"moderationStatus"`
	Embedding         *pgvector.Vector   `gorm:"column:embedding;type:vector(384)" json:"-"`
	CreatedAt         time.Time          `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
	UpdatedAt         time.Time          `gorm:"column:updated_at;autoUpdateTime" json:"updatedAt"`
}

// TableName specifies the PostgreSQL table name for Recipe records.
func (Recipe) TableName() string {
	return "recipes"
}

// BuildEmbeddingText renders the canonical Section 2.4 recipe embedding text used at seed and query time.
func (recipe Recipe) BuildEmbeddingText() string {
	return strings.TrimSpace(recipe.Title) + " — " + strings.TrimSpace(recipe.Meal) + ", " +
		strings.TrimSpace(recipe.Cuisine) + " cuisine. " + strings.TrimSpace(recipe.Summary) +
		" Tags: " + strings.Join(recipe.DietaryTags, ", ") + ". Ingredients: " +
		strings.Join(recipeIngredientNames(recipe.Ingredients), ", ") + "."
}

// recipeIngredientNames extracts the ordered display names from a recipe's ingredients.
func recipeIngredientNames(ingredients []RecipeIngredient) []string {
	names := make([]string, 0, len(ingredients))
	for _, ingredient := range ingredients {
		if trimmedName := strings.TrimSpace(ingredient.Name); trimmedName != "" {
			names = append(names, trimmedName)
		}
	}
	return names
}

// formatNutritionScalar renders a nutrition value with trimmed trailing zeros (e.g. 365, 6.2, 0.6).
func formatNutritionScalar(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}
