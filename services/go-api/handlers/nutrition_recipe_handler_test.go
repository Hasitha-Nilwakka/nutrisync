// This file contains unit tests for NutritionRecipeHandler covering:
// - 401 Unauthorized on all seven /api/nutrition/recipes* and /api/nutrition/ingredients routes
// - 404 private-recipe isolation (GET by ID for another user's recipe)
// - 400 validation for search numeric bounds, create payload, substitute target, and portion servings
// - search/filter behavior (meal, excluded allergens, ingredient)
// - create custom recipe invoking CalculateNutrition and persisting source "user-custom" + OwnerUserID
// - generate flow (RAG + py-ai + optional save) and SQL fallback when embedding is unavailable
// - semantic ingredient search via pgvector with SQL fallback when embedding is unavailable
// - substitute forwarding availableIngredients + allergies and merging pgvector-retrieved ingredients
// - adjust-portions scaling and function-calling recalculated nutrition
// - Embedding never serialized over JSON
package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pgvector/pgvector-go"
	"nutrysync/go-api/auth"
	"nutrysync/go-api/models"
	"nutrysync/go-api/nutrition"
	"nutrysync/go-api/repositories"
)

// inMemoryNutritionCatalogRepository is a test double implementing repositories.NutritionCatalogRepository
// with faithful in-memory filtering and owner isolation.
type inMemoryNutritionCatalogRepository struct {
	ingredients []models.Ingredient
	recipes     []models.Recipe

	searchSimilarIngredientsCallCount         int
	searchSimilarIngredientsVectors           []pgvector.Vector
	searchSimilarIngredientsExcludedAllergens [][]string
	searchSimilarIngredientsLimit             int
	searchSimilarIngredientsResults           []models.Ingredient
	searchSimilarIngredientsError             error
	filterSimilarRecipesForRAG                bool
}

func newInMemoryNutritionCatalogRepository() *inMemoryNutritionCatalogRepository {
	return &inMemoryNutritionCatalogRepository{}
}

func (repository *inMemoryNutritionCatalogRepository) CountIngredients(_ context.Context) (int64, error) {
	return int64(len(repository.ingredients)), nil
}

func (repository *inMemoryNutritionCatalogRepository) CountRecipes(_ context.Context) (int64, error) {
	return int64(len(repository.recipes)), nil
}

func (repository *inMemoryNutritionCatalogRepository) FindIngredientByID(_ context.Context, id string) (*models.Ingredient, error) {
	for index := range repository.ingredients {
		if repository.ingredients[index].ID == id {
			ingredient := repository.ingredients[index]
			return &ingredient, nil
		}
	}
	return nil, nil
}

func (repository *inMemoryNutritionCatalogRepository) FindRecipeByID(_ context.Context, id string) (*models.Recipe, error) {
	for index := range repository.recipes {
		if repository.recipes[index].ID == id {
			recipe := repository.recipes[index]
			return &recipe, nil
		}
	}
	return nil, nil
}

func (repository *inMemoryNutritionCatalogRepository) SearchSimilarIngredients(
	_ context.Context,
	queryVector pgvector.Vector,
	excludedAllergens []string,
	limit int,
) ([]models.Ingredient, error) {
	repository.searchSimilarIngredientsCallCount++
	repository.searchSimilarIngredientsVectors = append(repository.searchSimilarIngredientsVectors, queryVector)
	repository.searchSimilarIngredientsExcludedAllergens = append(
		repository.searchSimilarIngredientsExcludedAllergens,
		append([]string(nil), excludedAllergens...),
	)
	repository.searchSimilarIngredientsLimit = limit
	if repository.searchSimilarIngredientsError != nil {
		return nil, repository.searchSimilarIngredientsError
	}
	if len(repository.searchSimilarIngredientsResults) == 0 {
		return []models.Ingredient{}, nil
	}
	results := repository.searchSimilarIngredientsResults
	if limit > 0 && limit < len(results) {
		results = results[:limit]
	}
	return results, nil
}

func (repository *inMemoryNutritionCatalogRepository) SearchSimilarRecipes(
	_ context.Context,
	_ pgvector.Vector,
	excludedAllergens []string,
	limit int,
) ([]models.Recipe, error) {
	filtered := make([]models.Recipe, 0)
	for _, recipe := range repository.recipes {
		if repository.filterSimilarRecipesForRAG &&
			(recipe.Embedding == nil || recipe.ModerationStatus != models.RecipeModerationStatusApproved) {
			continue
		}
		if recipeExcludedByAnyRestrictionTerm(recipe, excludedAllergens) {
			continue
		}
		filtered = append(filtered, recipe)
		if len(filtered) >= limit {
			break
		}
	}
	return filtered, nil
}

func (repository *inMemoryNutritionCatalogRepository) SearchIngredients(
	_ context.Context,
	query string,
	category string,
	limit int,
	offset int,
) ([]models.Ingredient, int64, error) {
	filtered := make([]models.Ingredient, 0)
	for _, ingredient := range repository.ingredients {
		if query != "" && !strings.Contains(strings.ToLower(ingredient.Label), strings.ToLower(query)) {
			continue
		}
		if category != "" && !strings.EqualFold(ingredient.Category, category) {
			continue
		}
		filtered = append(filtered, ingredient)
	}
	total := int64(len(filtered))
	if offset > 0 {
		if offset >= len(filtered) {
			filtered = []models.Ingredient{}
		} else {
			filtered = filtered[offset:]
		}
	}
	if limit > 0 && limit < len(filtered) {
		filtered = filtered[:limit]
	}
	return filtered, total, nil
}

func (repository *inMemoryNutritionCatalogRepository) FindIngredientsByIDsOrLabels(
	_ context.Context,
	ids []string,
	labels []string,
	limit int,
) ([]models.Ingredient, error) {
	idSet := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		idSet[id] = struct{}{}
	}
	labelSet := make(map[string]struct{}, len(labels))
	for _, label := range labels {
		labelSet[strings.ToLower(label)] = struct{}{}
	}

	filtered := make([]models.Ingredient, 0)
	for _, ingredient := range repository.ingredients {
		_, matchedByID := idSet[ingredient.ID]
		_, matchedByLabel := labelSet[strings.ToLower(ingredient.Label)]
		if matchedByID || matchedByLabel {
			filtered = append(filtered, ingredient)
		}
	}
	if limit > 0 && limit < len(filtered) {
		filtered = filtered[:limit]
	}
	return filtered, nil
}

func (repository *inMemoryNutritionCatalogRepository) SearchAndFilterRecipes(
	_ context.Context,
	userID string,
	filter repositories.RecipeSearchFilter,
) ([]models.Recipe, int64, error) {
	filtered := make([]models.Recipe, 0)
	for _, recipe := range repository.recipes {
		if !recipeVisibleToUser(recipe, userID) {
			continue
		}
		if filter.Meal != "" && !strings.EqualFold(recipe.Meal, filter.Meal) {
			continue
		}
		if filter.Cuisine != "" && !strings.EqualFold(recipe.Cuisine, filter.Cuisine) {
			continue
		}
		if filter.Query != "" && !recipeMatchesQuery(recipe, filter.Query) {
			continue
		}
		if filter.Ingredient != "" && !recipeMatchesIngredient(recipe, filter.Ingredient) {
			continue
		}
		if !containsAllTags(recipe.DietaryTags, filter.DietaryTags) {
			continue
		}
		if recipeExcludedByAnyRestrictionTerm(recipe, filter.ExcludedAllergens) {
			continue
		}
		if filter.MinCalories != nil && recipe.Nutrition.Calories < *filter.MinCalories {
			continue
		}
		if filter.MaxCalories != nil && recipe.Nutrition.Calories > *filter.MaxCalories {
			continue
		}
		if filter.MaxTimeMinutes != nil && recipe.TimeMinutes > *filter.MaxTimeMinutes {
			continue
		}
		filtered = append(filtered, recipe)
	}

	total := int64(len(filtered))
	page := filter.Page
	if page < 1 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 50 {
		pageSize = 50
	}
	startIndex := (page - 1) * pageSize
	if startIndex >= len(filtered) {
		return []models.Recipe{}, total, nil
	}
	endIndex := startIndex + pageSize
	if endIndex > len(filtered) {
		endIndex = len(filtered)
	}
	return filtered[startIndex:endIndex], total, nil
}

