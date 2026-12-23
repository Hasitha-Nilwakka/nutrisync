// This file contains unit tests for GormNutritionCatalogRepository using a GORM dry-run database (no live PostgreSQL),
// plus pure-function tests for vector validation, allergen normalization, and the hard SQL exclusion filter.
package repositories

import (
	"context"
	"strings"
	"testing"

	"github.com/pgvector/pgvector-go"
	"nutrysync/go-api/models"
)

// buildTestQueryVector builds a valid 384-dimension query vector for search tests.
func buildTestQueryVector() pgvector.Vector {
	return pgvector.NewVector(make([]float32, models.NutritionEmbeddingDimensionCount))
}

// TestNewGormNutritionCatalogRepositoryValidatesDatabaseConnection verifies constructor validation and interface compliance.
func TestNewGormNutritionCatalogRepositoryValidatesDatabaseConnection(testingInstance *testing.T) {
	if _, constructorError := NewGormNutritionCatalogRepository(nil); constructorError == nil {
		testingInstance.Fatal("expected error when initializing NewGormNutritionCatalogRepository with nil *gorm.DB")
	}

	repository, constructorError := NewGormNutritionCatalogRepository(createDryRunGormDatabaseConnection(testingInstance))
	if constructorError != nil {
		testingInstance.Fatalf("expected NewGormNutritionCatalogRepository to succeed, got: %v", constructorError)
	}

	if repository == nil {
		testingInstance.Fatal("expected non-nil NutritionCatalogRepository")
	}
	var _ NutritionCatalogRepository = repository
}

// TestValidateCatalogQueryVectorRejectsEmptyAndWrongDimensions verifies vector validation contract.
func TestValidateCatalogQueryVectorRejectsEmptyAndWrongDimensions(testingInstance *testing.T) {
	if validationError := validateCatalogQueryVector(pgvector.NewVector(nil)); validationError == nil {
		testingInstance.Fatal("expected error for empty query vector")
	}
	if validationError := validateCatalogQueryVector(pgvector.NewVector([]float32{0.1, 0.2})); validationError == nil {
		testingInstance.Fatal("expected error for wrong-dimension query vector")
	}
	if validationError := validateCatalogQueryVector(buildTestQueryVector()); validationError != nil {
		testingInstance.Fatalf("expected valid query vector to pass, got: %v", validationError)
	}
}

// TestNormalizeExcludedAllergenSlugsKeepsOnlyCanonicalAndDeduplicates verifies allergen normalization.
func TestNormalizeExcludedAllergenSlugsKeepsOnlyCanonicalAndDeduplicates(testingInstance *testing.T) {
	normalized := normalizeExcludedAllergenSlugs([]string{"peanuts", "PEANUTS", "tree-nuts", "not-an-allergen", "  milk-dairy "})
	if len(normalized) != 3 {
		testingInstance.Fatalf("expected 3 canonical slugs, got %v", normalized)
	}
	expectedOrder := []string{"peanuts", "tree-nuts", "milk-dairy"}
	for index, slug := range expectedOrder {
		if normalized[index] != slug {
			testingInstance.Errorf("expected slug %q at index %d, got %q", slug, index, normalized[index])
		}
	}
}

// TestBuildAllergenExclusionConditionBuildsHardSQLAndIgnoresInvalidSlugs verifies the parameterized SQL fragment contract.
func TestBuildAllergenExclusionConditionBuildsHardSQLAndIgnoresInvalidSlugs(testingInstance *testing.T) {
	condition, slugs := buildAllergenExclusionCondition([]string{"peanuts", "tree-nuts"})
	expectedCondition := "NOT EXISTS (SELECT 1 FROM jsonb_array_elements_text(allergens_json::jsonb) AS allergen_elem WHERE allergen_elem IN ?)"
	if condition != expectedCondition {
		testingInstance.Fatalf("unexpected exclusion condition: %q", condition)
	}
	if len(slugs) != 2 || slugs[0] != "peanuts" || slugs[1] != "tree-nuts" {
		testingInstance.Fatalf("unexpected exclusion slugs: %v", slugs)
	}
	if condition, slugs := buildAllergenExclusionCondition([]string{"not-an-allergen"}); condition != "" || slugs != nil {
		testingInstance.Fatalf("expected empty condition and nil slugs for non-canonical slug, got %q / %v", condition, slugs)
	}
	if condition, slugs := buildAllergenExclusionCondition(nil); condition != "" || slugs != nil {
		testingInstance.Fatalf("expected empty condition and nil slugs for nil slugs, got %q / %v", condition, slugs)
	}
}

