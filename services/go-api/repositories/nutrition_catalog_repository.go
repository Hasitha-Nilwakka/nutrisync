// This file defines the NutritionCatalogRepository interface and its GORM-backed implementation
// for count/lookup helpers and pgvector cosine distance (<=>) similarity search over the shared
// ingredients and recipes catalog, including a hard SQL allergen-exclusion filter.
package repositories

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"nutrysync/go-api/models"
)

const (
	defaultNutritionCatalogSearchLimit = 20
	maximumNutritionCatalogSearchLimit = 100
	defaultRecipeSearchPageSize        = 20
	maximumRecipeSearchPageSize        = 50
	maximumAllIngredientsCatalogRows   = 1000
)

// customAllergenTermPattern matches sanitized lowercase custom (non-canonical) allergy terms.
var customAllergenTermPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9 -]{0,63}$`)

// RecipeSearchFilter captures every optional filter supported by SearchAndFilterRecipes,
// including text search, taxonomy filters, nutrient ranges, allergen exclusion, and pagination.
type RecipeSearchFilter struct {
	Query             string
	Cuisine           string
	Meal              string
	DietaryTags       []string
	ExcludedAllergens []string
	Ingredient        string
	MinCalories       *float64
	MaxCalories       *float64
	MinProtein        *float64
	MaxProtein        *float64
	MinCarbs          *float64
	MaxCarbs          *float64
	MinFats           *float64
	MaxFats           *float64
	MinVitaminD       *float64
	MinVitaminB12     *float64
	MinVitaminC       *float64
	MinIron           *float64
	MinCalcium        *float64
	MinMagnesium      *float64
	MinPotassium      *float64
	MinFiber          *float64
	MaxSodium         *float64
	MaxTimeMinutes    *int
	Page              int
	PageSize          int
}

// NutritionCatalogRepository defines read-only catalog helpers used by the seeder and Part 2/3 search endpoints.
type NutritionCatalogRepository interface {
	CountIngredients(ctx context.Context) (int64, error)
	CountRecipes(ctx context.Context) (int64, error)
	FindIngredientByID(ctx context.Context, id string) (*models.Ingredient, error)
	FindRecipeByID(ctx context.Context, id string) (*models.Recipe, error)
	SearchSimilarIngredients(ctx context.Context, queryVector pgvector.Vector, excludedAllergens []string, limit int) ([]models.Ingredient, error)
	SearchSimilarRecipes(ctx context.Context, queryVector pgvector.Vector, excludedAllergens []string, limit int) ([]models.Recipe, error)
	SearchIngredients(ctx context.Context, query, category string, limit, offset int) ([]models.Ingredient, int64, error)
	FindIngredientsByIDsOrLabels(ctx context.Context, ids, labels []string, limit int) ([]models.Ingredient, error)
	SearchAndFilterRecipes(ctx context.Context, userID string, filter RecipeSearchFilter) ([]models.Recipe, int64, error)
	FindRecipeByIDForUser(ctx context.Context, id, userID string) (*models.Recipe, error)
	CreateRecipeForUser(ctx context.Context, recipe *models.Recipe) (*models.Recipe, error)
	UpdateRecipeEmbeddingByID(ctx context.Context, id string, embedding pgvector.Vector) error
}

// TopRichIngredientLookupRepository is an optional capability implemented by GormNutritionCatalogRepository
// for micronutrient deficiency food suggestions. Handlers type-assert the NutritionCatalogRepository to this
// interface so existing in-memory test fakes of NutritionCatalogRepository do not need to implement it.
type TopRichIngredientLookupRepository interface {
	FindTopRichIngredientsByMicronutrient(ctx context.Context, nutrientKey string, limit int, excludedAllergens []string) ([]models.Ingredient, error)
}

// AllIngredientsCatalogRepository is an optional capability implemented by GormNutritionCatalogRepository
// for loading the full seeded ingredient catalog (up to 1000 rows) so AI-recipe generation can match any
// generated ingredient. Handlers type-assert the NutritionCatalogRepository to this interface so existing
// in-memory test fakes of NutritionCatalogRepository do not need to implement it.
type AllIngredientsCatalogRepository interface {
	ListAllIngredients(ctx context.Context) ([]models.Ingredient, error)
}

// GormNutritionCatalogRepository implements NutritionCatalogRepository using a GORM *gorm.DB connection.
type GormNutritionCatalogRepository struct {
	databaseConnection *gorm.DB
}

// NewGormNutritionCatalogRepository constructs a GormNutritionCatalogRepository after verifying databaseConnection is non-nil.
func NewGormNutritionCatalogRepository(databaseConnection *gorm.DB) (*GormNutritionCatalogRepository, error) {
	if databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	return &GormNutritionCatalogRepository{
		databaseConnection: databaseConnection,
	}, nil
}

// CountIngredients returns the total number of ingredient catalog rows.
func (repository *GormNutritionCatalogRepository) CountIngredients(ctx context.Context) (int64, error) {
	if repository == nil || repository.databaseConnection == nil {
		return 0, errors.New("database connection must not be nil")
	}

	var count int64
	queryResult := repository.databaseConnection.WithContext(ctx).Model(&models.Ingredient{}).Count(&count)
	if queryResult.Error != nil {
		return 0, queryResult.Error
	}
	return count, nil
}

// CountRecipes returns the total number of recipe catalog rows.
func (repository *GormNutritionCatalogRepository) CountRecipes(ctx context.Context) (int64, error) {
	if repository == nil || repository.databaseConnection == nil {
		return 0, errors.New("database connection must not be nil")
	}

	var count int64
	queryResult := repository.databaseConnection.WithContext(ctx).Model(&models.Recipe{}).Count(&count)
	if queryResult.Error != nil {
		return 0, queryResult.Error
	}
	return count, nil
}

// ListAllIngredients returns all seeded ingredient catalog rows ordered by label, capped at 1000 rows.
func (repository *GormNutritionCatalogRepository) ListAllIngredients(ctx context.Context) ([]models.Ingredient, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	var ingredients []models.Ingredient
	queryResult := repository.databaseConnection.WithContext(ctx).
		Model(&models.Ingredient{}).
		Order("label ASC").
		Limit(maximumAllIngredientsCatalogRows).
		Find(&ingredients)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}
	return ingredients, nil
}

// FindIngredientByID retrieves a single ingredient catalog row by its primary key.
func (repository *GormNutritionCatalogRepository) FindIngredientByID(
	ctx context.Context,
	id string,
) (*models.Ingredient, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return nil, errors.New("ingredient ID must not be empty")
	}

	var ingredientRecord models.Ingredient
	queryResult := repository.databaseConnection.WithContext(ctx).First(&ingredientRecord, "id = ?", trimmedID)
	if queryResult.Error != nil {
		if errors.Is(queryResult.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, queryResult.Error
	}

	return &ingredientRecord, nil
}

// FindRecipeByID retrieves a single recipe catalog row by its primary key.
func (repository *GormNutritionCatalogRepository) FindRecipeByID(
	ctx context.Context,
	id string,
) (*models.Recipe, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return nil, errors.New("recipe ID must not be empty")
	}

	var recipeRecord models.Recipe
	queryResult := repository.databaseConnection.WithContext(ctx).First(&recipeRecord, "id = ?", trimmedID)
	if queryResult.Error != nil {
		if errors.Is(queryResult.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, queryResult.Error
	}

	return &recipeRecord, nil
}

// SearchSimilarIngredients returns up to limit ingredient rows ordered by ascending cosine distance
// to queryVector, excluding any row whose allergens overlap excludedAllergens.
func (repository *GormNutritionCatalogRepository) SearchSimilarIngredients(
	ctx context.Context,
	queryVector pgvector.Vector,
	excludedAllergens []string,
	limit int,
) ([]models.Ingredient, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateCatalogQueryVector(queryVector); validationError != nil {
		return nil, validationError
	}

	queryBuilder := repository.databaseConnection.WithContext(ctx).
		Where("embedding IS NOT NULL")

	if allergenCondition, allergenSlugs := buildAllergenExclusionCondition(excludedAllergens); allergenCondition != "" {
		queryBuilder = queryBuilder.Where(allergenCondition, allergenSlugs)
	}

	var results []models.Ingredient
	queryResult := queryBuilder.
		Clauses(clause.OrderBy{
			Expression: clause.Expr{SQL: "embedding <=> ?", Vars: []interface{}{queryVector}},
		}).
		Limit(resolveCatalogSearchLimit(limit)).
		Find(&results)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}

	return results, nil
}

// SearchSimilarRecipes returns up to limit recipe rows ordered by ascending cosine distance to queryVector,
// excluding rows whose allergens overlap excludedAllergens. Approved shared catalog recipes and approved
// community recipes participate in retrieval, while pending/rejected custom recipes remain excluded; verified
// and highly-rated recipes receive a deterministic ranking boost so community favorites surface first.
func (repository *GormNutritionCatalogRepository) SearchSimilarRecipes(
	ctx context.Context,
	queryVector pgvector.Vector,
	excludedAllergens []string,
	limit int,
) ([]models.Recipe, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateCatalogQueryVector(queryVector); validationError != nil {
		return nil, validationError
	}

	var results []models.Recipe
	queryResult := repository.buildSimilarRecipesQuery(ctx, queryVector, excludedAllergens).
		Clauses(clause.OrderBy{
			Expression: clause.Expr{
				SQL:  "(embedding <=> ?) - (CASE WHEN is_verified THEN 0.05 ELSE 0 END) - (LEAST(average_rating, 5.0) * 0.015) ASC",
				Vars: []interface{}{queryVector},
			},
		}).
		Limit(resolveCatalogSearchLimit(limit)).
		Find(&results)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}

	return results, nil
}

// buildSimilarRecipesQuery constructs the parameterized RAG recipe retrieval query allowing approved shared
// and approved community recipes while excluding pending/rejected custom recipes and allergen conflicts.
func (repository *GormNutritionCatalogRepository) buildSimilarRecipesQuery(
	ctx context.Context,
	_ pgvector.Vector,
	excludedAllergens []string,
) *gorm.DB {
	queryBuilder := repository.databaseConnection.WithContext(ctx).
		Model(&models.Recipe{}).
		Where("embedding IS NOT NULL").
		Where("moderation_status = ?", models.RecipeModerationStatusApproved)

	if allergenCondition, allergenSlugs := buildAllergenExclusionCondition(excludedAllergens); allergenCondition != "" {
		queryBuilder = queryBuilder.Where(allergenCondition, allergenSlugs)
	}
	return applyCustomAllergenExclusionFilters(queryBuilder, excludedAllergens)
}

// canonicalMicronutrientJSONKeys whitelists the JSON keys allowed in dynamic micronutrient JSON lookups,
// preventing SQL injection through user-controlled nutrient key strings.
var canonicalMicronutrientJSONKeys = map[string]struct{}{
	"vitamin_d_mcg":   {},
	"vitamin_b12_mcg": {},
	"vitamin_c_mg":    {},
	"iron_mg":         {},
	"calcium_mg":      {},
	"magnesium_mg":    {},
	"potassium_mg":    {},
	"fiber_g":         {},
	"sodium_mg":       {},
}

// resolveMicronutrientJSONKey returns the canonical key after verifying it is whitelisted, or an error otherwise.
func resolveMicronutrientJSONKey(nutrientKey string) (string, error) {
	trimmedKey := strings.TrimSpace(nutrientKey)
	if _, exists := canonicalMicronutrientJSONKeys[trimmedKey]; !exists {
		return "", fmt.Errorf("unsupported micronutrient key %q", nutrientKey)
	}
	return trimmedKey, nil
}

// FindTopRichIngredientsByMicronutrient returns up to limit ingredient rows ordered by descending numeric
// micronutrient value for the given nutrient key, excluding any row whose allergens overlap excludedAllergens.
// It powers the deficiency food suggestions on the micronutrient analysis endpoint.
func (repository *GormNutritionCatalogRepository) FindTopRichIngredientsByMicronutrient(
	ctx context.Context,
	nutrientKey string,
	limit int,
	excludedAllergens []string,
) ([]models.Ingredient, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	resolvedKey, keyError := resolveMicronutrientJSONKey(nutrientKey)
	if keyError != nil {
		return nil, keyError
	}

	queryBuilder := repository.databaseConnection.WithContext(ctx).
		Model(&models.Ingredient{}).
		Where("(micronutrients_json::jsonb->>'" + resolvedKey + "') IS NOT NULL")

	if allergenCondition, allergenSlugs := buildAllergenExclusionCondition(excludedAllergens); allergenCondition != "" {
		queryBuilder = queryBuilder.Where(allergenCondition, allergenSlugs)
	}

	var results []models.Ingredient
	queryResult := queryBuilder.
		Order("(micronutrients_json::jsonb->>'" + resolvedKey + "')::numeric DESC").
		Limit(resolveCatalogSearchLimit(limit)).
		Find(&results)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}

	return results, nil
}

// validateCatalogQueryVector rejects empty or non-canonical-dimension query vectors before they reach the database.
func validateCatalogQueryVector(queryVector pgvector.Vector) error {
	dimensionCount := len(queryVector.Slice())
	if dimensionCount == 0 {
		return errors.New("query vector must not be empty")
	}
	if dimensionCount != models.NutritionEmbeddingDimensionCount {
		return fmt.Errorf(
			"query vector must have %d dimensions, got %d",
			models.NutritionEmbeddingDimensionCount,
			dimensionCount,
		)
	}
	return nil
}

// normalizeExcludedAllergenSlugs retains only canonical allergy slugs (deduplicated, order-preserving).
func normalizeExcludedAllergenSlugs(excluded []string) []string {
	normalized := make([]string, 0, len(excluded))
	seen := make(map[string]struct{}, len(excluded))
	for _, candidate := range excluded {
		slug := strings.ToLower(strings.TrimSpace(candidate))
		if slug == "" || !models.IsCanonicalAllergySlug(slug) {
			continue
		}
		if _, alreadyAdded := seen[slug]; alreadyAdded {
			continue
		}
		seen[slug] = struct{}{}
		normalized = append(normalized, slug)
	}
	return normalized
}

// buildAllergenExclusionCondition returns a parameterized SQL fragment and canonical slug slice that excludes
// rows whose allergens_json array overlaps any canonical excluded allergen slug, or ("", nil) when empty.
// Avoids PostgreSQL's "?|" operator so GORM does not misinterpret "?" as a bind placeholder.
func buildAllergenExclusionCondition(excluded []string) (string, []string) {
	normalized := normalizeExcludedAllergenSlugs(excluded)
	if len(normalized) == 0 {
		return "", nil
	}

	return "NOT EXISTS (SELECT 1 FROM jsonb_array_elements_text(allergens_json::jsonb) AS allergen_elem WHERE allergen_elem IN ?)", normalized
}

// normalizeCustomExcludedAllergenTerms retains deduplicated, sanitized custom (non-canonical)
// allergy terms matching customAllergenTermPattern, preserving input order.
func normalizeCustomExcludedAllergenTerms(excluded []string) []string {
	normalized := make([]string, 0, len(excluded))
	seen := make(map[string]struct{}, len(excluded))
	for _, candidate := range excluded {
		term := strings.ToLower(strings.TrimSpace(candidate))
		if term == "" || models.IsCanonicalAllergySlug(term) {
			continue
		}
		if !customAllergenTermPattern.MatchString(term) {
			continue
		}
		if _, alreadyAdded := seen[term]; alreadyAdded {
			continue
		}
		seen[term] = struct{}{}
		normalized = append(normalized, term)
	}
	return normalized
}

// applyCustomAllergenExclusionFilters adds parameterized case-insensitive title/ingredients_json
// substring exclusion filters for each sanitized custom allergy term.
func applyCustomAllergenExclusionFilters(queryBuilder *gorm.DB, excluded []string) *gorm.DB {
	for _, customTerm := range normalizeCustomExcludedAllergenTerms(excluded) {
		likePattern := "%" + customTerm + "%"
		queryBuilder = queryBuilder.Where(
			"NOT (LOWER(title) LIKE LOWER(?) OR LOWER(ingredients_json) LIKE LOWER(?))",
			likePattern,
			likePattern,
		)
	}
	return queryBuilder
}

// resolveCatalogSearchLimit clamps the requested search limit to the inclusive range [1, maximumNutritionCatalogSearchLimit].
func resolveCatalogSearchLimit(limit int) int {
	if limit <= 0 {
		return defaultNutritionCatalogSearchLimit
	}
	if limit > maximumNutritionCatalogSearchLimit {
		return maximumNutritionCatalogSearchLimit
	}
	return limit
}

// SearchIngredients returns ingredient catalog rows matching an optional case-insensitive label query and
// category filter, paginated by limit and offset, alongside the total number of matching rows.
func (repository *GormNutritionCatalogRepository) SearchIngredients(
	ctx context.Context,
	query string,
	category string,
	limit int,
	offset int,
) ([]models.Ingredient, int64, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, 0, errors.New("database connection must not be nil")
	}

	queryBuilder := repository.databaseConnection.WithContext(ctx).Model(&models.Ingredient{})

	trimmedQuery := strings.TrimSpace(query)
	if trimmedQuery != "" {
		queryBuilder = queryBuilder.Where("LOWER(label) LIKE LOWER(?)", "%"+trimmedQuery+"%")
	}

	trimmedCategory := strings.TrimSpace(category)
	if trimmedCategory != "" {
		queryBuilder = queryBuilder.Where("LOWER(category) = LOWER(?)", trimmedCategory)
	}

	var totalCount int64
	if countError := queryBuilder.Count(&totalCount).Error; countError != nil {
		return nil, 0, countError
	}

	var results []models.Ingredient
	resolvedOffset := resolveCatalogSearchOffset(offset)
	queryResult := queryBuilder.
		Order("label ASC").
		Limit(resolveCatalogSearchLimit(limit)).
		Offset(resolvedOffset).
		Find(&results)
	if queryResult.Error != nil {
		return nil, 0, queryResult.Error
	}

	return results, totalCount, nil
}

// FindIngredientsByIDsOrLabels returns up to limit ingredients whose primary key matches ids OR whose
// label matches labels (case-insensitive). It builds the compact stateless ingredient_catalog slice
// forwarded to py-ai so py-ai never queries the database directly.
func (repository *GormNutritionCatalogRepository) FindIngredientsByIDsOrLabels(
	ctx context.Context,
	ids []string,
	labels []string,
	limit int,
) ([]models.Ingredient, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	trimmedIDs := trimAndFilterBlankStrings(ids)
	trimmedLabels := trimAndFilterBlankStrings(labels)
	if len(trimmedIDs) == 0 && len(trimmedLabels) == 0 {
		return []models.Ingredient{}, nil
	}

	queryBuilder := repository.databaseConnection.WithContext(ctx).Model(&models.Ingredient{})
	if len(trimmedIDs) > 0 {
		queryBuilder = queryBuilder.Where("id IN ?", trimmedIDs)
	}
	if len(trimmedLabels) > 0 {
		lowerLabels := lowercaseStrings(trimmedLabels)
		queryBuilder = queryBuilder.Or("LOWER(label) IN ?", lowerLabels)
	}

	var results []models.Ingredient
	queryResult := queryBuilder.Limit(resolveCatalogSearchLimit(limit)).Find(&results)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}

	return results, nil
}

// SearchAndFilterRecipes returns recipe rows visible to userID (owner_user_id IS NULL OR owner_user_id = userID)
// filtered by text, cuisine, meal, dietary tags, excluded allergens, ingredient, calorie/macro ranges, max time,
// and pagination, alongside the total number of matching rows.
func (repository *GormNutritionCatalogRepository) SearchAndFilterRecipes(
	ctx context.Context,
	userID string,
	filter RecipeSearchFilter,
) ([]models.Recipe, int64, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, 0, errors.New("database connection must not be nil")
	}

	trimmedUserID := strings.TrimSpace(userID)
	if trimmedUserID == "" {
		return nil, 0, errors.New("user ID must not be empty")
	}

	var totalCount int64
	countQuery := repository.buildFilteredRecipeQuery(ctx, trimmedUserID, filter)
	if countError := countQuery.Count(&totalCount).Error; countError != nil {
		return nil, 0, countError
	}

	page, pageSize := resolveRecipePagination(filter.Page, filter.PageSize)
	var results []models.Recipe
	listQuery := repository.buildFilteredRecipeQuery(ctx, trimmedUserID, filter)
	queryResult := listQuery.
		Order("id ASC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&results)
	if queryResult.Error != nil {
		return nil, 0, queryResult.Error
	}

	return results, totalCount, nil
}

// buildFilteredRecipeQuery applies the owner visibility and every optional filter to a fresh query builder.
func (repository *GormNutritionCatalogRepository) buildFilteredRecipeQuery(
	ctx context.Context,
	userID string,
	filter RecipeSearchFilter,
) *gorm.DB {
	queryBuilder := repository.databaseConnection.WithContext(ctx).
		Model(&models.Recipe{}).
		Where(buildRecipeViewerVisibilityCondition(), userID, models.RecipeModerationStatusApproved)

	trimmedQuery := strings.TrimSpace(filter.Query)
	if trimmedQuery != "" {
		likePattern := "%" + trimmedQuery + "%"
		queryBuilder = queryBuilder.Where(
			"LOWER(title) LIKE LOWER(?) OR LOWER(cuisine) LIKE LOWER(?) OR LOWER(ingredients_json) LIKE LOWER(?)",
			likePattern,
			likePattern,
			likePattern,
		)
	}

	if trimmedCuisine := strings.TrimSpace(filter.Cuisine); trimmedCuisine != "" {
		queryBuilder = queryBuilder.Where("LOWER(cuisine) = LOWER(?)", trimmedCuisine)
	}

	if trimmedMeal := strings.ToLower(strings.TrimSpace(filter.Meal)); trimmedMeal != "" {
		queryBuilder = queryBuilder.Where("LOWER(meal) = ?", trimmedMeal)
	}

	for _, tagCondition := range buildDietaryTagContainmentConditions(filter.DietaryTags) {
		queryBuilder = queryBuilder.Where(tagCondition.condition, tagCondition.argument)
	}

	if allergenCondition, allergenSlugs := buildAllergenExclusionCondition(filter.ExcludedAllergens); allergenCondition != "" {
		queryBuilder = queryBuilder.Where(allergenCondition, allergenSlugs)
	}
	queryBuilder = applyCustomAllergenExclusionFilters(queryBuilder, filter.ExcludedAllergens)

	if trimmedIngredient := strings.TrimSpace(filter.Ingredient); trimmedIngredient != "" {
		queryBuilder = queryBuilder.Where("LOWER(ingredients_json) LIKE LOWER(?)", "%"+trimmedIngredient+"%")
	}

	queryBuilder = applyNutritionRangeConditions(queryBuilder, "calories", filter.MinCalories, filter.MaxCalories)
	queryBuilder = applyNutritionRangeConditions(queryBuilder, "protein", filter.MinProtein, filter.MaxProtein)
	queryBuilder = applyNutritionRangeConditions(queryBuilder, "carbs", filter.MinCarbs, filter.MaxCarbs)
	queryBuilder = applyNutritionRangeConditions(queryBuilder, "fats", filter.MinFats, filter.MaxFats)

	queryBuilder = applyMicronutrientRangeConditions(queryBuilder, "vitamin_d_mcg", filter.MinVitaminD, nil)
	queryBuilder = applyMicronutrientRangeConditions(queryBuilder, "vitamin_b12_mcg", filter.MinVitaminB12, nil)
	queryBuilder = applyMicronutrientRangeConditions(queryBuilder, "vitamin_c_mg", filter.MinVitaminC, nil)
	queryBuilder = applyMicronutrientRangeConditions(queryBuilder, "iron_mg", filter.MinIron, nil)
	queryBuilder = applyMicronutrientRangeConditions(queryBuilder, "calcium_mg", filter.MinCalcium, nil)
	queryBuilder = applyMicronutrientRangeConditions(queryBuilder, "magnesium_mg", filter.MinMagnesium, nil)
	queryBuilder = applyMicronutrientRangeConditions(queryBuilder, "potassium_mg", filter.MinPotassium, nil)
	queryBuilder = applyMicronutrientRangeConditions(queryBuilder, "fiber_g", filter.MinFiber, nil)
	queryBuilder = applyMicronutrientRangeConditions(queryBuilder, "sodium_mg", nil, filter.MaxSodium)

	if filter.MaxTimeMinutes != nil {
		queryBuilder = queryBuilder.Where("time_minutes <= ?", *filter.MaxTimeMinutes)
	}

	return queryBuilder
}

// FindRecipeByIDForUser returns a recipe by ID visible to userID, or (nil, nil) when the recipe does not
// exist or is owned by a different user. This enforces private-recipe isolation across all recipe endpoints.
func (repository *GormNutritionCatalogRepository) FindRecipeByIDForUser(
	ctx context.Context,
	id string,
	userID string,
) (*models.Recipe, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return nil, errors.New("recipe ID must not be empty")
	}

	trimmedUserID := strings.TrimSpace(userID)
	if trimmedUserID == "" {
		return nil, errors.New("user ID must not be empty")
	}

	var recipeRecord models.Recipe
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("id = ?", trimmedID).
		Where(buildRecipeViewerVisibilityCondition(), trimmedUserID, models.RecipeModerationStatusApproved).
		First(&recipeRecord)
	if queryResult.Error != nil {
		if errors.Is(queryResult.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, queryResult.Error
	}

	return &recipeRecord, nil
}

// CreateRecipeForUser validates a non-empty OwnerUserID and inserts the recipe inside a single GORM transaction.
func (repository *GormNutritionCatalogRepository) CreateRecipeForUser(
	ctx context.Context,
	recipe *models.Recipe,
) (*models.Recipe, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	if recipe == nil {
		return nil, errors.New("recipe must not be nil")
	}
	if recipe.OwnerUserID == nil || strings.TrimSpace(*recipe.OwnerUserID) == "" {
		return nil, errors.New("recipe owner user ID must not be empty")
	}

	transactionError := repository.databaseConnection.WithContext(ctx).Transaction(func(transactionDB *gorm.DB) error {
		return transactionDB.Create(recipe).Error
	})
	if transactionError != nil {
		return nil, transactionError
	}

	return recipe, nil
}

// UpdateRecipeEmbeddingByID persists one 384-dimension pgvector embedding for the recipe with the given ID.
func (repository *GormNutritionCatalogRepository) UpdateRecipeEmbeddingByID(
	ctx context.Context,
	id string,
	embedding pgvector.Vector,
) error {
	if repository == nil || repository.databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}

	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return errors.New("recipe ID must not be empty")
	}
	if validationError := validateCatalogQueryVector(embedding); validationError != nil {
		return validationError
	}

	return repository.databaseConnection.WithContext(ctx).
		Model(&models.Recipe{}).
		Where("id = ?", trimmedID).
		Update("embedding", embedding).Error
}

// buildRecipeOwnerVisibilityCondition returns the parameterized owner-isolation SQL.
func buildRecipeOwnerVisibilityCondition() string {
	return "owner_user_id IS NULL OR owner_user_id = ?"
}

// buildRecipeViewerVisibilityCondition returns parameterized visibility SQL for shared recipes, the viewer's
// own recipes, and approved community recipes so recommendations can be opened by other users.
func buildRecipeViewerVisibilityCondition() string {
	return "owner_user_id IS NULL OR owner_user_id = ? OR moderation_status = ?"
}

// dietaryTagContainmentCondition pairs a parameterized EXISTS fragment with its lowercase tag argument.
type dietaryTagContainmentCondition struct {
	condition string
	argument  string
}

// buildDietaryTagContainmentConditions returns one parameterized EXISTS fragment per requested tag so every
// requested tag must be present in dietary_tags_json. It avoids PostgreSQL's "?" operator so GORM does not
// misinterpret the bind placeholder, and normalizes tags to lowercase canonical form.
func buildDietaryTagContainmentConditions(tags []string) []dietaryTagContainmentCondition {
	conditions := make([]dietaryTagContainmentCondition, 0, len(tags))
	for _, rawTag := range tags {
		trimmedTag := strings.ToLower(strings.TrimSpace(rawTag))
		if trimmedTag == "" {
			continue
		}
		conditions = append(conditions, dietaryTagContainmentCondition{
			condition: "EXISTS (SELECT 1 FROM jsonb_array_elements_text(dietary_tags_json::jsonb) AS tag_elem WHERE LOWER(tag_elem) = ?)",
			argument:  trimmedTag,
		})
	}
	return conditions
}

// applyNutritionRangeConditions adds (nutrition_json::jsonb->>'key')::numeric range bounds when the pointer is non-nil.
func applyNutritionRangeConditions(queryBuilder *gorm.DB, key string, minimum *float64, maximum *float64) *gorm.DB {
	expression := "(nutrition_json::jsonb->>'" + key + "')::numeric"
	if minimum != nil {
		queryBuilder = queryBuilder.Where(expression+" >= ?", *minimum)
	}
	if maximum != nil {
		queryBuilder = queryBuilder.Where(expression+" <= ?", *maximum)
	}
	return queryBuilder
}

// applyMicronutrientRangeConditions adds (micronutrients_json::jsonb->>'key')::numeric range bounds
// when the corresponding pointer is non-nil. The JSON key must already be whitelisted by callers.
func applyMicronutrientRangeConditions(queryBuilder *gorm.DB, key string, minimum *float64, maximum *float64) *gorm.DB {
	expression := "(micronutrients_json::jsonb->>'" + key + "')::numeric"
	if minimum != nil {
		queryBuilder = queryBuilder.Where(expression+" >= ?", *minimum)
	}
	if maximum != nil {
		queryBuilder = queryBuilder.Where(expression+" <= ?", *maximum)
	}
	return queryBuilder
}

// resolveRecipePagination normalizes page and pageSize into valid inclusive ranges (page >= 1, 1 <= pageSize <= 50).
func resolveRecipePagination(page int, pageSize int) (int, int) {
	resolvedPage := page
	if resolvedPage < 1 {
		resolvedPage = 1
	}

	resolvedPageSize := pageSize
	if resolvedPageSize <= 0 {
		resolvedPageSize = defaultRecipeSearchPageSize
	}
	if resolvedPageSize > maximumRecipeSearchPageSize {
		resolvedPageSize = maximumRecipeSearchPageSize
	}

	return resolvedPage, resolvedPageSize
}

// resolveCatalogSearchOffset clamps the requested offset to a non-negative value.
func resolveCatalogSearchOffset(offset int) int {
	if offset < 0 {
		return 0
	}
	return offset
}

// trimAndFilterBlankStrings trims whitespace and drops blank entries while preserving order.
func trimAndFilterBlankStrings(values []string) []string {
	trimmed := make([]string, 0, len(values))
	for _, value := range values {
		if cleaned := strings.TrimSpace(value); cleaned != "" {
			trimmed = append(trimmed, cleaned)
		}
	}
	return trimmed
}

// lowercaseStrings lowercases every entry and returns a new slice.
func lowercaseStrings(values []string) []string {
	lowered := make([]string, 0, len(values))
	for _, value := range values {
		lowered = append(lowered, strings.ToLower(value))
	}
	return lowered
}