func (repository *inMemoryNutritionCatalogRepository) FindRecipeByIDForUser(
	_ context.Context,
	id string,
	userID string,
) (*models.Recipe, error) {
	for index := range repository.recipes {
		if repository.recipes[index].ID != id {
			continue
		}
		if recipeVisibleToUser(repository.recipes[index], userID) {
			recipe := repository.recipes[index]
			return &recipe, nil
		}
		return nil, nil
	}
	return nil, nil
}

func (repository *inMemoryNutritionCatalogRepository) CreateRecipeForUser(
	_ context.Context,
	recipe *models.Recipe,
) (*models.Recipe, error) {
	if recipe == nil {
		return nil, errors.New("recipe must not be nil")
	}
	if recipe.OwnerUserID == nil || strings.TrimSpace(*recipe.OwnerUserID) == "" {
		return nil, errors.New("recipe owner user ID must not be empty")
	}
	repository.recipes = append(repository.recipes, *recipe)
	return recipe, nil
}

func (repository *inMemoryNutritionCatalogRepository) UpdateRecipeEmbeddingByID(
	_ context.Context,
	id string,
	embedding pgvector.Vector,
) error {
	for index := range repository.recipes {
		if repository.recipes[index].ID != id {
			continue
		}
		vectorCopy := embedding
		repository.recipes[index].Embedding = &vectorCopy
		return nil
	}
	return nil
}

// allIngredientsNutritionCatalogRepository layers the optional ListAllIngredients capability on top of the
// in-memory catalog fake to exercise the full-catalog AI recipe generation path.
type allIngredientsNutritionCatalogRepository struct {
	*inMemoryNutritionCatalogRepository
	listCallCount int
	listError     error
}

func (repository *allIngredientsNutritionCatalogRepository) ListAllIngredients(_ context.Context) ([]models.Ingredient, error) {
	repository.listCallCount++
	if repository.listError != nil {
		return nil, repository.listError
	}
	return repository.ingredients, nil
}

// recipeVisibleToUser reports whether recipe is a shared catalog recipe or owned by userID.
func recipeVisibleToUser(recipe models.Recipe, userID string) bool {
	return recipe.OwnerUserID == nil || *recipe.OwnerUserID == userID
}

// recipeMatchesQuery reports whether query matches title, cuisine, or any ingredient name (case-insensitive).
func recipeMatchesQuery(recipe models.Recipe, query string) bool {
	lowerQuery := strings.ToLower(query)
	if strings.Contains(strings.ToLower(recipe.Title), lowerQuery) ||
		strings.Contains(strings.ToLower(recipe.Cuisine), lowerQuery) {
		return true
	}
	return recipeMatchesIngredient(recipe, query)
}

// recipeMatchesIngredient reports whether any recipe ingredient name contains query (case-insensitive).
func recipeMatchesIngredient(recipe models.Recipe, query string) bool {
	lowerQuery := strings.ToLower(query)
	for _, ingredient := range recipe.Ingredients {
		if strings.Contains(strings.ToLower(ingredient.Name), lowerQuery) {
			return true
		}
	}
	return false
}