// TestSearchSimilarIngredientsRejectsEmptyVectorAndRunsDry verifies vector validation and dry-run query generation.
func TestSearchSimilarIngredientsRejectsEmptyVectorAndRunsDry(testingInstance *testing.T) {
	repository, _ := NewGormNutritionCatalogRepository(createDryRunGormDatabaseConnection(testingInstance))
	ctx := context.Background()

	if _, searchError := repository.SearchSimilarIngredients(ctx, pgvector.NewVector(nil), nil, 10); searchError == nil {
		testingInstance.Fatal("expected error when searching with an empty vector")
	}

	if _, searchError := repository.SearchSimilarIngredients(ctx, buildTestQueryVector(), []string{"peanuts"}, 5); searchError != nil {
		testingInstance.Fatalf("expected dry-run ingredient search to succeed, got: %v", searchError)
	}
}

// TestCustomAllergenExclusionFilterNormalizesAndAppliesParameterizedRecipeSearchFilter verifies that
// non-canonical custom allergy tags are sanitized and excluded via parameterized title/ingredients_json LIKE filters.
func TestCustomAllergenExclusionFilterNormalizesAndAppliesParameterizedRecipeSearchFilter(testingInstance *testing.T) {
	customTerms := normalizeCustomExcludedAllergenTerms(
		[]string{"peanuts", "Tomato", "  TOMATO ", "bad<script>!", "   ", strings.Repeat("a", 65)},
	)
	if len(customTerms) != 1 || customTerms[0] != "tomato" {
		testingInstance.Fatalf("expected only normalized custom term %q, got %v", "tomato", customTerms)
	}

	repository, _ := NewGormNutritionCatalogRepository(createDryRunGormDatabaseConnection(testingInstance))
	ctx := context.Background()
	filter := RecipeSearchFilter{
		ExcludedAllergens: []string{"peanuts", "Tomato", "bad<script>!"},
	}

	var recipes []models.Recipe
	queryResult := repository.buildFilteredRecipeQuery(ctx, "user-1", filter).Find(&recipes)
	if queryResult.Error != nil {
		testingInstance.Fatalf("expected dry-run custom allergen query to succeed, got: %v", queryResult.Error)
	}

	generatedSQL := queryResult.Statement.SQL.String()
	if !strings.Contains(generatedSQL, "NOT EXISTS (SELECT 1 FROM jsonb_array_elements_text(allergens_json::jsonb)") {
		testingInstance.Errorf("expected canonical allergen NOT EXISTS filter to be preserved, got: %s", generatedSQL)
	}
	if !strings.Contains(generatedSQL, "NOT (LOWER(title) LIKE LOWER(") ||
		!strings.Contains(generatedSQL, "LOWER(ingredients_json) LIKE LOWER(") {
		testingInstance.Errorf("expected parameterized custom allergen LIKE filter, got: %s", generatedSQL)
	}
	if strings.Contains(generatedSQL, "tomato") || strings.Contains(generatedSQL, "bad<script>!") {
		testingInstance.Errorf("expected custom allergen terms to be bound as parameters, got: %s", generatedSQL)
	}

	tomatoPatternCount := 0
	for _, variable := range queryResult.Statement.Vars {
		if variable == "%tomato%" {
			tomatoPatternCount++
		}
	}
	if tomatoPatternCount != 2 {
		testingInstance.Errorf("expected two %q bound parameters for title and ingredients_json, got %d", "%tomato%", tomatoPatternCount)
	}

	if _, searchError := repository.SearchSimilarRecipes(ctx, buildTestQueryVector(), []string{"tomato"}, 5); searchError != nil {
		testingInstance.Fatalf("expected dry-run recipe similarity search with custom allergen to succeed, got: %v", searchError)
	}
	if _, _, searchError := repository.SearchAndFilterRecipes(ctx, "user-1", filter); searchError != nil {
		testingInstance.Fatalf("expected dry-run filtered recipe search with custom allergen to succeed, got: %v", searchError)
	}
}