// containsAllTags reports whether all requested tags are present (case-insensitive).
func containsAllTags(recipeTags []string, requestedTags []string) bool {
	for _, requested := range requestedTags {
		found := false
		for _, tag := range recipeTags {
			if strings.EqualFold(tag, requested) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// recipeOverlapsAnySlug reports whether any recipe allergen matches an excluded slug (case-insensitive).
func recipeOverlapsAnySlug(recipeAllergens []string, excludedSlugs []string) bool {
	for _, excluded := range excludedSlugs {
		for _, allergen := range recipeAllergens {
			if strings.EqualFold(allergen, excluded) {
				return true
			}
		}
	}
	return false
}

// recipeExcludedByAnyRestrictionTerm mirrors the repository SQL exclusion semantics: canonical allergy
// slugs match recipe.Allergens, while custom terms and disliked ingredients match title or ingredient names.
func recipeExcludedByAnyRestrictionTerm(recipe models.Recipe, excludedTerms []string) bool {
	for _, rawTerm := range excludedTerms {
		normalizedTerm := strings.ToLower(strings.TrimSpace(rawTerm))
		if normalizedTerm == "" {
			continue
		}
		if models.IsCanonicalAllergySlug(normalizedTerm) {
			if recipeOverlapsAnySlug(recipe.Allergens, []string{normalizedTerm}) {
				return true
			}
			continue
		}
		if strings.Contains(strings.ToLower(recipe.Title), normalizedTerm) {
			return true
		}
		for _, ingredient := range recipe.Ingredients {
			if strings.Contains(strings.ToLower(ingredient.Name), normalizedTerm) {
				return true
			}
		}
	}
	return false
}

// mockRecipeAIClient captures RecipeAIClient calls and returns configured responses.
type mockRecipeAIClient struct {
	calculateResponse  *nutrition.CalculateNutritionResponse
	calculateError     error
	calculateRequests  []*nutrition.CalculateNutritionRequest
	generateResponse   *nutrition.GenerateRecipeResponse
	generateError      error
	generateRequests   []*nutrition.GenerateRecipeRequest
	substituteResponse *nutrition.SubstituteIngredientResponse
	substituteError    error
	substituteRequests []*nutrition.SubstituteIngredientRequest
}

func (mockClient *mockRecipeAIClient) CalculateNutrition(
	_ context.Context,
	payload *nutrition.CalculateNutritionRequest,
) (*nutrition.CalculateNutritionResponse, error) {
	mockClient.calculateRequests = append(mockClient.calculateRequests, payload)
	if mockClient.calculateError != nil {
		return nil, mockClient.calculateError
	}
	if mockClient.calculateResponse != nil {
		return mockClient.calculateResponse, nil
	}
	return &nutrition.CalculateNutritionResponse{
		Servings:   payload.Servings,
		PerServing: nutrition.NutritionValues{Calories: 100, Carbs: 10, Protein: 5, Fats: 3},
		Total:      nutrition.NutritionValues{Calories: 200, Carbs: 20, Protein: 10, Fats: 6},
	}, nil
}

func (mockClient *mockRecipeAIClient) GenerateCustomRecipe(
	_ context.Context,
	payload *nutrition.GenerateRecipeRequest,
) (*nutrition.GenerateRecipeResponse, error) {
	mockClient.generateRequests = append(mockClient.generateRequests, payload)
	if mockClient.generateError != nil {
		return nil, mockClient.generateError
	}
	if mockClient.generateResponse != nil {
		return mockClient.generateResponse, nil
	}
	return &nutrition.GenerateRecipeResponse{
		Recipe: nutrition.GeneratedRecipe{
			Title: "Generated Bowl", Meal: "dinner", Cuisine: "Mediterranean", Servings: 2,
			Ingredients: []nutrition.GeneratedRecipeIngredient{{Name: "quinoa", Quantity: 180, Unit: "gram"}},
			Nutrition:   nutrition.NutritionValues{Calories: 400, Carbs: 40, Protein: 20, Fats: 10},
		},
		Variations: []nutrition.GeneratedRecipe{},
		ModelUsed:  "mock-model",
	}, nil
}

func (mockClient *mockRecipeAIClient) SubstituteRecipeIngredient(
	_ context.Context,
	payload *nutrition.SubstituteIngredientRequest,
) (*nutrition.SubstituteIngredientResponse, error) {
	mockClient.substituteRequests = append(mockClient.substituteRequests, payload)
	if mockClient.substituteError != nil {
		return nil, mockClient.substituteError
	}
	if mockClient.substituteResponse != nil {
		return mockClient.substituteResponse, nil
	}
	return &nutrition.SubstituteIngredientResponse{
		TargetIngredient:  payload.TargetIngredientName,
		OriginalNutrition: nutrition.NutritionValues{Calories: 100},
		Substitutes:       []nutrition.IngredientSubstitute{},
		ModelUsed:         "mock-model",
	}, nil
}

// mockNutritionEmbeddingClient simulates the py-ai embedding client, returning one distinct vector per
// non-blank input text and recording every requested text batch.
type mockNutritionEmbeddingClient struct {
	shouldFail     bool
	requestedTexts [][]string
}

func (mockClient *mockNutritionEmbeddingClient) EmbedTexts(_ context.Context, texts []string) ([]pgvector.Vector, error) {
	mockClient.requestedTexts = append(mockClient.requestedTexts, append([]string(nil), texts...))
	if mockClient.shouldFail {
		return nil, errors.New("embedding service unavailable")
	}
	trimmedTexts := make([]string, 0, len(texts))
	for _, text := range texts {
		if trimmed := strings.TrimSpace(text); trimmed != "" {
			trimmedTexts = append(trimmedTexts, trimmed)
		}
	}
	if len(trimmedTexts) == 0 {
		return nil, errors.New("at least one non-empty text is required for embedding")
	}
	vectors := make([]pgvector.Vector, 0, len(trimmedTexts))
	for index := range trimmedTexts {
		values := make([]float32, models.NutritionEmbeddingDimensionCount)
		values[0] = float32(index + 1)
		vectors = append(vectors, pgvector.NewVector(values))
	}
	return vectors, nil
}

// createRecipeHandlerTestHarness builds a NutritionRecipeHandler with in-memory dependencies and a signed access token.
func createRecipeHandlerTestHarness(
	testingInstance *testing.T,
) (
	*NutritionRecipeHandler,
	*inMemoryNutritionCatalogRepository,
	*inMemoryHealthProfileRepository,
	*inMemoryNutritionPreferenceRepository,
	*mockRecipeAIClient,
	string,
	string,
) {
	testingInstance.Helper()

	jwtSecret := "test-recipe-handler-jwt-secret"
	userID := "550e8400-e29b-41d4-a716-446655440001"
	sessionID := "session-recipe-1"

	catalogRepository := newInMemoryNutritionCatalogRepository()
	healthRepository := newInMemoryHealthProfileRepository()
	nutritionRepository := newInMemoryNutritionPreferenceRepository()
	recipeAIClient := &mockRecipeAIClient{}
	sessionRepository := &mockUserSessionRepository{
		activeSessionByID: &models.Session{
			ID:        sessionID,
			UserID:    userID,
			Revoked:   false,
			ExpiresAt: time.Now().UTC().Add(time.Hour),
		},
	}

	handler, initError := NewNutritionRecipeHandler(
		catalogRepository,
		healthRepository,
		nutritionRepository,
		sessionRepository,
		jwtSecret,
		recipeAIClient,
	)
	if initError != nil {
		testingInstance.Fatalf("expected NewNutritionRecipeHandler to succeed, got: %v", initError)
	}
	handler.SetEmbeddingClient(&mockNutritionEmbeddingClient{})

	accessToken, tokenError := auth.GenerateSignedAccessToken(userID, sessionID, jwtSecret, 15*time.Minute)
	if tokenError != nil {
		testingInstance.Fatalf("failed to generate signed access token: %v", tokenError)
	}

	return handler, catalogRepository, healthRepository, nutritionRepository, recipeAIClient, userID, accessToken
}

// seedCatalogRecipes populates the catalog repository with shared and private recipes.
func seedCatalogRecipes(repository *inMemoryNutritionCatalogRepository, privateOwner *string) {
	repository.recipes = []models.Recipe{
		{
			ID: "rec-shared-dinner", Title: "Shared Dinner", Meal: "dinner", Cuisine: "Italian",
			Servings: 2, DietaryTags: []string{"vegetarian"}, Allergens: []string{},
			Nutrition: models.NutritionFacts{Calories: 300},
			Ingredients: []models.RecipeIngredient{
				{ID: "ing-0010", Name: "quinoa", Quantity: 180},
			},
		},
		{
			ID: "rec-shared-breakfast", Title: "Peanut Oatmeal", Meal: "breakfast", Cuisine: "American",
			Servings: 1, Allergens: []string{"peanuts"},
			Nutrition: models.NutritionFacts{Calories: 250},
		},
		{
			ID: "rec-private", Title: "Private Recipe", Meal: "dinner", Cuisine: "French",
			Servings: 2, OwnerUserID: privateOwner,
			Nutrition: models.NutritionFacts{Calories: 500},
		},
	}
}

func TestNutritionRecipeEndpointsRejectUnauthenticatedRequestsWith401(testingInstance *testing.T) {
	handler, _, _, _, _, _, _ := createRecipeHandlerTestHarness(testingInstance)

	testCases := []struct {
		name       string
		method     string
		targetPath string
		handlerFn  http.HandlerFunc
	}{
		{name: "GET ingredients", method: http.MethodGet, targetPath: "/api/nutrition/ingredients", handlerFn: handler.HandleSearchIngredients},
		{name: "GET recipes", method: http.MethodGet, targetPath: "/api/nutrition/recipes", handlerFn: handler.HandleSearchRecipes},
		{name: "GET recipe by id", method: http.MethodGet, targetPath: "/api/nutrition/recipes/rec-0001", handlerFn: handler.HandleGetRecipeByID},
		{name: "POST create recipe", method: http.MethodPost, targetPath: "/api/nutrition/recipes", handlerFn: handler.HandleCreateCustomRecipe},
		{name: "POST generate", method: http.MethodPost, targetPath: "/api/nutrition/recipes/generate", handlerFn: handler.HandleGenerateCustomRecipe},
		{name: "POST substitute", method: http.MethodPost, targetPath: "/api/nutrition/recipes/rec-0001/substitute", handlerFn: handler.HandleSubstituteRecipeIngredient},
		{name: "POST adjust portions", method: http.MethodPost, targetPath: "/api/nutrition/recipes/rec-0001/adjust-portions", handlerFn: handler.HandleAdjustRecipePortions},
	}

	for _, testCase := range testCases {
		testingInstance.Run(testCase.name, func(subTest *testing.T) {
			request := httptest.NewRequest(testCase.method, testCase.targetPath, nil)
			recorder := httptest.NewRecorder()
			testCase.handlerFn(recorder, request)

			if recorder.Code != http.StatusUnauthorized {
				subTest.Fatalf("expected 401 Unauthorized, got %d (%s)", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestGetRecipeByIDReturns404ForOtherUsersPrivateRecipe(testingInstance *testing.T) {
	handler, catalogRepository, _, _, _, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)

	otherUserID := "99999999-9999-9999-9999-999999999999"
	seedCatalogRecipes(catalogRepository, &otherUserID)

	// Shared recipe is readable.
	request := httptest.NewRequest(http.MethodGet, "/api/nutrition/recipes/rec-shared-dinner", nil)
	request.SetPathValue("id", "rec-shared-dinner")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGetRecipeByID(recorder, request)
	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 for shared recipe, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	// Another user's private recipe is hidden (404).
	privateRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/recipes/rec-private", nil)
	privateRequest.SetPathValue("id", "rec-private")
	privateRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	privateRecorder := httptest.NewRecorder()
	handler.HandleGetRecipeByID(privateRecorder, privateRequest)
	if privateRecorder.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 for another user's private recipe, got %d (%s)", privateRecorder.Code, privateRecorder.Body.String())
	}

	// Missing recipe is 404.
	missingRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/recipes/rec-nope", nil)
	missingRequest.SetPathValue("id", "rec-nope")
	missingRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	missingRecorder := httptest.NewRecorder()
	handler.HandleGetRecipeByID(missingRecorder, missingRequest)
	if missingRecorder.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 for missing recipe, got %d (%s)", missingRecorder.Code, missingRecorder.Body.String())
	}

	_ = userID
}

func TestSearchRecipesValidatesNumericBounds(testingInstance *testing.T) {
	handler, catalogRepository, _, _, _, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)
	seedCatalogRecipes(catalogRepository, &userID)

	invalidQueries := []string{
		"/api/nutrition/recipes?maxCalories=-5",
		"/api/nutrition/recipes?minCalories=400&maxCalories=100",
		"/api/nutrition/recipes?maxProtein=abc",
	}

	for _, query := range invalidQueries {
		request := httptest.NewRequest(http.MethodGet, query, nil)
		request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		recorder := httptest.NewRecorder()
		handler.HandleSearchRecipes(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			testingInstance.Errorf("expected 400 for query %q, got %d (%s)", query, recorder.Code, recorder.Body.String())
		}
	}
}

func TestSearchRecipesFiltersByMealAndExcludesAllergens(testingInstance *testing.T) {
	handler, catalogRepository, _, _, _, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)
	otherUserID := "99999999-9999-9999-9999-999999999999"
	seedCatalogRecipes(catalogRepository, &otherUserID)
	_ = userID

	request := httptest.NewRequest(http.MethodGet, "/api/nutrition/recipes?meal=dinner&excludeAllergens=peanuts", nil)
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleSearchRecipes(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	var response RecipeSearchResponsePayload
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode search response: %v", decodeError)
	}
	if len(response.Items) != 1 || response.Items[0].ID != "rec-shared-dinner" {
		testingInstance.Errorf("expected only the shared dinner recipe, got %+v", response.Items)
	}
}

func TestSearchRecipesAppliesSavedProfileAllergiesAndDislikedIngredients(testingInstance *testing.T) {
	handler, catalogRepository, _, nutritionRepository, _, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)
	otherUserID := "99999999-9999-9999-9999-999999999999"
	seedCatalogRecipes(catalogRepository, &otherUserID)
	catalogRepository.recipes = append(catalogRepository.recipes,
		models.Recipe{
			ID: "rec-shared-tomato-soup", Title: "Tomato Soup", Meal: "lunch", Cuisine: "Italian",
			Servings: 2, Allergens: []string{},
			Ingredients: []models.RecipeIngredient{{Name: "tomato", Quantity: 200}},
			Nutrition:   models.NutritionFacts{Calories: 180},
		},
		models.Recipe{
			ID: "rec-shared-mushroom-risotto", Title: "Mushroom Risotto", Meal: "dinner", Cuisine: "Italian",
			Servings: 2, Allergens: []string{},
			Ingredients: []models.RecipeIngredient{{Name: "mushrooms", Quantity: 150}},
			Nutrition:   models.NutritionFacts{Calories: 420},
		},
	)
	nutritionRepository.rawPersistedByUserID[userID] = models.NutritionPreference{
		UserID:                  userID,
		AllergiesJSON:           `["peanuts","tomato"]`,
		DislikedIngredientsJSON: `["mushrooms"]`,
	}

	// applyProfileRestrictions=true excludes canonical allergies, custom allergies, and disliked ingredients.
	appliedRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/recipes?applyProfileRestrictions=true", nil)
	appliedRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	appliedRecorder := httptest.NewRecorder()
	handler.HandleSearchRecipes(appliedRecorder, appliedRequest)

	if appliedRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", appliedRecorder.Code, appliedRecorder.Body.String())
	}
	var appliedResponse RecipeSearchResponsePayload
	if decodeError := json.Unmarshal(appliedRecorder.Body.Bytes(), &appliedResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode search response: %v", decodeError)
	}
	if len(appliedResponse.Items) != 1 || appliedResponse.Items[0].ID != "rec-shared-dinner" {
		testingInstance.Errorf("expected only rec-shared-dinner after profile exclusions, got %+v", appliedResponse.Items)
	}
	expectedExclusions := []string{"peanuts", "tomato", "mushrooms"}
	if len(appliedResponse.AppliedProfileExclusions) != len(expectedExclusions) {
		testingInstance.Fatalf("expected applied exclusions %v, got %v", expectedExclusions, appliedResponse.AppliedProfileExclusions)
	}
	for index, expectedTerm := range expectedExclusions {
		if appliedResponse.AppliedProfileExclusions[index] != expectedTerm {
			testingInstance.Errorf("expected applied exclusions %v, got %v", expectedExclusions, appliedResponse.AppliedProfileExclusions)
			break
		}
	}

	// applyProfileRestrictions=false leaves the catalog unfiltered and reports no profile exclusions.
	unfilteredRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/recipes?applyProfileRestrictions=false", nil)
	unfilteredRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	unfilteredRecorder := httptest.NewRecorder()
	handler.HandleSearchRecipes(unfilteredRecorder, unfilteredRequest)

	if unfilteredRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", unfilteredRecorder.Code, unfilteredRecorder.Body.String())
	}
	var unfilteredResponse RecipeSearchResponsePayload
	if decodeError := json.Unmarshal(unfilteredRecorder.Body.Bytes(), &unfilteredResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode search response: %v", decodeError)
	}
	if len(unfilteredResponse.Items) != 4 {
		testingInstance.Errorf("expected all 4 visible recipes when applyProfileRestrictions=false, got %+v", unfilteredResponse.Items)
	}
	if len(unfilteredResponse.AppliedProfileExclusions) != 0 {
		testingInstance.Errorf("expected no applied profile exclusions when disabled, got %v", unfilteredResponse.AppliedProfileExclusions)
	}
}

func TestSearchRecipesFallsBackToHealthProfileRestrictionsWhenNutritionPreferenceIsNil(testingInstance *testing.T) {
	handler, catalogRepository, healthRepository, _, _, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)
	otherUserID := "99999999-9999-9999-9999-999999999999"
	seedCatalogRecipes(catalogRepository, &otherUserID)
	catalogRepository.recipes = append(catalogRepository.recipes, models.Recipe{
		ID: "rec-shared-yogurt-bowl", Title: "Greek Yogurt Bowl", Meal: "breakfast", Cuisine: "Mediterranean",
		Servings: 1, Allergens: []string{"milk-dairy"},
		Nutrition: models.NutritionFacts{Calories: 220},
	})
	healthRepository.profilesByUserID[userID] = &models.HealthProfile{
		UserID:                  userID,
		DietaryPreferencesJSON:  `["vegetarian"]`,
		DietaryRestrictionsJSON: `["peanuts","milk"]`,
	}

	appliedRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/recipes?applyProfileRestrictions=true", nil)
	appliedRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	appliedRecorder := httptest.NewRecorder()
	handler.HandleSearchRecipes(appliedRecorder, appliedRequest)

	if appliedRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", appliedRecorder.Code, appliedRecorder.Body.String())
	}
	var appliedResponse RecipeSearchResponsePayload
	if decodeError := json.Unmarshal(appliedRecorder.Body.Bytes(), &appliedResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode search response: %v", decodeError)
	}
	if len(appliedResponse.Items) != 1 || appliedResponse.Items[0].ID != "rec-shared-dinner" {
		testingInstance.Errorf("expected only rec-shared-dinner from HealthProfile fallback, got %+v", appliedResponse.Items)
	}
	expectedExclusions := []string{"peanuts", "milk-dairy"}
	if len(appliedResponse.AppliedProfileExclusions) != len(expectedExclusions) {
		testingInstance.Fatalf("expected fallback exclusions %v, got %v", expectedExclusions, appliedResponse.AppliedProfileExclusions)
	}
	for index, expectedTerm := range expectedExclusions {
		if appliedResponse.AppliedProfileExclusions[index] != expectedTerm {
			testingInstance.Errorf("expected fallback exclusions %v, got %v", expectedExclusions, appliedResponse.AppliedProfileExclusions)
			break
		}
	}

	unfilteredRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/recipes?applyProfileRestrictions=false", nil)
	unfilteredRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	unfilteredRecorder := httptest.NewRecorder()
	handler.HandleSearchRecipes(unfilteredRecorder, unfilteredRequest)

	if unfilteredRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", unfilteredRecorder.Code, unfilteredRecorder.Body.String())
	}
	var unfilteredResponse RecipeSearchResponsePayload
	if decodeError := json.Unmarshal(unfilteredRecorder.Body.Bytes(), &unfilteredResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode search response: %v", decodeError)
	}
	if len(unfilteredResponse.Items) != 3 {
		testingInstance.Errorf("expected all 3 visible recipes when fallback restrictions are disabled, got %+v", unfilteredResponse.Items)
	}
	if len(unfilteredResponse.AppliedProfileExclusions) != 0 {
		testingInstance.Errorf("expected no applied profile exclusions when disabled, got %v", unfilteredResponse.AppliedProfileExclusions)
	}
}