// TestSearchSimilarRecipesRejectsEmptyVectorAndRunsDry verifies vector validation and dry-run query generation.
func TestSearchSimilarRecipesRejectsEmptyVectorAndRunsDry(testingInstance *testing.T) {
	repository, _ := NewGormNutritionCatalogRepository(createDryRunGormDatabaseConnection(testingInstance))
	ctx := context.Background()

	if _, searchError := repository.SearchSimilarRecipes(ctx, pgvector.NewVector(nil), nil, 10); searchError == nil {
		testingInstance.Fatal("expected error when searching with an empty vector")
	}

	if _, searchError := repository.SearchSimilarRecipes(ctx, buildTestQueryVector(), []string{"milk-dairy"}, 5); searchError != nil {
		testingInstance.Fatalf("expected dry-run recipe search to succeed, got: %v", searchError)
	}
}

// TestSearchSimilarRecipesIncludesApprovedCommunityRecipesAndExcludesUnapproved verifies the RAG retrieval
// predicate drops the shared-only owner filter while keeping the approved moderation-status gate.
func TestSearchSimilarRecipesIncludesApprovedCommunityRecipesAndExcludesUnapproved(testingInstance *testing.T) {
	repository, _ := NewGormNutritionCatalogRepository(createDryRunGormDatabaseConnection(testingInstance))
	ctx := context.Background()

	var recipes []models.Recipe
	queryResult := repository.buildSimilarRecipesQuery(ctx, buildTestQueryVector(), nil).Find(&recipes)
	if queryResult.Error != nil {
		testingInstance.Fatalf("expected dry-run recipe RAG query to succeed, got: %v", queryResult.Error)
	}

	generatedSQL := queryResult.Statement.SQL.String()
	if !strings.Contains(generatedSQL, "moderation_status = $") {
		testingInstance.Fatalf("expected approved moderation-status filter, got: %s", generatedSQL)
	}
	if strings.Contains(generatedSQL, "owner_user_id") {
		testingInstance.Fatalf("expected owner_user_id filter removed so approved community recipes participate, got: %s", generatedSQL)
	}
	foundApprovedStatusArgument := false
	for _, variable := range queryResult.Statement.Vars {
		if variable == models.RecipeModerationStatusApproved {
			foundApprovedStatusArgument = true
		}
	}
	if !foundApprovedStatusArgument {
		testingInstance.Fatalf("expected approved moderation status bound as %q, got vars %v", models.RecipeModerationStatusApproved, queryResult.Statement.Vars)
	}
}

// TestUpdateRecipeEmbeddingByIDValidatesInputsAndRunsDry verifies embedding persistence validation and dry-run.
func TestUpdateRecipeEmbeddingByIDValidatesInputsAndRunsDry(testingInstance *testing.T) {
	var nilRepository *GormNutritionCatalogRepository
	if updateError := nilRepository.UpdateRecipeEmbeddingByID(context.Background(), "rec-0001", buildTestQueryVector()); updateError == nil {
		testingInstance.Fatal("expected error when updating embedding on nil repository")
	}

	repository, _ := NewGormNutritionCatalogRepository(createDryRunGormDatabaseConnection(testingInstance))
	ctx := context.Background()
	if updateError := repository.UpdateRecipeEmbeddingByID(ctx, "   ", buildTestQueryVector()); updateError == nil {
		testingInstance.Fatal("expected error when recipe ID is blank")
	}
	if updateError := repository.UpdateRecipeEmbeddingByID(ctx, "rec-0001", pgvector.NewVector([]float32{0.1, 0.2})); updateError == nil {
		testingInstance.Fatal("expected error for wrong-dimension embedding")
	}
	if updateError := repository.UpdateRecipeEmbeddingByID(ctx, "rec-0001", buildTestQueryVector()); updateError != nil {
		testingInstance.Fatalf("expected dry-run embedding update to succeed, got: %v", updateError)
	}
}

// TestBuildRecipeViewerVisibilityConditionAllowsApprovedCommunityRecipes verifies viewer visibility SQL.
func TestBuildRecipeViewerVisibilityConditionAllowsApprovedCommunityRecipes(testingInstance *testing.T) {
	condition := buildRecipeViewerVisibilityCondition()
	expectedCondition := "owner_user_id IS NULL OR owner_user_id = ? OR moderation_status = ?"
	if condition != expectedCondition {
		testingInstance.Fatalf("unexpected recipe viewer visibility condition: %q", condition)
	}
}

// TestFindIngredientAndRecipeByIDRejectBlankIDs verifies lookup validation.
func TestFindIngredientAndRecipeByIDRejectBlankIDs(testingInstance *testing.T) {
	repository, _ := NewGormNutritionCatalogRepository(createDryRunGormDatabaseConnection(testingInstance))
	ctx := context.Background()

	if _, lookupError := repository.FindIngredientByID(ctx, "   "); lookupError == nil {
		testingInstance.Fatal("expected error when ingredient id is blank")
	}
	if _, lookupError := repository.FindRecipeByID(ctx, "   "); lookupError == nil {
		testingInstance.Fatal("expected error when recipe id is blank")
	}
}

// TestResolveCatalogSearchLimitClampsToRange verifies limit clamping.
func TestResolveCatalogSearchLimitClampsToRange(testingInstance *testing.T) {
	if limit := resolveCatalogSearchLimit(0); limit != defaultNutritionCatalogSearchLimit {
		testingInstance.Errorf("expected default limit %d, got %d", defaultNutritionCatalogSearchLimit, limit)
	}
	if limit := resolveCatalogSearchLimit(500); limit != maximumNutritionCatalogSearchLimit {
		testingInstance.Errorf("expected max limit %d, got %d", maximumNutritionCatalogSearchLimit, limit)
	}
	if limit := resolveCatalogSearchLimit(25); limit != 25 {
		testingInstance.Errorf("expected limit 25, got %d", limit)
	}
}

// TestSearchIngredientsRunsDryAndValidates verifies SearchIngredients query generation in dry-run mode.
func TestSearchIngredientsRunsDryAndValidates(testingInstance *testing.T) {
	repository, _ := NewGormNutritionCatalogRepository(createDryRunGormDatabaseConnection(testingInstance))
	ctx := context.Background()

	ingredients, totalCount, searchError := repository.SearchIngredients(ctx, "broc", "produce", 25, 0)
	if searchError != nil {
		testingInstance.Fatalf("expected dry-run SearchIngredients to succeed, got: %v", searchError)
	}
	if totalCount != 0 {
		testingInstance.Errorf("expected dry-run total count 0, got %d", totalCount)
	}
	_ = ingredients
}

// TestFindIngredientsByIDsOrLabelsReturnsEmptyForBlankInputs verifies blank-input short-circuit and dry-run lookup.
func TestFindIngredientsByIDsOrLabelsReturnsEmptyForBlankInputs(testingInstance *testing.T) {
	repository, _ := NewGormNutritionCatalogRepository(createDryRunGormDatabaseConnection(testingInstance))
	ctx := context.Background()

	ingredients, lookupError := repository.FindIngredientsByIDsOrLabels(ctx, nil, nil, 50)
	if lookupError != nil {
		testingInstance.Fatalf("expected blank-input lookup to succeed, got: %v", lookupError)
	}
	if len(ingredients) != 0 {
		testingInstance.Fatalf("expected empty result for blank inputs, got %d ingredients", len(ingredients))
	}

	if _, lookupError = repository.FindIngredientsByIDsOrLabels(ctx, []string{"ing-0001"}, []string{"broccoli"}, 10); lookupError != nil {
		testingInstance.Fatalf("expected dry-run ingredient lookup to succeed, got: %v", lookupError)
	}
}