func TestCreateCustomRecipeRejectsInvalidUnitsAndMissingFields(testingInstance *testing.T) {
	handler, _, _, _, _, _, accessToken := createRecipeHandlerTestHarness(testingInstance)

	invalidBodies := []string{
		`{"meal":"dinner","title":"","cuisine":"Italian","servings":2,"ingredients":[{"name":"rice","quantity":100,"unit":"gram"}],"time":30,"difficulty_level":"easy"}`,
		`{"meal":"dinner","title":"Bowl","cuisine":"Italian","servings":2,"ingredients":[{"name":"rice","quantity":100,"unit":"cup"}],"time":30,"difficulty_level":"easy"}`,
		`{"meal":"brunch","title":"Bowl","cuisine":"Italian","servings":2,"ingredients":[{"name":"rice","quantity":100,"unit":"gram"}],"time":30,"difficulty_level":"easy"}`,
		`{"meal":"dinner","title":"Bowl","cuisine":"Italian","servings":0,"ingredients":[{"name":"rice","quantity":100,"unit":"gram"}],"time":30,"difficulty_level":"easy"}`,
		`{"meal":"dinner","title":"Bowl","cuisine":"Italian","servings":2,"ingredients":[],"time":30,"difficulty_level":"easy"}`,
	}

	for _, body := range invalidBodies {
		request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes", bytes.NewReader([]byte(body)))
		request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		recorder := httptest.NewRecorder()
		handler.HandleCreateCustomRecipe(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			testingInstance.Errorf("expected 400 for body %q, got %d (%s)", body, recorder.Code, recorder.Body.String())
		}
	}
}