// TestSearchAndFilterRecipesValidatesUserIDAndRunsDry verifies user isolation and dry-run filter query generation.
func TestSearchAndFilterRecipesValidatesUserIDAndRunsDry(testingInstance *testing.T) {
	repository, _ := NewGormNutritionCatalogRepository(createDryRunGormDatabaseConnection(testingInstance))
	ctx := context.Background()

	if _, _, searchError := repository.SearchAndFilterRecipes(ctx, "   ", RecipeSearchFilter{}); searchError == nil {
		testingInstance.Fatal("expected error when userID is blank")
	}

	minCalories := 200.0
	maxTimeMinutes := 30
	filter := RecipeSearchFilter{
		Query:             "quinoa",
		Cuisine:           "Mediterranean",
		Meal:              "lunch",
		DietaryTags:       []string{"vegetarian", "gluten-free"},
		ExcludedAllergens: []string{"peanuts"},
		Ingredient:        "quinoa",
		MinCalories:       &minCalories,
		MaxTimeMinutes:    &maxTimeMinutes,
		Page:              2,
		PageSize:          50,
	}

	recipes, totalCount, searchError := repository.SearchAndFilterRecipes(ctx, "user-1", filter)
	if searchError != nil {
		testingInstance.Fatalf("expected dry-run SearchAndFilterRecipes to succeed, got: %v", searchError)
	}
	if totalCount != 0 {
		testingInstance.Errorf("expected dry-run total count 0, got %d", totalCount)
	}
	_ = recipes
}

// TestFindRecipeByIDForUserValidatesInputsAndRunsDry verifies private-recipe lookup validation.
func TestFindRecipeByIDForUserValidatesInputsAndRunsDry(testingInstance *testing.T) {
	repository, _ := NewGormNutritionCatalogRepository(createDryRunGormDatabaseConnection(testingInstance))
	ctx := context.Background()

	if _, lookupError := repository.FindRecipeByIDForUser(ctx, "   ", "user-1"); lookupError == nil {
		testingInstance.Fatal("expected error when recipe ID is blank")
	}
	if _, lookupError := repository.FindRecipeByIDForUser(ctx, "rec-0001", "   "); lookupError == nil {
		testingInstance.Fatal("expected error when userID is blank")
	}

	recipeRecord, lookupError := repository.FindRecipeByIDForUser(ctx, "rec-0001", "user-1")
	if lookupError != nil {
		testingInstance.Fatalf("expected dry-run FindRecipeByIDForUser to succeed, got: %v", lookupError)
	}
	if recipeRecord == nil {
		testingInstance.Fatal("expected non-nil recipe record in dry-run mode")
	}
}

// TestCreateRecipeForUserValidatesOwnerAndInsertsInTransaction verifies transaction-based private recipe creation.
func TestCreateRecipeForUserValidatesOwnerAndInsertsInTransaction(testingInstance *testing.T) {
	repository, _ := NewGormNutritionCatalogRepository(createTransactionalDryRunGormDatabase(testingInstance))
	ctx := context.Background()

	if _, createError := repository.CreateRecipeForUser(ctx, nil); createError == nil {
		testingInstance.Fatal("expected error when recipe is nil")
	}

	recipeWithoutOwner := &models.Recipe{ID: "rec-no-owner", Title: "Untitled"}
	if _, createError := repository.CreateRecipeForUser(ctx, recipeWithoutOwner); createError == nil {
		testingInstance.Fatal("expected error when owner user ID is missing")
	}

	ownerUserID := "550e8400-e29b-41d4-a716-446655440001"
	ownedRecipe := &models.Recipe{ID: "rec-owned", Title: "Owned", OwnerUserID: &ownerUserID}
	createdRecipe, createError := repository.CreateRecipeForUser(ctx, ownedRecipe)
	if createError != nil {
		testingInstance.Fatalf("expected dry-run CreateRecipeForUser to succeed, got: %v", createError)
	}
	if createdRecipe == nil || createdRecipe.OwnerUserID == nil || *createdRecipe.OwnerUserID != ownerUserID {
		testingInstance.Fatalf("expected created recipe to preserve owner user ID, got %+v", createdRecipe)
	}
}

// TestBuildRecipeOwnerVisibilityConditionMatchesParameterizedSQL verifies the owner isolation SQL fragment.
func TestBuildRecipeOwnerVisibilityConditionMatchesParameterizedSQL(testingInstance *testing.T) {
	condition := buildRecipeOwnerVisibilityCondition()
	if condition != "owner_user_id IS NULL OR owner_user_id = ?" {
		testingInstance.Fatalf("unexpected owner visibility condition: %q", condition)
	}
}

// TestBuildDietaryTagContainmentConditionsParameterizesAndLowercases verifies tag filter building.
func TestBuildDietaryTagContainmentConditionsParameterizesAndLowercases(testingInstance *testing.T) {
	conditions := buildDietaryTagContainmentConditions([]string{"Vegetarian", " gluten-free ", ""})
	if len(conditions) != 2 {
		testingInstance.Fatalf("expected 2 dietary tag conditions, got %d", len(conditions))
	}
	if conditions[0].argument != "vegetarian" || conditions[1].argument != "gluten-free" {
		testingInstance.Fatalf("expected lowercase arguments, got %q / %q", conditions[0].argument, conditions[1].argument)
	}
	for _, tagCondition := range conditions {
		if !strings.Contains(tagCondition.condition, "jsonb_array_elements_text(dietary_tags_json::jsonb)") {
			testingInstance.Errorf("expected EXISTS jsonb fragment, got %q", tagCondition.condition)
		}
		if !strings.Contains(tagCondition.condition, "= ?") {
			testingInstance.Errorf("expected parameterized placeholder, got %q", tagCondition.condition)
		}
	}
}

// TestNutritionCatalogListAllIngredientsValidatesAndRunsDry verifies the full-catalog capability contract,
// nil-receiver validation, and dry-run query generation capped at 1000 rows.
func TestNutritionCatalogListAllIngredientsValidatesAndRunsDry(testingInstance *testing.T) {
	var nilRepository *GormNutritionCatalogRepository
	if _, listError := nilRepository.ListAllIngredients(context.Background()); listError == nil {
		testingInstance.Fatal("expected error when calling ListAllIngredients on a nil repository")
	}

	repository, _ := NewGormNutritionCatalogRepository(createDryRunGormDatabaseConnection(testingInstance))
	var capability AllIngredientsCatalogRepository = repository
	ingredients, listError := capability.ListAllIngredients(context.Background())
	if listError != nil {
		testingInstance.Fatalf("expected dry-run ListAllIngredients to succeed, got: %v", listError)
	}
	if len(ingredients) != 0 {
		testingInstance.Errorf("expected empty dry-run ingredient list, got %d", len(ingredients))
	}
	if maximumAllIngredientsCatalogRows != 1000 {
		testingInstance.Errorf("expected full catalog cap 1000, got %d", maximumAllIngredientsCatalogRows)
	}
}

// TestResolveRecipePaginationClampsToRange verifies page and pageSize normalization.
func TestResolveRecipePaginationClampsToRange(testingInstance *testing.T) {
	page, pageSize := resolveRecipePagination(0, 0)
	if page != 1 || pageSize != defaultRecipeSearchPageSize {
		testingInstance.Errorf("expected (1, %d), got (%d, %d)", defaultRecipeSearchPageSize, page, pageSize)
	}
	page, pageSize = resolveRecipePagination(3, 500)
	if page != 3 || pageSize != maximumRecipeSearchPageSize {
		testingInstance.Errorf("expected (3, %d), got (%d, %d)", maximumRecipeSearchPageSize, page, pageSize)
	}
}