func TestCreateCustomRecipeInvokesCalculateNutritionAndSavesUserOwnedRecipe(testingInstance *testing.T) {
	handler, catalogRepository, _, _, recipeAIClient, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)
	recipeAIClient.calculateResponse = &nutrition.CalculateNutritionResponse{
		Servings:   2,
		PerServing: nutrition.NutritionValues{Calories: 425, Carbs: 48.3, Protein: 15.2, Fats: 18.4},
		Total:      nutrition.NutritionValues{Calories: 850, Carbs: 96.6, Protein: 30.4, Fats: 36.8},
		Allergens:  []string{},
	}

	body := `{"meal":"dinner","title":"Custom Bowl","cuisine":"Italian","servings":2,"ingredients":[{"name":"quinoa","quantity":180,"unit":"gram"}],"time":30,"difficulty_level":"easy","dietary_tags":["vegetarian"]}`
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes", bytes.NewReader([]byte(body)))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleCreateCustomRecipe(recorder, request)

	if recorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	if len(recipeAIClient.calculateRequests) != 1 {
		testingInstance.Fatalf("expected exactly one CalculateNutrition call, got %d", len(recipeAIClient.calculateRequests))
	}

	var savedRecipe models.Recipe
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &savedRecipe); decodeError != nil {
		testingInstance.Fatalf("failed to decode saved recipe: %v", decodeError)
	}
	if savedRecipe.Source != "user-custom" {
		testingInstance.Errorf("expected source user-custom, got %q", savedRecipe.Source)
	}
	if savedRecipe.OwnerUserID == nil || *savedRecipe.OwnerUserID != userID {
		testingInstance.Errorf("expected owner user ID %q, got %v", userID, savedRecipe.OwnerUserID)
	}
	if savedRecipe.ImagePath != "/images/recipes/dinner.svg" {
		testingInstance.Errorf("expected dinner svg image path, got %q", savedRecipe.ImagePath)
	}
	if savedRecipe.Nutrition.Calories != 425 {
		testingInstance.Errorf("expected per-serving calories 425, got %f", savedRecipe.Nutrition.Calories)
	}
	if len(catalogRepository.recipes) != 1 {
		testingInstance.Errorf("expected catalog to contain 1 saved recipe, got %d", len(catalogRepository.recipes))
	}
}

func TestCreateCustomRecipePersistsMicronutrientsAndEnhancedNutrition(testingInstance *testing.T) {
	handler, catalogRepository, _, _, recipeAIClient, _, accessToken := createRecipeHandlerTestHarness(testingInstance)
	catalogRepository.ingredients = []models.Ingredient{
		{ID: "ing-spinach", Label: "spinach", Category: "produce", Unit: "gram", Quantity: 100},
		{ID: "ing-chicken", Label: "chicken breast", Category: "meat-seafood", Unit: "gram", Quantity: 100},
	}
	perServingMicronutrients := map[string]float64{
		"vitamin_d_mcg":   5,
		"vitamin_b12_mcg": 2,
		"vitamin_c_mg":    45,
		"iron_mg":         4,
		"calcium_mg":      120,
		"magnesium_mg":    60,
		"potassium_mg":    700,
		"sodium_mg":       300,
		"fiber_g":         8,
	}
	recipeAIClient.calculateResponse = &nutrition.CalculateNutritionResponse{
		Servings:                 2,
		PerServing:               nutrition.NutritionValues{Calories: 420, Carbs: 40, Protein: 35, Fats: 12},
		PerServingMicronutrients: perServingMicronutrients,
		Allergens:                []string{},
	}

	body := `{"meal":"dinner","title":"Spinach Chicken Bowl","cuisine":"Mediterranean","servings":2,"ingredients":[{"name":"spinach","quantity":100,"unit":"gram"},{"name":"chicken breast","quantity":150,"unit":"gram"}],"time":25,"difficulty_level":"easy"}`
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes", bytes.NewReader([]byte(body)))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleCreateCustomRecipe(recorder, request)
	if recorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	var savedRecipe models.Recipe
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &savedRecipe); decodeError != nil {
		testingInstance.Fatalf("failed to decode saved recipe: %v", decodeError)
	}
	expectedMicronutrients := micronutrientsModelFromMap(perServingMicronutrients)
	if savedRecipe.Micronutrients != expectedMicronutrients {
		testingInstance.Errorf("expected persisted micronutrients %+v, got %+v", expectedMicronutrients, savedRecipe.Micronutrients)
	}

	enhanced := savedRecipe.EnhancedNutrition
	if enhanced.GlycemicIndex <= 0 || enhanced.GlycemicIndex > 100 {
		testingInstance.Errorf("expected populated glycemic index in (0,100], got %d", enhanced.GlycemicIndex)
	}
	if enhanced.NutrientDensityScore <= 0 || enhanced.NutrientDensityScore > 10 {
		testingInstance.Errorf("expected populated nutrient density score in (0,10], got %v", enhanced.NutrientDensityScore)
	}
	if enhanced.SatietyIndex <= 0 || enhanced.SatietyIndex > 100 {
		testingInstance.Errorf("expected populated satiety index in (0,100], got %d", enhanced.SatietyIndex)
	}
	if strings.TrimSpace(enhanced.ProcessingLevel) == "" {
		testingInstance.Error("expected populated processing level")
	}
	if strings.TrimSpace(enhanced.AntioxidantProfile.Polyphenols) == "" ||
		strings.TrimSpace(enhanced.AntioxidantProfile.Flavonoids) == "" ||
		strings.TrimSpace(enhanced.AntioxidantProfile.Carotenoids) == "" {
		testingInstance.Errorf("expected populated antioxidant profile, got %+v", enhanced.AntioxidantProfile)
	}
	if strings.TrimSpace(enhanced.EnvironmentalImpact.CarbonFootprint) == "" ||
		strings.TrimSpace(enhanced.EnvironmentalImpact.WaterUsage) == "" {
		testingInstance.Errorf("expected populated environmental impact, got %+v", enhanced.EnvironmentalImpact)
	}
	if len(catalogRepository.recipes) != 1 ||
		catalogRepository.recipes[0].Micronutrients != expectedMicronutrients ||
		catalogRepository.recipes[0].EnhancedNutrition != enhanced {
		testingInstance.Errorf("expected persisted catalog recipe to include micronutrients and enhanced nutrition, got %+v", catalogRepository.recipes)
	}
}

func TestAdjustRecipePortionsScalesQuantitiesAndCallsCalculate(testingInstance *testing.T) {
	handler, catalogRepository, _, _, recipeAIClient, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)

	ownerUserID := userID
	catalogRepository.recipes = []models.Recipe{
		{
			ID: "rec-0001", Title: "Quinoa Bowl", Meal: "lunch", Servings: 2, OwnerUserID: &ownerUserID,
			Ingredients: []models.RecipeIngredient{
				{ID: "ing-0010", Name: "quinoa", Quantity: 180},
				{ID: "ing-0003", Name: "carrot", Quantity: 100},
			},
		},
	}

	recipeAIClient.calculateResponse = &nutrition.CalculateNutritionResponse{
		Servings:   4,
		PerServing: nutrition.NutritionValues{Calories: 425, Carbs: 48.3, Protein: 15.2, Fats: 18.4},
		Total:      nutrition.NutritionValues{Calories: 1700, Carbs: 193.2, Protein: 60.8, Fats: 73.6},
	}

	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes/rec-0001/adjust-portions", bytes.NewReader([]byte(`{"servings":4}`)))
	request.SetPathValue("id", "rec-0001")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleAdjustRecipePortions(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	var response AdjustRecipePortionsResponsePayload
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode adjust response: %v", decodeError)
	}

	if response.OriginalServings != 2 || response.Servings != 4 || response.ScaleFactor != 2.0 {
		testingInstance.Errorf("unexpected scale metadata: %+v", response)
	}
	if len(response.Ingredients) != 2 || response.Ingredients[0].Quantity != 360 || response.Ingredients[1].Quantity != 200 {
		testingInstance.Errorf("expected scaled quantities 360 and 200, got %+v", response.Ingredients)
	}
	if response.PerServing.Calories != 425 || response.Total.Calories != 1700 {
		testingInstance.Errorf("unexpected nutrition response: %+v", response)
	}
	if len(recipeAIClient.calculateRequests) != 1 {
		testingInstance.Fatalf("expected one CalculateNutrition call, got %d", len(recipeAIClient.calculateRequests))
	}
	if recipeAIClient.calculateRequests[0].Servings != 4 {
		testingInstance.Errorf("expected calculate request servings 4, got %f", recipeAIClient.calculateRequests[0].Servings)
	}
}

func TestAdjustRecipePortionsRejectsOutOfRangeServings(testingInstance *testing.T) {
	handler, catalogRepository, _, _, _, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)

	ownerUserID := userID
	catalogRepository.recipes = []models.Recipe{
		{ID: "rec-0001", Title: "Bowl", Servings: 2, OwnerUserID: &ownerUserID},
	}

	invalidBodies := []string{`{"servings":0}`, `{"servings":0.4}`, `{"servings":25}`, `{"servings":"NaN"}`}

	for _, body := range invalidBodies {
		request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes/rec-0001/adjust-portions", bytes.NewReader([]byte(body)))
		request.SetPathValue("id", "rec-0001")
		request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		recorder := httptest.NewRecorder()
		handler.HandleAdjustRecipePortions(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			testingInstance.Errorf("expected 400 for body %q, got %d (%s)", body, recorder.Code, recorder.Body.String())
		}
	}
}

func TestGenerateCustomRecipeReturnsRecipeAndOptionallySaves(testingInstance *testing.T) {
	handler, catalogRepository, _, _, recipeAIClient, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)
	seedCatalogRecipes(catalogRepository, &userID)

	body := `{"meal":"dinner","cuisine":"Italian","themePrompt":"high-protein","variationCount":1,"save":true}`
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes/generate", bytes.NewReader([]byte(body)))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGenerateCustomRecipe(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	var response GenerateRecipeResponsePayload
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode generate response: %v", decodeError)
	}
	if response.SavedRecipeID == nil {
		testingInstance.Fatal("expected savedRecipeId when save=true")
	}
	if response.Recipe.Title == "" {
		testingInstance.Errorf("expected generated recipe title, got %+v", response.Recipe)
	}
	if len(recipeAIClient.generateRequests) != 1 {
		testingInstance.Fatalf("expected one GenerateCustomRecipe call, got %d", len(recipeAIClient.generateRequests))
	}
	// Assert PII stripping: anonymous_id must be SHA-256 and not contain the raw user ID.
	capturedPayload := recipeAIClient.generateRequests[0]
	if strings.Contains(capturedPayload.AnonymousID, userID) || strings.Contains(capturedPayload.AnonymousID, "@") {
		testingInstance.Errorf("anonymous_id must not expose raw user ID, got %q", capturedPayload.AnonymousID)
	}
	if len(capturedPayload.AnonymousID) != 64 {
		testingInstance.Errorf("expected 64-character SHA-256 anonymous_id, got %d", len(capturedPayload.AnonymousID))
	}
	// Ensure a saved recipe row was created.
	foundSaved := false
	for _, recipe := range catalogRepository.recipes {
		if recipe.OwnerUserID != nil && *recipe.OwnerUserID == userID && recipe.Source == "ai-generated" {
			foundSaved = true
		}
	}
	if !foundSaved {
		testingInstance.Error("expected a saved ai-generated recipe owned by the user")
	}
}

func TestGenerateCustomRecipeFallsBackToSQLWhenEmbeddingUnavailable(testingInstance *testing.T) {
	handler, catalogRepository, _, _, recipeAIClient, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)
	handler.SetEmbeddingClient(&mockNutritionEmbeddingClient{shouldFail: true})
	seedCatalogRecipes(catalogRepository, &userID)

	body := `{"meal":"dinner","variationCount":0,"save":false}`
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes/generate", bytes.NewReader([]byte(body)))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGenerateCustomRecipe(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK via SQL fallback, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	if len(recipeAIClient.generateRequests) != 1 {
		testingInstance.Fatalf("expected GenerateCustomRecipe to be called after fallback, got %d calls", len(recipeAIClient.generateRequests))
	}
	if len(recipeAIClient.generateRequests[0].RetrievedRecipes) == 0 {
		testingInstance.Error("expected fallback SQL recipes to populate retrieved_recipes")
	}
}

func TestSubstituteRecipeIngredientRejectsBlankTargetAndForwardsAllergies(testingInstance *testing.T) {
	handler, catalogRepository, _, nutritionRepository, recipeAIClient, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)

	ownerUserID := userID
	catalogRepository.recipes = []models.Recipe{
		{
			ID: "rec-0001", Title: "Greek Bowl", Meal: "dinner", Servings: 2, OwnerUserID: &ownerUserID,
			Ingredients: []models.RecipeIngredient{{ID: "ing-0010", Name: "feta cheese", Quantity: 50}},
		},
	}
	nutritionRepository.rawPersistedByUserID[userID] = models.NutritionPreference{
		UserID:        userID,
		AllergiesJSON: `["milk-dairy"]`,
	}

	// Blank target ingredient name -> 400.
	blankRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes/rec-0001/substitute", bytes.NewReader([]byte(`{"targetIngredientName":"","availableIngredients":["tofu"]}`)))
	blankRequest.SetPathValue("id", "rec-0001")
	blankRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	blankRecorder := httptest.NewRecorder()
	handler.HandleSubstituteRecipeIngredient(blankRecorder, blankRequest)
	if blankRecorder.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 for blank target ingredient, got %d (%s)", blankRecorder.Code, blankRecorder.Body.String())
	}

	// Valid substitute forwards allergies.
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes/rec-0001/substitute", bytes.NewReader([]byte(`{"targetIngredientName":"feta cheese","availableIngredients":["tofu","nutritional yeast"]}`)))
	request.SetPathValue("id", "rec-0001")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleSubstituteRecipeIngredient(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	if len(recipeAIClient.substituteRequests) != 1 {
		testingInstance.Fatalf("expected one substitute call, got %d", len(recipeAIClient.substituteRequests))
	}
	captured := recipeAIClient.substituteRequests[0]
	if len(captured.AvailableIngredients) != 2 {
		testingInstance.Errorf("expected 2 available ingredients forwarded, got %v", captured.AvailableIngredients)
	}
	allergyForwarded := false
	for _, allergy := range captured.Allergies {
		if allergy == "milk-dairy" {
			allergyForwarded = true
		}
	}
	if !allergyForwarded {
		testingInstance.Errorf("expected user allergies to be forwarded, got %v", captured.Allergies)
	}
}

func TestSubstituteRecipeIngredientEnrichesCatalogWithPantryAndCategoryMatches(testingInstance *testing.T) {
	handler, catalogRepository, _, nutritionRepository, recipeAIClient, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)

	ownerUserID := userID
	catalogRepository.ingredients = []models.Ingredient{
		{ID: "ing-chicken-breast", Label: "chicken breast", Category: "protein", Unit: "gram", Quantity: 100},
		{ID: "ing-chicken-thigh", Label: "chicken thigh", Category: "protein", Unit: "gram", Quantity: 100},
		{ID: "ing-lamb-shoulder", Label: "lamb shoulder", Category: "protein", Unit: "gram", Quantity: 100},
		{ID: "ing-tofu", Label: "tofu", Category: "protein", Unit: "gram", Quantity: 100},
		{ID: "ing-beef", Label: "beef", Category: "protein", Unit: "gram", Quantity: 100},
		{ID: "ing-broccoli", Label: "broccoli", Category: "produce", Unit: "gram", Quantity: 100},
	}
	catalogRepository.recipes = []models.Recipe{
		{
			ID: "rec-0001", Title: "Lamb Stew", Meal: "dinner", Servings: 2, OwnerUserID: &ownerUserID,
			Ingredients: []models.RecipeIngredient{{ID: "ing-lamb-shoulder", Name: "lamb shoulder", Quantity: 200}},
		},
	}
	nutritionRepository.rawPersistedByUserID[userID] = models.NutritionPreference{
		UserID:                  userID,
		AllergiesJSON:           `["milk-dairy"]`,
		DislikedIngredientsJSON: `["cilantro","mushrooms"]`,
	}

	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes/rec-0001/substitute",
		bytes.NewReader([]byte(`{"targetIngredientName":"lamb shoulder","availableIngredients":["chicken"]}`)))
	request.SetPathValue("id", "rec-0001")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleSubstituteRecipeIngredient(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	if len(recipeAIClient.substituteRequests) != 1 {
		testingInstance.Fatalf("expected one substitute call, got %d", len(recipeAIClient.substituteRequests))
	}

	captured := recipeAIClient.substituteRequests[0]

	// Pantry matches ("chicken" -> "chicken breast", "chicken thigh") and category matches ("tofu", "beef")
	// must appear in candidate ingredients; the non-protein produce ingredient must not.
	candidateSet := make(map[string]struct{}, len(captured.CandidateIngredients))
	for _, candidate := range captured.CandidateIngredients {
		candidateSet[strings.ToLower(candidate)] = struct{}{}
	}
	for _, expectedCandidate := range []string{"chicken breast", "chicken thigh", "tofu", "beef"} {
		if _, present := candidateSet[expectedCandidate]; !present {
			testingInstance.Errorf("expected candidate ingredient %q, got %v", expectedCandidate, captured.CandidateIngredients)
		}
	}
	if _, present := candidateSet["broccoli"]; present {
		testingInstance.Errorf("produce ingredient must not be a candidate for a protein substitution, got %v", captured.CandidateIngredients)
	}

	// The enriched catalog must contain the recipe, pantry, and category ingredients deduplicated by ID.
	seenCatalogIDs := make(map[string]struct{}, len(captured.IngredientCatalog))
	catalogLabelSet := make(map[string]struct{}, len(captured.IngredientCatalog))
	for _, entry := range captured.IngredientCatalog {
		if _, duplicate := seenCatalogIDs[entry.ID]; duplicate {
			testingInstance.Errorf("ingredient catalog must not contain duplicate ID %q", entry.ID)
		}
		seenCatalogIDs[entry.ID] = struct{}{}
		catalogLabelSet[strings.ToLower(entry.Label)] = struct{}{}
	}
	for _, expectedLabel := range []string{"lamb shoulder", "chicken breast", "chicken thigh", "tofu", "beef"} {
		if _, present := catalogLabelSet[expectedLabel]; !present {
			testingInstance.Errorf("expected ingredient catalog to contain %q, got %v", expectedLabel, captured.IngredientCatalog)
		}
	}

	// Saved disliked ingredients must be forwarded to py-ai.
	expectedDisliked := []string{"cilantro", "mushrooms"}
	if len(captured.DislikedIngredients) != len(expectedDisliked) {
		testingInstance.Fatalf("expected disliked ingredients %v, got %v", expectedDisliked, captured.DislikedIngredients)
	}
	for index, disliked := range expectedDisliked {
		if captured.DislikedIngredients[index] != disliked {
			testingInstance.Errorf("expected disliked ingredients %v, got %v", expectedDisliked, captured.DislikedIngredients)
			break
		}
	}
}

func TestSubstituteRecipeIngredientMergesVectorRetrievedIngredients(testingInstance *testing.T) {
	handler, catalogRepository, _, nutritionRepository, recipeAIClient, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)

	embeddingClient := &mockNutritionEmbeddingClient{}
	handler.SetEmbeddingClient(embeddingClient)

	ownerUserID := userID
	catalogRepository.ingredients = []models.Ingredient{
		{ID: "ing-lamb-shoulder", Label: "lamb shoulder", Category: "protein", Unit: "gram", Quantity: 100},
	}
	catalogRepository.searchSimilarIngredientsResults = []models.Ingredient{
		{ID: "ing-tempeh", Label: "tempeh", Category: "protein", Unit: "gram", Quantity: 100},
	}
	catalogRepository.recipes = []models.Recipe{
		{
			ID: "rec-0001", Title: "Lamb Stew", Meal: "dinner", Servings: 2, OwnerUserID: &ownerUserID,
			Ingredients: []models.RecipeIngredient{{ID: "ing-lamb-shoulder", Name: "lamb shoulder", Quantity: 200}},
		},
	}
	nutritionRepository.rawPersistedByUserID[userID] = models.NutritionPreference{
		UserID:        userID,
		AllergiesJSON: `["milk-dairy"]`,
	}

	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes/rec-0001/substitute",
		bytes.NewReader([]byte(`{"targetIngredientName":"lamb shoulder","availableIngredients":["chickpea"]}`)))
	request.SetPathValue("id", "rec-0001")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleSubstituteRecipeIngredient(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	// The target and non-blank pantry terms are embedded together in one batch.
	if len(embeddingClient.requestedTexts) != 1 {
		testingInstance.Fatalf("expected one embedding batch, got %d", len(embeddingClient.requestedTexts))
	}
	requested := embeddingClient.requestedTexts[0]
	if len(requested) != 2 || requested[0] != "lamb shoulder" || requested[1] != "chickpea" {
		testingInstance.Errorf("expected embedded terms [lamb shoulder chickpea], got %v", requested)
	}

	// One vector SearchSimilarIngredients call per embedded term, with user allergies and limit 15.
	if catalogRepository.searchSimilarIngredientsCallCount != 2 {
		testingInstance.Fatalf("expected SearchSimilarIngredients to be called twice, got %d", catalogRepository.searchSimilarIngredientsCallCount)
	}
	for _, excludedAllergens := range catalogRepository.searchSimilarIngredientsExcludedAllergens {
		if len(excludedAllergens) != 1 || excludedAllergens[0] != "milk-dairy" {
			testingInstance.Errorf("expected allergen exclusion [milk-dairy], got %v", excludedAllergens)
		}
	}
	if catalogRepository.searchSimilarIngredientsLimit != 15 {
		testingInstance.Errorf("expected SearchSimilarIngredients limit 15, got %d", catalogRepository.searchSimilarIngredientsLimit)
	}

	if len(recipeAIClient.substituteRequests) != 1 {
		testingInstance.Fatalf("expected one substitute call, got %d", len(recipeAIClient.substituteRequests))
	}
	captured := recipeAIClient.substituteRequests[0]

	candidateFound := false
	for _, candidate := range captured.CandidateIngredients {
		if strings.EqualFold(candidate, "tempeh") {
			candidateFound = true
		}
	}
	if !candidateFound {
		testingInstance.Errorf("expected vector-retrieved ingredient tempeh in candidates, got %v", captured.CandidateIngredients)
	}
	catalogFound := false
	for _, entry := range captured.IngredientCatalog {
		if entry.ID == "ing-tempeh" {
			catalogFound = true
		}
	}
	if !catalogFound {
		testingInstance.Errorf("expected vector-retrieved ingredient tempeh in ingredient catalog, got %v", captured.IngredientCatalog)
	}
}

func TestSearchIngredientsWithSemanticQueryUsesSimilarIngredients(testingInstance *testing.T) {
	handler, catalogRepository, _, nutritionRepository, _, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)

	embeddingClient := &mockNutritionEmbeddingClient{}
	handler.SetEmbeddingClient(embeddingClient)

	catalogRepository.ingredients = []models.Ingredient{
		{ID: "ing-broccoli", Label: "broccoli", Category: "produce", Unit: "gram", Quantity: 100},
	}
	catalogRepository.searchSimilarIngredientsResults = []models.Ingredient{
		{ID: "ing-edamame", Label: "edamame", Category: "legume", Unit: "gram", Quantity: 100},
	}
	nutritionRepository.rawPersistedByUserID[userID] = models.NutritionPreference{
		UserID:        userID,
		AllergiesJSON: `["peanuts"]`,
	}

	request := httptest.NewRequest(http.MethodGet, "/api/nutrition/ingredients?semantic=true&q=high%20protein&limit=5", nil)
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleSearchIngredients(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	var response IngredientSearchResponsePayload
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode ingredient search response: %v", decodeError)
	}
	if len(response.Items) != 1 || response.Items[0].ID != "ing-edamame" {
		testingInstance.Errorf("expected semantic result ing-edamame, got %+v", response.Items)
	}
	if response.Total != 1 || response.Limit != 5 {
		testingInstance.Errorf("expected total 1 and limit 5, got %+v", response)
	}

	if catalogRepository.searchSimilarIngredientsCallCount != 1 {
		testingInstance.Fatalf("expected one SearchSimilarIngredients call, got %d", catalogRepository.searchSimilarIngredientsCallCount)
	}
	if catalogRepository.searchSimilarIngredientsLimit != 5 {
		testingInstance.Errorf("expected SearchSimilarIngredients limit 5, got %d", catalogRepository.searchSimilarIngredientsLimit)
	}
	excludedAllergens := catalogRepository.searchSimilarIngredientsExcludedAllergens[0]
	if len(excludedAllergens) != 1 || excludedAllergens[0] != "peanuts" {
		testingInstance.Errorf("expected excluded allergens [peanuts], got %v", excludedAllergens)
	}
	if len(embeddingClient.requestedTexts) != 1 || len(embeddingClient.requestedTexts[0]) != 1 || embeddingClient.requestedTexts[0][0] != "high protein" {
		testingInstance.Errorf("expected embedded query [high protein], got %v", embeddingClient.requestedTexts)
	}
}

func TestSearchIngredientsWithSemanticQueryFallsBackToSQLWhenEmbeddingUnavailable(testingInstance *testing.T) {
	handler, catalogRepository, _, _, _, _, accessToken := createRecipeHandlerTestHarness(testingInstance)
	handler.SetEmbeddingClient(&mockNutritionEmbeddingClient{shouldFail: true})

	catalogRepository.ingredients = []models.Ingredient{
		{ID: "ing-edamame", Label: "edamame", Category: "legume", Unit: "gram", Quantity: 100},
		{ID: "ing-broccoli", Label: "broccoli", Category: "produce", Unit: "gram", Quantity: 100},
	}

	request := httptest.NewRequest(http.MethodGet, "/api/nutrition/ingredients?semantic=true&q=edamame", nil)
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleSearchIngredients(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK via SQL fallback, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	var response IngredientSearchResponsePayload
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode ingredient search response: %v", decodeError)
	}
	if len(response.Items) != 1 || response.Items[0].ID != "ing-edamame" {
		testingInstance.Errorf("expected SQL fallback result ing-edamame, got %+v", response.Items)
	}
	if catalogRepository.searchSimilarIngredientsCallCount != 0 {
		testingInstance.Errorf("expected SearchSimilarIngredients not to be called when embedding fails, got %d calls", catalogRepository.searchSimilarIngredientsCallCount)
	}
}

func TestNutritionRecipeCreateCustomRecipeFuzzyMatchesCatalogAndAlignsCanonicalUnits(testingInstance *testing.T) {
	handler, catalogRepository, _, _, recipeAIClient, _, accessToken := createRecipeHandlerTestHarness(testingInstance)
	catalogRepository.ingredients = []models.Ingredient{
		{ID: "ing-coconut-milk", Label: "Coconut Milk", Category: "dairy-alternative", Unit: "milliliter", Quantity: 100},
		{ID: "ing-white-rice", Label: "White Rice", Category: "grains", Unit: "gram", Quantity: 100},
	}

	body := `{"meal":"dinner","title":"Coconut Rice","cuisine":"Thai","servings":2,"ingredients":[{"name":"coconut milk","quantity":200,"unit":"gram"},{"name":"rice","quantity":150,"unit":"gram"}],"time":30,"difficulty_level":"easy"}`
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes", bytes.NewReader([]byte(body)))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleCreateCustomRecipe(recorder, request)

	if recorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	if len(recipeAIClient.calculateRequests) != 1 {
		testingInstance.Fatalf("expected one CalculateNutrition call, got %d", len(recipeAIClient.calculateRequests))
	}

	capturedRequest := recipeAIClient.calculateRequests[0]
	if len(capturedRequest.Ingredients) != 2 {
		testingInstance.Fatalf("expected two calculate ingredients, got %+v", capturedRequest.Ingredients)
	}
	firstIngredient := capturedRequest.Ingredients[0]
	if dereferenceOptionalString(firstIngredient.ID) != "ing-coconut-milk" || firstIngredient.Unit != "milliliter" {
		testingInstance.Errorf("expected coconut milk aligned to ing-coconut-milk/milliliter, got %+v", firstIngredient)
	}
	secondIngredient := capturedRequest.Ingredients[1]
	if dereferenceOptionalString(secondIngredient.ID) != "ing-white-rice" || secondIngredient.Name != "White Rice" || secondIngredient.Unit != "gram" {
		testingInstance.Errorf("expected fuzzy rice match aligned to ing-white-rice/White Rice/gram, got %+v", secondIngredient)
	}
	if len(capturedRequest.IngredientCatalog) != 2 {
		testingInstance.Errorf("expected both fuzzy-matched catalog rows, got %+v", capturedRequest.IngredientCatalog)
	}

	var savedRecipe models.Recipe
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &savedRecipe); decodeError != nil {
		testingInstance.Fatalf("failed to decode saved recipe: %v", decodeError)
	}
	if len(savedRecipe.Ingredients) != 2 ||
		savedRecipe.Ingredients[0].ID != "ing-coconut-milk" ||
		savedRecipe.Ingredients[1].ID != "ing-white-rice" ||
		savedRecipe.Ingredients[1].Name != "White Rice" {
		testingInstance.Errorf("expected saved recipe ingredients to use aligned catalog matches, got %+v", savedRecipe.Ingredients)
	}
}

func TestNutritionRecipeGenerateCustomRecipeUsesFullIngredientCatalogWhenSupported(testingInstance *testing.T) {
	handler, catalogRepository, _, _, recipeAIClient, userID, accessToken := createRecipeHandlerTestHarness(testingInstance)
	seedCatalogRecipes(catalogRepository, &userID)
	catalogRepository.ingredients = []models.Ingredient{
		{ID: "ing-quinoa", Label: "quinoa", Unit: "gram", Quantity: 100},
		{ID: "ing-coconut-milk", Label: "coconut milk", Unit: "milliliter", Quantity: 100},
		{ID: "ing-rice", Label: "rice", Unit: "gram", Quantity: 100},
	}
	fullCatalogRepository := &allIngredientsNutritionCatalogRepository{inMemoryNutritionCatalogRepository: catalogRepository}
	handler.nutritionCatalogRepository = fullCatalogRepository

	body := `{"meal":"dinner","cuisine":"Thai","variationCount":0,"save":false}`
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes/generate", bytes.NewReader([]byte(body)))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGenerateCustomRecipe(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	if fullCatalogRepository.listCallCount != 1 {
		testingInstance.Errorf("expected one ListAllIngredients call, got %d", fullCatalogRepository.listCallCount)
	}
	if len(recipeAIClient.generateRequests) != 1 {
		testingInstance.Fatalf("expected one GenerateCustomRecipe call, got %d", len(recipeAIClient.generateRequests))
	}

	catalogIDs := make(map[string]struct{})
	for _, entry := range recipeAIClient.generateRequests[0].IngredientCatalog {
		catalogIDs[entry.ID] = struct{}{}
	}
	for _, expectedID := range []string{"ing-quinoa", "ing-coconut-milk", "ing-rice"} {
		if _, found := catalogIDs[expectedID]; !found {
			testingInstance.Errorf("expected full catalog entry %q in generate request, got %v", expectedID, catalogIDs)
		}
	}
}

func TestRecipeEmbeddingIsNeverSerialized(testingInstance *testing.T) {
	vector := pgvector.NewVector(make([]float32, models.NutritionEmbeddingDimensionCount))

	ingredient := models.Ingredient{
		ID:        "ing-0001",
		Label:     "broccoli",
		Unit:      "gram",
		Quantity:  100,
		Embedding: &vector,
	}
	ingredientJSON, marshalError := json.Marshal(ingredient)
	if marshalError != nil {
		testingInstance.Fatalf("failed to marshal ingredient: %v", marshalError)
	}
	if strings.Contains(string(ingredientJSON), "embedding") {
		testingInstance.Errorf("ingredient embedding must never be serialized, got %s", string(ingredientJSON))
	}

	recipe := models.Recipe{
		ID:        "rec-0001",
		Title:     "Bowl",
		Embedding: &vector,
	}
	recipeJSON, marshalError := json.Marshal(recipe)
	if marshalError != nil {
		testingInstance.Fatalf("failed to marshal recipe: %v", marshalError)
	}
	if strings.Contains(string(recipeJSON), "embedding") {
		testingInstance.Errorf("recipe embedding must never be serialized, got %s", string(recipeJSON))
	}
}
