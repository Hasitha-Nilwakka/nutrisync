// This file implements the authenticated Slice 3A recipe management HTTP handlers:
// GET /api/nutrition/ingredients, GET /api/nutrition/recipes (filtered + optional semantic search),
// GET /api/nutrition/recipes/{id}, POST /api/nutrition/recipes (manual custom recipe with function-calling
// nutrition), POST /api/nutrition/recipes/generate (RAG recipe generation), POST /api/nutrition/recipes/{id}/substitute,
// and POST /api/nutrition/recipes/{id}/adjust-portions.
package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"nutrysync/go-api/auth"
	"nutrysync/go-api/health"
	"nutrysync/go-api/models"
	"nutrysync/go-api/nutrition"
	"nutrysync/go-api/repositories"
)

const (
	minimumRecipeServings            = 1
	maximumRecipeServings            = 24
	minimumAdjustedServings          = 0.5
	maximumRecipeTimeMinutes         = 600
	minimumRecipeTimeMinutes         = 1
	maximumGenerateVariationCount    = 3
	maximumGenerateTimeMinutes       = 240
	minimumGenerateTimeMinutes       = 5
	maximumRecipeRequestBodyBytes    = 2 << 20
	ragRetrievalLimit                = 12
	substituteSimilarIngredientLimit = 15
)

// canonicalRecipeMealTypes is the closed set of accepted meal values shared by search, create, and generate.
var canonicalRecipeMealTypes = map[string]struct{}{
	"breakfast": {},
	"lunch":     {},
	"dinner":    {},
	"snack":     {},
}

// canonicalRecipeDifficultyLevels is the closed set of accepted difficulty levels for custom recipes.
var canonicalRecipeDifficultyLevels = map[string]struct{}{
	"easy":   {},
	"medium": {},
	"hard":   {},
}

// IngredientSearchResponsePayload represents the JSON response for GET /api/nutrition/ingredients.
type IngredientSearchResponsePayload struct {
	Items  []models.Ingredient `json:"items"`
	Total  int64               `json:"total"`
	Limit  int                 `json:"limit"`
	Offset int                 `json:"offset"`
}

// RecipeSearchResponsePayload represents the JSON response for GET /api/nutrition/recipes.
type RecipeSearchResponsePayload struct {
	Items                    []models.Recipe `json:"items"`
	Total                    int64           `json:"total"`
	Page                     int             `json:"page"`
	PageSize                 int             `json:"pageSize"`
	SemanticUsed             bool            `json:"semanticUsed"`
	AppliedProfileExclusions []string        `json:"appliedProfileExclusions"`
}

// CreateCustomRecipeIngredientPayload is one ingredient line item in POST /api/nutrition/recipes.
type CreateCustomRecipeIngredientPayload struct {
	ID       *string `json:"id,omitempty"`
	Name     string  `json:"name"`
	Quantity float64 `json:"quantity"`
	Unit     *string `json:"unit,omitempty"`
}

// CreateCustomRecipeRequestPayload is the request body for POST /api/nutrition/recipes.
type CreateCustomRecipeRequestPayload struct {
	Title           string                                `json:"title"`
	Cuisine         string                                `json:"cuisine"`
	Meal            string                                `json:"meal"`
	Servings        int                                   `json:"servings"`
	Ingredients     []CreateCustomRecipeIngredientPayload `json:"ingredients"`
	Summary         string                                `json:"summary"`
	Time            int                                   `json:"time"`
	DifficultyLevel string                                `json:"difficulty_level"`
	DietaryTags     []string                              `json:"dietary_tags"`
	Preparation     []models.PreparationStep              `json:"preparation"`
}

// GenerateCustomRecipeRequestPayload is the request body for POST /api/nutrition/recipes/generate.
type GenerateCustomRecipeRequestPayload struct {
	Meal           string `json:"meal"`
	Cuisine        string `json:"cuisine"`
	MaxTimeMinutes int    `json:"maxTimeMinutes"`
	ThemePrompt    string `json:"themePrompt"`
	VariationCount int    `json:"variationCount"`
	Save           bool   `json:"save"`
}

// SubstituteRecipeIngredientRequestPayload is the request body for POST /api/nutrition/recipes/{id}/substitute.
type SubstituteRecipeIngredientRequestPayload struct {
	TargetIngredientName string   `json:"targetIngredientName"`
	AvailableIngredients []string `json:"availableIngredients"`
}

// AdjustRecipePortionsRequestPayload is the request body for POST /api/nutrition/recipes/{id}/adjust-portions.
type AdjustRecipePortionsRequestPayload struct {
	Servings float64 `json:"servings"`
}

// GenerateRecipeResponsePayload is the JSON response for POST /api/nutrition/recipes/generate,
// wrapping the py-ai GenerateRecipeResponse with an optional savedRecipeId.
type GenerateRecipeResponsePayload struct {
	Recipe                nutrition.GeneratedRecipe   `json:"recipe"`
	Variations            []nutrition.GeneratedRecipe `json:"variations"`
	GuardrailReplacements int                         `json:"guardrailReplacements"`
	ModelUsed             string                      `json:"modelUsed"`
	FallbackUsed          bool                        `json:"fallbackUsed"`
	FallbackReason        *string                     `json:"fallbackReason,omitempty"`
	SavedRecipeID         *string                     `json:"savedRecipeId,omitempty"`
}

// AdjustRecipePortionsResponsePayload is the JSON response for POST /api/nutrition/recipes/{id}/adjust-portions.
type AdjustRecipePortionsResponsePayload struct {
	RecipeID                 string                    `json:"recipeId"`
	OriginalServings         int                       `json:"originalServings"`
	Servings                 float64                   `json:"servings"`
	ScaleFactor              float64                   `json:"scaleFactor"`
	Ingredients              []models.RecipeIngredient `json:"ingredients"`
	PerServing               nutrition.NutritionValues `json:"perServing"`
	Total                    nutrition.NutritionValues `json:"total"`
	PerServingMicronutrients map[string]float64        `json:"perServingMicronutrients"`
	ToolCallCount            int                       `json:"toolCallCount"`
	FallbackUsed             bool                      `json:"fallbackUsed"`
}

// NutritionRecipeHandler coordinates authenticated recipe catalog and recipe AI endpoints.
type NutritionRecipeHandler struct {
	nutritionCatalogRepository    repositories.NutritionCatalogRepository
	healthProfileRepository       repositories.HealthProfileRepository
	nutritionPreferenceRepository repositories.NutritionPreferenceRepository
	sessionRepository             repositories.UserSessionRepository
	nutritionCommunityRepository  repositories.NutritionCommunityRepository
	recipeAIClient                nutrition.RecipeAIClient
	embeddingClient               nutrition.NutritionEmbeddingClient
	jwtSecret                     string
}

// NewNutritionRecipeHandler constructs a NutritionRecipeHandler after validating required dependencies.
func NewNutritionRecipeHandler(
	nutritionCatalogRepository repositories.NutritionCatalogRepository,
	healthProfileRepository repositories.HealthProfileRepository,
	nutritionPreferenceRepository repositories.NutritionPreferenceRepository,
	sessionRepository repositories.UserSessionRepository,
	jwtSecret string,
	optionalRecipeAIClient ...nutrition.RecipeAIClient,
) (*NutritionRecipeHandler, error) {
	if nutritionCatalogRepository == nil {
		return nil, errors.New("nutrition catalog repository must not be nil")
	}
	if healthProfileRepository == nil {
		return nil, errors.New("health profile repository must not be nil")
	}
	if nutritionPreferenceRepository == nil {
		return nil, errors.New("nutrition preference repository must not be nil")
	}
	if sessionRepository == nil {
		return nil, errors.New("session repository must not be nil")
	}

	trimmedJWTSecret := strings.TrimSpace(jwtSecret)
	if trimmedJWTSecret == "" {
		return nil, errors.New("JWT secret must not be empty")
	}

	var configuredRecipeAIClient nutrition.RecipeAIClient
	if len(optionalRecipeAIClient) > 0 && optionalRecipeAIClient[0] != nil {
		configuredRecipeAIClient = optionalRecipeAIClient[0]
	} else {
		configuredRecipeAIClient = nutrition.NewHTTPRecipeAIClient("", nil)
	}

	return &NutritionRecipeHandler{
		nutritionCatalogRepository:    nutritionCatalogRepository,
		healthProfileRepository:       healthProfileRepository,
		nutritionPreferenceRepository: nutritionPreferenceRepository,
		sessionRepository:             sessionRepository,
		recipeAIClient:                configuredRecipeAIClient,
		embeddingClient:               nutrition.NewHTTPNutritionEmbeddingClient("", nil),
		jwtSecret:                     trimmedJWTSecret,
	}, nil
}

// SetEmbeddingClient overrides the py-ai embedding client used by semantic recipe search and RAG generation.
func (handler *NutritionRecipeHandler) SetEmbeddingClient(embeddingClient nutrition.NutritionEmbeddingClient) {
	if embeddingClient != nil {
		handler.embeddingClient = embeddingClient
	}
}

// SetNutritionCommunityRepository injects the community repository used to auto-record Q2 feedback events.
func (handler *NutritionRecipeHandler) SetNutritionCommunityRepository(communityRepository repositories.NutritionCommunityRepository) {
	if communityRepository != nil {
		handler.nutritionCommunityRepository = communityRepository
	}
}

// authenticateSessionFromRequest validates the access_token cookie and returns the active models.Session.
func (handler *NutritionRecipeHandler) authenticateSessionFromRequest(request *http.Request) (*models.Session, error) {
	accessCookie, cookieError := request.Cookie(auth.AccessTokenCookieName)
	if cookieError != nil || accessCookie == nil {
		return nil, errors.New("missing access_token cookie")
	}

	claims, verifyError := auth.VerifyAndParseAccessToken(accessCookie.Value, handler.jwtSecret)
	if verifyError != nil || claims == nil {
		return nil, errors.New("invalid access_token cookie")
	}

	sessionRecord, lookupError := handler.sessionRepository.FindSessionByID(request.Context(), claims.SessionID)
	currentTimeUTC := time.Now().UTC()
	if lookupError != nil ||
		sessionRecord == nil ||
		sessionRecord.UserID != claims.Subject ||
		!isSessionActiveAt(sessionRecord, currentTimeUTC) {
		return nil, errors.New("expired or revoked session")
	}

	if touchError := handler.sessionRepository.TouchSessionActivity(request.Context(), sessionRecord.ID, currentTimeUTC); touchError != nil {
		return nil, errors.New("failed to update session activity")
	}

	return sessionRecord, nil
}

// HandleSearchIngredients handles GET /api/nutrition/ingredients with optional q, category, limit,
// offset, and semantic=true (pgvector cosine similarity when q is non-empty, with SQL fallback).
func (handler *NutritionRecipeHandler) HandleSearchIngredients(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	queryValues := request.URL.Query()
	query := strings.TrimSpace(queryValues.Get("q"))
	category := strings.TrimSpace(queryValues.Get("category"))

	limit, limitError := parseOptionalIntQueryParam(queryValues.Get("limit"), 25)
	if limitError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "limit must be a valid integer")
		return
	}
	if limit > 100 {
		limit = 100
	}
	if limit < 1 {
		limit = 25
	}

	offset, offsetError := parseOptionalIntQueryParam(queryValues.Get("offset"), 0)
	if offsetError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "offset must be a valid integer")
		return
	}
	if offset < 0 {
		offset = 0
	}

	var ingredients []models.Ingredient
	var totalCount int64
	var searchError error

	if parseBoolQueryParam(queryValues.Get("semantic"), false) && query != "" {
		excludedAllergens := handler.loadSavedUserAllergies(request, sessionRecord.UserID)
		if similarIngredients, similarSearchError := handler.searchSimilarIngredientsWithEmbedding(
			request,
			query,
			excludedAllergens,
			limit,
		); similarSearchError == nil {
			ingredients = similarIngredients
			totalCount = int64(len(ingredients))
		} else {
			ingredients, totalCount, searchError = handler.nutritionCatalogRepository.SearchIngredients(
				request.Context(),
				query,
				category,
				limit,
				offset,
			)
		}
	} else {
		ingredients, totalCount, searchError = handler.nutritionCatalogRepository.SearchIngredients(
			request.Context(),
			query,
			category,
			limit,
			offset,
		)
	}
	if searchError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to search ingredients")
		return
	}

	WriteJSONResponse(responseWriter, http.StatusOK, IngredientSearchResponsePayload{
		Items:  ingredients,
		Total:  totalCount,
		Limit:  limit,
		Offset: offset,
	})
}

// HandleSearchRecipes handles GET /api/nutrition/recipes with optional filters, semantic search, and pagination.
func (handler *NutritionRecipeHandler) HandleSearchRecipes(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	queryValues := request.URL.Query()

	filter, filterError := handler.buildRecipeSearchFilterFromQuery(request, queryValues)
	if filterError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, filterError.Error())
		return
	}

	appliedProfileExclusions := []string{}
	if parseBoolQueryParam(queryValues.Get("applyProfileRestrictions"), false) {
		appliedProfileExclusions = handler.applyProfileRestrictionsToRecipeSearchFilter(
			request,
			sessionRecord.UserID,
			&filter,
		)
	}
	excludedAllergens := filter.ExcludedAllergens

	semanticUsed := false
	var recipes []models.Recipe
	var totalCount int64
	var searchError error

	if parseBoolQueryParam(queryValues.Get("semantic"), false) && strings.TrimSpace(filter.Query) != "" {
		if retrievedRecipes, retrievedError := handler.searchSimilarRecipesWithEmbedding(
			request,
			filter.Query,
			excludedAllergens,
		); retrievedError == nil {
			recipes = retrievedRecipes
			totalCount = int64(len(recipes))
			semanticUsed = true
			searchError = nil
		} else {
			recipes, totalCount, searchError = handler.nutritionCatalogRepository.SearchAndFilterRecipes(
				request.Context(),
				sessionRecord.UserID,
				filter,
			)
		}
	} else {
		recipes, totalCount, searchError = handler.nutritionCatalogRepository.SearchAndFilterRecipes(
			request.Context(),
			sessionRecord.UserID,
			filter,
		)
	}

	if searchError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to search recipes")
		return
	}

	page, pageSize := resolveRecipePaginationFromFilter(filter)
	WriteJSONResponse(responseWriter, http.StatusOK, RecipeSearchResponsePayload{
		Items:                    recipes,
		Total:                    totalCount,
		Page:                     page,
		PageSize:                 pageSize,
		SemanticUsed:             semanticUsed,
		AppliedProfileExclusions: appliedProfileExclusions,
	})
}

// HandleGetRecipeByID handles GET /api/nutrition/recipes/{id}, returning 404 for missing or other-user recipes.
func (handler *NutritionRecipeHandler) HandleGetRecipeByID(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	recipeRecord, lookupError := handler.nutritionCatalogRepository.FindRecipeByIDForUser(
		request.Context(),
		request.PathValue("id"),
		sessionRecord.UserID,
	)
	if lookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load recipe")
		return
	}
	if recipeRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Recipe not found")
		return
	}

	WriteJSONResponse(responseWriter, http.StatusOK, recipeRecord)
}

// HandleCreateCustomRecipe handles POST /api/nutrition/recipes:
// validates canonical units and required fields, resolves catalog entries, invokes CalculateNutrition function
// calling, and saves the recipe with source "user-custom" and OwnerUserID = session.UserID.
func (handler *NutritionRecipeHandler) HandleCreateCustomRecipe(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumRecipeRequestBodyBytes)
	var payload CreateCustomRecipeRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}

	validatedRecipe, validationError := validateAndNormalizeCustomRecipe(payload)
	if validationError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, validationError.Error())
		return
	}

	resolvedIngredientRows, catalogError := handler.resolveIngredientRowsForRecipeIngredients(
		request,
		recipeIngredientReferences(payload.Ingredients),
	)
	if catalogError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to resolve ingredient catalog")
		return
	}
	alignedIngredients := alignCustomRecipeIngredientsWithCatalog(payload.Ingredients, resolvedIngredientRows)
	ingredientCatalog := buildIngredientCatalogEntries(resolvedIngredientRows)

	calculateRequest := buildCalculateNutritionRequest(
		recipeIngredientInputsFromPayload(alignedIngredients),
		float64(payload.Servings),
		ingredientCatalog,
	)
	nutritionResponse, calculateError := handler.recipeAIClient.CalculateNutrition(request.Context(), calculateRequest)
	if calculateError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to calculate nutrition")
		return
	}

	micronutrients := micronutrientsModelFromMap(nutritionResponse.PerServingMicronutrients)
	recipeID, _ := generateRandomUUIDv4()
	recipeToSave := &models.Recipe{
		ID:               "rec-" + recipeID,
		OwnerUserID:      &sessionRecord.UserID,
		Title:            validatedRecipe.Title,
		Cuisine:          validatedRecipe.Cuisine,
		Meal:             validatedRecipe.Meal,
		Servings:         payload.Servings,
		Ingredients:      recipeIngredientsFromPayload(alignedIngredients),
		Summary:          payload.Summary,
		TimeMinutes:      payload.Time,
		DifficultyLevel:  validatedRecipe.DifficultyLevel,
		DietaryTags:      validatedRecipe.DietaryTags,
		Allergens:        nutritionResponse.Allergens,
		Source:           "user-custom",
		ImagePath:        buildRecipeImagePath(validatedRecipe.Meal),
		Preparation:      normalizePreparationSteps(payload.Preparation),
		IsVerified:       false,
		ModerationStatus: models.RecipeModerationStatusPending,
		Nutrition: models.NutritionFacts{
			Calories: nutritionResponse.PerServing.Calories,
			Carbs:    nutritionResponse.PerServing.Carbs,
			Protein:  nutritionResponse.PerServing.Protein,
			Fats:     nutritionResponse.PerServing.Fats,
		},
		Micronutrients: micronutrients,
		EnhancedNutrition: computeDeterministicEnhancedNutritionForRecipe(
			resolvedIngredientRows,
			nutritionResponse.PerServing,
			micronutrients,
		),
	}

	savedRecipe, saveError := handler.nutritionCatalogRepository.CreateRecipeForUser(request.Context(), recipeToSave)
	if saveError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to save recipe")
		return
	}

	WriteJSONResponse(responseWriter, http.StatusCreated, savedRecipe)
}

// HandleGenerateCustomRecipe handles POST /api/nutrition/recipes/generate:
// builds an anonymized RAG payload, retrieves allergen-safe recipes, calls py-ai, and optionally saves the primary recipe.
func (handler *NutritionRecipeHandler) HandleGenerateCustomRecipe(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumRecipeRequestBodyBytes)
	var payload GenerateCustomRecipeRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}

	if !isCanonicalMealType(payload.Meal) {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "meal must be one of breakfast, lunch, dinner, snack")
		return
	}
	if payload.VariationCount < 0 || payload.VariationCount > maximumGenerateVariationCount {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "variationCount must be between 0 and 3")
		return
	}
	if payload.MaxTimeMinutes != 0 && (payload.MaxTimeMinutes < minimumGenerateTimeMinutes || payload.MaxTimeMinutes > maximumGenerateTimeMinutes) {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "maxTimeMinutes must be between 5 and 240")
		return
	}

	profileRecord, _ := handler.healthProfileRepository.FindHealthProfileByUserID(request.Context(), sessionRecord.UserID)
	preferenceRecord, _ := handler.nutritionPreferenceRepository.FindNutritionPreferenceByUserID(request.Context(), sessionRecord.UserID)

	dietaryPreferences, allergies := handler.resolveUserDietaryPreferencesAndAllergies(profileRecord, preferenceRecord)

	ragQueryText := buildRecipeRAGQueryText(payload, dietaryPreferences)
	retrievedRecipes, retrievalError := handler.retrieveRAGRecipes(request, sessionRecord.UserID, ragQueryText, payload, allergies)
	if retrievalError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to retrieve recipe candidates")
		return
	}

	ingredientCatalog, catalogError := handler.resolveGenerateRecipeIngredientCatalog(request, retrievedRecipes)
	if catalogError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to resolve ingredient catalog")
		return
	}

	generateRequest := handler.buildGenerateRecipeRequest(sessionRecord.UserID, profileRecord, preferenceRecord, dietaryPreferences, allergies, payload, retrievedRecipes, ingredientCatalog)
	generateResponse, generateError := handler.recipeAIClient.GenerateCustomRecipe(request.Context(), generateRequest)
	if generateError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to generate recipe")
		return
	}

	var savedRecipeID *string
	if payload.Save {
		savedRecipe, saveError := handler.saveGeneratedRecipe(request, sessionRecord.UserID, generateResponse.Recipe)
		if saveError == nil {
			savedRecipeID = &savedRecipe.ID
		}
	}

	WriteJSONResponse(responseWriter, http.StatusOK, GenerateRecipeResponsePayload{
		Recipe:                generateResponse.Recipe,
		Variations:            generateResponse.Variations,
		GuardrailReplacements: generateResponse.GuardrailReplacements,
		ModelUsed:             generateResponse.ModelUsed,
		FallbackUsed:          generateResponse.FallbackUsed,
		FallbackReason:        generateResponse.FallbackReason,
		SavedRecipeID:         savedRecipeID,
	})
}

// HandleSubstituteRecipeIngredient handles POST /api/nutrition/recipes/{id}/substitute:
// forwards the recipe ingredients, available ingredients, and user allergies to py-ai.
func (handler *NutritionRecipeHandler) HandleSubstituteRecipeIngredient(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	recipeRecord, lookupError := handler.nutritionCatalogRepository.FindRecipeByIDForUser(
		request.Context(),
		request.PathValue("id"),
		sessionRecord.UserID,
	)
	if lookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load recipe")
		return
	}
	if recipeRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Recipe not found")
		return
	}

	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumRecipeRequestBodyBytes)
	var payload SubstituteRecipeIngredientRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}

	if strings.TrimSpace(payload.TargetIngredientName) == "" {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "targetIngredientName must not be blank")
		return
	}

	preferenceRecord, _ := handler.nutritionPreferenceRepository.FindNutritionPreferenceByUserID(request.Context(), sessionRecord.UserID)
	profileRecord, _ := handler.healthProfileRepository.FindHealthProfileByUserID(request.Context(), sessionRecord.UserID)
	dietaryPreferences, allergies := handler.resolveUserDietaryPreferencesAndAllergies(profileRecord, preferenceRecord)

	dislikedIngredients := []string{}
	if preferenceRecord != nil {
		dislikedIngredients = unmarshalStringSliceJSON(preferenceRecord.DislikedIngredientsJSON)
	}

	ingredientCatalog, candidateIngredients, catalogError := handler.resolveSubstituteIngredientCatalog(
		request,
		recipeRecord,
		payload.TargetIngredientName,
		payload.AvailableIngredients,
		allergies,
	)
	if catalogError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to resolve ingredient catalog")
		return
	}

	substituteRequest := buildSubstituteIngredientRequest(
		recipeRecord,
		payload,
		allergies,
		dietaryPreferences,
		candidateIngredients,
		dislikedIngredients,
		ingredientCatalog,
	)
	substituteResponse, substituteError := handler.recipeAIClient.SubstituteRecipeIngredient(request.Context(), substituteRequest)
	if substituteError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to substitute ingredient")
		return
	}

	recordNutritionFeedbackEventBestEffort(
		request.Context(),
		handler.nutritionCommunityRepository,
		sessionRecord.UserID,
		models.NutritionFeedbackEventTypeSubstitute,
		payload.TargetIngredientName,
		"",
	)

	WriteJSONResponse(responseWriter, http.StatusOK, substituteResponse)
}

// HandleAdjustRecipePortions handles POST /api/nutrition/recipes/{id}/adjust-portions:
// scales ingredient quantities by newServings / recipe.Servings and recalculates nutrition via function calling.
func (handler *NutritionRecipeHandler) HandleAdjustRecipePortions(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	recipeRecord, lookupError := handler.nutritionCatalogRepository.FindRecipeByIDForUser(
		request.Context(),
		request.PathValue("id"),
		sessionRecord.UserID,
	)
	if lookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load recipe")
		return
	}
	if recipeRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Recipe not found")
		return
	}

	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumRecipeRequestBodyBytes)
	var payload AdjustRecipePortionsRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}

	if !isFinitePositiveServings(payload.Servings, minimumAdjustedServings, maximumRecipeServings) {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "servings must be a finite number between 0.5 and 24")
		return
	}

	scaleFactor := payload.Servings / float64(recipeRecord.Servings)
	scaledIngredients := scaleRecipeIngredients(recipeRecord.Ingredients, scaleFactor)

	ingredientCatalog, catalogError := handler.resolveIngredientCatalogForRecipes(request, []models.Recipe{*recipeRecord})
	if catalogError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to resolve ingredient catalog")
		return
	}

	calculateRequest := buildCalculateNutritionRequest(
		recipeIngredientInputsFromRecipeIngredients(scaledIngredients, ingredientCatalog),
		payload.Servings,
		ingredientCatalog,
	)
	nutritionResponse, calculateError := handler.recipeAIClient.CalculateNutrition(request.Context(), calculateRequest)
	if calculateError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to calculate nutrition")
		return
	}

	WriteJSONResponse(responseWriter, http.StatusOK, AdjustRecipePortionsResponsePayload{
		RecipeID:                 recipeRecord.ID,
		OriginalServings:         recipeRecord.Servings,
		Servings:                 payload.Servings,
		ScaleFactor:              scaleFactor,
		Ingredients:              scaledIngredients,
		PerServing:               nutritionResponse.PerServing,
		Total:                    nutritionResponse.Total,
		PerServingMicronutrients: nutritionResponse.PerServingMicronutrients,
		ToolCallCount:            nutritionResponse.ToolCallCount,
		FallbackUsed:             nutritionResponse.FallbackUsed,
	})
}

// buildRecipeSearchFilterFromQuery parses and validates all GET /api/nutrition/recipes query parameters.
func (handler *NutritionRecipeHandler) buildRecipeSearchFilterFromQuery(
	_ *http.Request,
	queryValues url.Values,
) (repositories.RecipeSearchFilter, error) {
	filter := repositories.RecipeSearchFilter{
		Query:             strings.TrimSpace(queryValues.Get("q")),
		Cuisine:           strings.TrimSpace(queryValues.Get("cuisine")),
		Meal:              strings.TrimSpace(queryValues.Get("meal")),
		DietaryTags:       splitCommaSeparatedAndNormalize(queryValues.Get("dietaryTags")),
		ExcludedAllergens: splitCommaSeparatedAndNormalize(queryValues.Get("excludeAllergens")),
		Ingredient:        strings.TrimSpace(queryValues.Get("ingredient")),
		Page:              parseNonNegativeIntDefault(queryValues.Get("page"), 1),
		PageSize:          parseNonNegativeIntDefault(queryValues.Get("pageSize"), 20),
	}

	if filter.Meal != "" && !isCanonicalMealType(strings.ToLower(filter.Meal)) {
		return filter, errors.New("meal must be one of breakfast, lunch, dinner, snack")
	}

	var parseError error
	if filter.MinCalories, parseError = parseOptionalFloatQueryParam(queryValues.Get("minCalories")); parseError != nil {
		return filter, errors.New("minCalories must be a valid number")
	}
	if filter.MaxCalories, parseError = parseOptionalFloatQueryParam(queryValues.Get("maxCalories")); parseError != nil {
		return filter, errors.New("maxCalories must be a valid number")
	}
	if filter.MinProtein, parseError = parseOptionalFloatQueryParam(queryValues.Get("minProtein")); parseError != nil {
		return filter, errors.New("minProtein must be a valid number")
	}
	if filter.MaxProtein, parseError = parseOptionalFloatQueryParam(queryValues.Get("maxProtein")); parseError != nil {
		return filter, errors.New("maxProtein must be a valid number")
	}
	if filter.MinCarbs, parseError = parseOptionalFloatQueryParam(queryValues.Get("minCarbs")); parseError != nil {
		return filter, errors.New("minCarbs must be a valid number")
	}
	if filter.MaxCarbs, parseError = parseOptionalFloatQueryParam(queryValues.Get("maxCarbs")); parseError != nil {
		return filter, errors.New("maxCarbs must be a valid number")
	}
	if filter.MinFats, parseError = parseOptionalFloatQueryParam(queryValues.Get("minFats")); parseError != nil {
		return filter, errors.New("minFats must be a valid number")
	}
	if filter.MaxFats, parseError = parseOptionalFloatQueryParam(queryValues.Get("maxFats")); parseError != nil {
		return filter, errors.New("maxFats must be a valid number")
	}
	if filter.MinVitaminD, parseError = parseOptionalFloatQueryParam(queryValues.Get("minVitaminD")); parseError != nil {
		return filter, errors.New("minVitaminD must be a valid number")
	}
	if filter.MinVitaminB12, parseError = parseOptionalFloatQueryParam(queryValues.Get("minVitaminB12")); parseError != nil {
		return filter, errors.New("minVitaminB12 must be a valid number")
	}
	if filter.MinVitaminC, parseError = parseOptionalFloatQueryParam(queryValues.Get("minVitaminC")); parseError != nil {
		return filter, errors.New("minVitaminC must be a valid number")
	}
	if filter.MinIron, parseError = parseOptionalFloatQueryParam(queryValues.Get("minIron")); parseError != nil {
		return filter, errors.New("minIron must be a valid number")
	}
	if filter.MinCalcium, parseError = parseOptionalFloatQueryParam(queryValues.Get("minCalcium")); parseError != nil {
		return filter, errors.New("minCalcium must be a valid number")
	}
	if filter.MinMagnesium, parseError = parseOptionalFloatQueryParam(queryValues.Get("minMagnesium")); parseError != nil {
		return filter, errors.New("minMagnesium must be a valid number")
	}
	if filter.MinPotassium, parseError = parseOptionalFloatQueryParam(queryValues.Get("minPotassium")); parseError != nil {
		return filter, errors.New("minPotassium must be a valid number")
	}
	if filter.MinFiber, parseError = parseOptionalFloatQueryParam(queryValues.Get("minFiber")); parseError != nil {
		return filter, errors.New("minFiber must be a valid number")
	}
	if filter.MaxSodium, parseError = parseOptionalFloatQueryParam(queryValues.Get("maxSodium")); parseError != nil {
		return filter, errors.New("maxSodium must be a valid number")
	}

	if maxTimeRaw := strings.TrimSpace(queryValues.Get("maxTime")); maxTimeRaw != "" {
		maxTime, timeParseError := strconv.Atoi(maxTimeRaw)
		if timeParseError != nil {
			return filter, errors.New("maxTime must be a valid integer")
		}
		if maxTime < 0 {
			return filter, errors.New("maxTime must not be negative")
		}
		if maxTime > 0 {
			filter.MaxTimeMinutes = &maxTime
		}
	}

	if validationError := validateNutritionRangeBounds(filter); validationError != nil {
		return filter, validationError
	}

	return filter, nil
}

// loadSavedUserAllergies returns the canonical allergy slugs stored on the user's NutritionPreference.
func (handler *NutritionRecipeHandler) loadSavedUserAllergies(request *http.Request, userID string) []string {
	preferenceRecord, lookupError := handler.nutritionPreferenceRepository.FindNutritionPreferenceByUserID(request.Context(), userID)
	if lookupError != nil || preferenceRecord == nil {
		return []string{}
	}
	return unmarshalStringSliceJSON(preferenceRecord.AllergiesJSON)
}

// applyProfileRestrictionsToRecipeSearchFilter appends the user's saved allergies and disliked ingredients
// (falling back to Part 1 HealthProfile dietary restrictions when NutritionPreference is nil) into
// filter.ExcludedAllergens and returns the deduplicated list of profile exclusions that were applied.
func (handler *NutritionRecipeHandler) applyProfileRestrictionsToRecipeSearchFilter(
	request *http.Request,
	userID string,
	filter *repositories.RecipeSearchFilter,
) []string {
	if filter == nil {
		return []string{}
	}
	profileExclusions := handler.loadSavedProfileExclusions(request, userID)
	filter.ExcludedAllergens = appendUniqueExclusionTerms(filter.ExcludedAllergens, profileExclusions)
	return profileExclusions
}

// loadSavedProfileExclusions returns the user's saved allergies and disliked ingredients from
// NutritionPreference, or canonical allergy slugs derived from HealthProfile dietary restrictions when no
// NutritionPreference exists.
func (handler *NutritionRecipeHandler) loadSavedProfileExclusions(request *http.Request, userID string) []string {
	preferenceRecord, _ := handler.nutritionPreferenceRepository.FindNutritionPreferenceByUserID(request.Context(), userID)
	if preferenceRecord != nil {
		savedAllergies := unmarshalStringSliceJSON(preferenceRecord.AllergiesJSON)
		dislikedIngredients := unmarshalStringSliceJSON(preferenceRecord.DislikedIngredientsJSON)
		return appendUniqueExclusionTerms(savedAllergies, dislikedIngredients)
	}

	profileRecord, _ := handler.healthProfileRepository.FindHealthProfileByUserID(request.Context(), userID)
	if profileRecord == nil {
		return []string{}
	}
	_, profileAllergies := nutrition.NormalizeHealthProfileDietaryAndAllergySlugs(
		profileRecord.DietaryPreferencesJSON,
		profileRecord.DietaryRestrictionsJSON,
	)
	return appendUniqueExclusionTerms(profileAllergies, nil)
}

// appendUniqueExclusionTerms merges exclusion terms from existing and additions after trimming and
// lowercasing, preserving first-seen order and dropping blank or duplicate terms.
func appendUniqueExclusionTerms(existing []string, additions []string) []string {
	seen := make(map[string]struct{}, len(existing)+len(additions))
	merged := make([]string, 0, len(existing)+len(additions))
	appendTerm := func(rawTerm string) {
		normalizedTerm := strings.ToLower(strings.TrimSpace(rawTerm))
		if normalizedTerm == "" {
			return
		}
		if _, alreadyAdded := seen[normalizedTerm]; alreadyAdded {
			return
		}
		seen[normalizedTerm] = struct{}{}
		merged = append(merged, normalizedTerm)
	}
	for _, term := range existing {
		appendTerm(term)
	}
	for _, term := range additions {
		appendTerm(term)
	}
	return merged
}

// searchSimilarRecipesWithEmbedding embeds query and runs pgvector SearchSimilarRecipes over the shared catalog.
func (handler *NutritionRecipeHandler) searchSimilarRecipesWithEmbedding(
	request *http.Request,
	query string,
	excludedAllergens []string,
) ([]models.Recipe, error) {
	if handler.embeddingClient == nil {
		return nil, errors.New("embedding client is unavailable")
	}
	vectors, embedError := handler.embeddingClient.EmbedTexts(request.Context(), []string{query})
	if embedError != nil || len(vectors) == 0 {
		return nil, errors.New("failed to embed query")
	}
	return handler.nutritionCatalogRepository.SearchSimilarRecipes(
		request.Context(),
		vectors[0],
		excludedAllergens,
		ragRetrievalLimit,
	)
}

// searchSimilarIngredientsWithEmbedding embeds query and runs pgvector SearchSimilarIngredients over the
// shared ingredient catalog, excluding allergen-unsafe rows.
func (handler *NutritionRecipeHandler) searchSimilarIngredientsWithEmbedding(
	request *http.Request,
	query string,
	excludedAllergens []string,
	limit int,
) ([]models.Ingredient, error) {
	if handler.embeddingClient == nil {
		return nil, errors.New("embedding client is unavailable")
	}
	vectors, embedError := handler.embeddingClient.EmbedTexts(request.Context(), []string{query})
	if embedError != nil || len(vectors) == 0 {
		return nil, errors.New("failed to embed ingredient query")
	}
	return handler.nutritionCatalogRepository.SearchSimilarIngredients(
		request.Context(),
		vectors[0],
		excludedAllergens,
		limit,
	)
}

// retrieveSimilarSubstituteIngredientRows embeds the target ingredient and all non-blank pantry terms and
// retrieves allergen-safe pgvector neighbors best-effort. Any embedding or repository failure yields nil so
// callers can silently fall back to SQL pantry and same-category matches.
func (handler *NutritionRecipeHandler) retrieveSimilarSubstituteIngredientRows(
	request *http.Request,
	targetIngredientName string,
	availableIngredients []string,
	allergies []string,
) []models.Ingredient {
	if handler.embeddingClient == nil {
		return nil
	}

	searchTerms := make([]string, 0, len(availableIngredients)+1)
	if trimmedTarget := strings.TrimSpace(targetIngredientName); trimmedTarget != "" {
		searchTerms = append(searchTerms, trimmedTarget)
	}
	for _, pantryTerm := range availableIngredients {
		if trimmedTerm := strings.TrimSpace(pantryTerm); trimmedTerm != "" {
			searchTerms = append(searchTerms, trimmedTerm)
		}
	}
	if len(searchTerms) == 0 {
		return nil
	}

	vectors, embedError := handler.embeddingClient.EmbedTexts(request.Context(), searchTerms)
	if embedError != nil || len(vectors) != len(searchTerms) {
		return nil
	}

	retrievedRows := make([]models.Ingredient, 0)
	for _, queryVector := range vectors {
		similarRows, searchError := handler.nutritionCatalogRepository.SearchSimilarIngredients(
			request.Context(),
			queryVector,
			allergies,
			substituteSimilarIngredientLimit,
		)
		if searchError != nil {
			continue
		}
		retrievedRows = append(retrievedRows, similarRows...)
	}
	return retrievedRows
}

// resolveUserDietaryPreferencesAndAllergies derives canonical dietary and allergy slugs from the user's saved
// NutritionPreference when present, otherwise from the Part 1 HealthProfile.
func (handler *NutritionRecipeHandler) resolveUserDietaryPreferencesAndAllergies(
	profileRecord *models.HealthProfile,
	preferenceRecord *models.NutritionPreference,
) ([]string, []string) {
	if preferenceRecord != nil {
		return unmarshalStringSliceJSON(preferenceRecord.DietaryPreferencesJSON),
			unmarshalStringSliceJSON(preferenceRecord.AllergiesJSON)
	}
	if profileRecord != nil {
		return nutrition.NormalizeHealthProfileDietaryAndAllergySlugs(
			profileRecord.DietaryPreferencesJSON,
			profileRecord.DietaryRestrictionsJSON,
		)
	}
	return []string{}, []string{}
}

// retrieveRAGRecipes embeds the query and retrieves allergen-safe recipes, falling back to filtered SQL search.
func (handler *NutritionRecipeHandler) retrieveRAGRecipes(
	request *http.Request,
	userID string,
	ragQueryText string,
	payload GenerateCustomRecipeRequestPayload,
	allergies []string,
) ([]models.Recipe, error) {
	if retrievedRecipes, retrieveError := handler.searchSimilarRecipesWithEmbedding(request, ragQueryText, allergies); retrieveError == nil && len(retrievedRecipes) > 0 {
		return retrievedRecipes, nil
	}

	fallbackFilter := repositories.RecipeSearchFilter{
		Meal:              payload.Meal,
		Cuisine:           payload.Cuisine,
		ExcludedAllergens: allergies,
		Page:              1,
		PageSize:          ragRetrievalLimit,
	}
	recipes, _, searchError := handler.nutritionCatalogRepository.SearchAndFilterRecipes(
		request.Context(),
		userID,
		fallbackFilter,
	)
	if searchError != nil {
		return nil, searchError
	}
	return recipes, nil
}

// buildGenerateRecipeRequest assembles the anonymized GenerateRecipeRequest forwarded to py-ai.
func (handler *NutritionRecipeHandler) buildGenerateRecipeRequest(
	userID string,
	profileRecord *models.HealthProfile,
	preferenceRecord *models.NutritionPreference,
	dietaryPreferences []string,
	allergies []string,
	payload GenerateCustomRecipeRequestPayload,
	retrievedRecipes []models.Recipe,
	ingredientCatalog []nutrition.IngredientCatalogEntry,
) *nutrition.GenerateRecipeRequest {
	anonymousID, _ := nutrition.BuildAnonymousRecipeIdentifier(userID)
	userProfile := buildRecipeUserProfile(profileRecord)
	userPreferences := buildRecipeUserPreferences(preferenceRecord, profileRecord, dietaryPreferences, allergies)

	var cuisine *string
	if strings.TrimSpace(payload.Cuisine) != "" {
		cuisineValue := payload.Cuisine
		cuisine = &cuisineValue
	}
	var maxTimeMinutes *int
	if payload.MaxTimeMinutes > 0 {
		timeValue := payload.MaxTimeMinutes
		maxTimeMinutes = &timeValue
	}
	var themePrompt *string
	if strings.TrimSpace(payload.ThemePrompt) != "" {
		themeValue := payload.ThemePrompt
		themePrompt = &themeValue
	}

	return &nutrition.GenerateRecipeRequest{
		AnonymousID:       anonymousID,
		UserProfile:       userProfile,
		UserPreferences:   userPreferences,
		Meal:              payload.Meal,
		Cuisine:           cuisine,
		MaxTimeMinutes:    maxTimeMinutes,
		ThemePrompt:       themePrompt,
		VariationCount:    payload.VariationCount,
		RetrievedRecipes:  buildRetrievedRecipes(retrievedRecipes, ingredientCatalog),
		IngredientCatalog: ingredientCatalog,
		AllowAIProcessing: userProfile.AllowAIProcessing,
	}
}

// saveGeneratedRecipe converts a py-ai GeneratedRecipe into a models.Recipe owned by userID and persists it.
func (handler *NutritionRecipeHandler) saveGeneratedRecipe(
	request *http.Request,
	userID string,
	generated nutrition.GeneratedRecipe,
) (*models.Recipe, error) {
	micronutrients := micronutrientsModelFromMap(generated.Micronutrients)
	resolvedIngredientRows := []models.Ingredient{}
	if ingredientRows, resolveError := handler.resolveIngredientRowsForRecipeIngredients(
		request,
		generatedRecipeIngredientReferences(generated.Ingredients),
	); resolveError == nil {
		resolvedIngredientRows = ingredientRows
	}

	recipeID, _ := generateRandomUUIDv4()
	meal := generated.Meal
	if !isCanonicalMealType(meal) {
		meal = "dinner"
	}

	recipeToSave := &models.Recipe{
		ID:               "rec-" + recipeID,
		OwnerUserID:      &userID,
		Title:            generated.Title,
		Cuisine:          generated.Cuisine,
		Meal:             meal,
		Servings:         resolveGeneratedRecipeServings(generated.Servings),
		Ingredients:      recipeIngredientsFromGenerated(generated.Ingredients),
		Summary:          generated.Summary,
		TimeMinutes:      generated.Time,
		DifficultyLevel:  generated.DifficultyLevel,
		DietaryTags:      generated.DietaryTags,
		Allergens:        generated.Allergens,
		Source:           "ai-generated",
		ImagePath:        generated.Img,
		Preparation:      preparationStepsFromGenerated(generated.Preparation),
		IsVerified:       false,
		ModerationStatus: models.RecipeModerationStatusPending,
		Nutrition: models.NutritionFacts{
			Calories: generated.Nutrition.Calories,
			Carbs:    generated.Nutrition.Carbs,
			Protein:  generated.Nutrition.Protein,
			Fats:     generated.Nutrition.Fats,
		},
		Micronutrients: micronutrients,
		EnhancedNutrition: computeDeterministicEnhancedNutritionForRecipe(
			resolvedIngredientRows,
			generated.Nutrition,
			micronutrients,
		),
	}

	return handler.nutritionCatalogRepository.CreateRecipeForUser(request.Context(), recipeToSave)
}

// resolveGenerateRecipeIngredientCatalog loads the full seeded ingredient catalog when the repository supports
// it so AI-generated ingredients (such as coconut milk, rice, or spices) always resolve to catalog nutrition
// data, falling back to the RAG-retrieved recipe ingredient subset for repositories without list-all support.
func (handler *NutritionRecipeHandler) resolveGenerateRecipeIngredientCatalog(
	request *http.Request,
	retrievedRecipes []models.Recipe,
) ([]nutrition.IngredientCatalogEntry, error) {
	if allIngredientsRepository, supportsAllIngredientsCatalog := handler.nutritionCatalogRepository.(repositories.AllIngredientsCatalogRepository); supportsAllIngredientsCatalog {
		allIngredients, listError := allIngredientsRepository.ListAllIngredients(request.Context())
		if listError != nil {
			return nil, listError
		}
		if len(allIngredients) > 0 {
			return buildIngredientCatalogEntries(allIngredients), nil
		}
	}
	return handler.resolveIngredientCatalogForRecipes(request, retrievedRecipes)
}

// resolveIngredientCatalogForRecipeIngredients resolves catalog entries for the provided ingredient references.
func (handler *NutritionRecipeHandler) resolveIngredientCatalogForRecipeIngredients(
	request *http.Request,
	references []ingredientReference,
) ([]nutrition.IngredientCatalogEntry, error) {
	resolvedRows, resolveError := handler.resolveIngredientRowsForRecipeIngredients(request, references)
	if resolveError != nil {
		return nil, resolveError
	}
	return buildIngredientCatalogEntries(resolvedRows), nil
}

// resolveIngredientRowsForRecipeIngredients resolves catalog Ingredient rows for the provided ingredient
// references by ID and exact label, then enriches unmatched names with fuzzy SearchIngredients matches.
func (handler *NutritionRecipeHandler) resolveIngredientRowsForRecipeIngredients(
	request *http.Request,
	references []ingredientReference,
) ([]models.Ingredient, error) {
	ids := make([]string, 0, len(references))
	labels := make([]string, 0, len(references))
	for _, reference := range references {
		if strings.TrimSpace(reference.ID) != "" {
			ids = append(ids, reference.ID)
		} else if strings.TrimSpace(reference.Name) != "" {
			labels = append(labels, reference.Name)
		}
	}

	ingredients, lookupError := handler.nutritionCatalogRepository.FindIngredientsByIDsOrLabels(
		request.Context(),
		ids,
		labels,
		ragRetrievalLimit*4,
	)
	if lookupError != nil {
		return nil, lookupError
	}
	return handler.enrichRecipeIngredientRowsWithSearchMatches(
		request,
		deduplicateIngredientRows(ingredients),
		references,
	)
}

// enrichRecipeIngredientRowsWithSearchMatches runs a fuzzy SearchIngredients lookup for each reference that did
// not match a resolved catalog row directly and merges the unique matches into the resolved rows.
func (handler *NutritionRecipeHandler) enrichRecipeIngredientRowsWithSearchMatches(
	request *http.Request,
	resolvedIngredients []models.Ingredient,
	references []ingredientReference,
) ([]models.Ingredient, error) {
	enrichedIngredients := resolvedIngredients
	for _, reference := range references {
		searchName := strings.TrimSpace(reference.Name)
		if searchName == "" {
			continue
		}
		if _, directMatchFound := findCatalogIngredientRowMatchingInput(enrichedIngredients, reference.ID, searchName); directMatchFound {
			continue
		}
		searchMatches, _, searchError := handler.nutritionCatalogRepository.SearchIngredients(
			request.Context(),
			searchName,
			"",
			5,
			0,
		)
		if searchError != nil {
			return nil, searchError
		}
		enrichedIngredients = mergeUniqueIngredientRows(enrichedIngredients, searchMatches)
	}
	return enrichedIngredients, nil
}

// alignCustomRecipeIngredientsWithCatalog matches each payload ingredient to a resolved catalog row and fills in
// the matched catalog ID, label (for fuzzy matches), and canonical catalog unit so CalculateNutrition never fails
// with a catalog unit mismatch.
func alignCustomRecipeIngredientsWithCatalog(
	ingredients []CreateCustomRecipeIngredientPayload,
	catalogRows []models.Ingredient,
) []CreateCustomRecipeIngredientPayload {
	alignedIngredients := make([]CreateCustomRecipeIngredientPayload, 0, len(ingredients))
	for _, ingredient := range ingredients {
		matchedRow, matchedRowFound := findCatalogIngredientRowMatchingInput(
			catalogRows,
			dereferenceOptionalString(ingredient.ID),
			ingredient.Name,
		)
		if matchedRowFound {
			if trimmedID := strings.TrimSpace(matchedRow.ID); trimmedID != "" {
				matchedID := trimmedID
				ingredient.ID = &matchedID
			}
		} else if fallbackRow, fallbackMatchFound := findBestCatalogIngredientRowForSearchName(catalogRows, ingredient.Name); fallbackMatchFound {
			matchedRow = fallbackRow
			matchedRowFound = true
			if trimmedID := strings.TrimSpace(matchedRow.ID); trimmedID != "" {
				matchedID := trimmedID
				ingredient.ID = &matchedID
			}
			if trimmedLabel := strings.TrimSpace(matchedRow.Label); trimmedLabel != "" {
				ingredient.Name = trimmedLabel
			}
		}
		if matchedRowFound {
			if canonicalMatchedUnit, unitError := normalizeCanonicalRecipeUnit(matchedRow.Unit); unitError == nil {
				canonicalUnit := canonicalMatchedUnit
				ingredient.Unit = &canonicalUnit
			}
		}
		alignedIngredients = append(alignedIngredients, ingredient)
	}
	return alignedIngredients
}

// resolveIngredientCatalogForRecipes collects ingredient IDs and labels from recipes and resolves their catalog entries.
func (handler *NutritionRecipeHandler) resolveIngredientCatalogForRecipes(
	request *http.Request,
	recipes []models.Recipe,
) ([]nutrition.IngredientCatalogEntry, error) {
	ingredients, resolveError := handler.resolveIngredientRowsForRecipes(request, recipes)
	if resolveError != nil {
		return nil, resolveError
	}
	return buildIngredientCatalogEntries(ingredients), nil
}

// resolveIngredientRowsForRecipes collects ingredient IDs and labels from recipes and resolves their
// deduplicated catalog Ingredient rows (by ID and, when absent, by case-insensitive label).
func (handler *NutritionRecipeHandler) resolveIngredientRowsForRecipes(
	request *http.Request,
	recipes []models.Recipe,
) ([]models.Ingredient, error) {
	ids := make([]string, 0)
	labels := make([]string, 0)
	for _, recipe := range recipes {
		for _, ingredient := range recipe.Ingredients {
			if strings.TrimSpace(ingredient.ID) != "" {
				ids = append(ids, ingredient.ID)
			} else if strings.TrimSpace(ingredient.Name) != "" {
				labels = append(labels, ingredient.Name)
			}
		}
	}

	ingredients, lookupError := handler.nutritionCatalogRepository.FindIngredientsByIDsOrLabels(
		request.Context(),
		ids,
		labels,
		ragRetrievalLimit*4,
	)
	if lookupError != nil {
		return nil, lookupError
	}
	return deduplicateIngredientRows(ingredients), nil
}

// resolveSubstituteIngredientCatalog resolves the recipe's own ingredient rows, then enriches the catalog
// with (a) up to 10 matches per available-ingredient term, (b) up to 25 same-category ingredients of the
// target ingredient, and (c) best-effort allergen-safe pgvector similarity matches for the target and pantry
// terms. It returns the deduplicated enriched catalog entries and the ordered, deduplicated candidate
// ingredient labels (pantry matches first, then target-category matches, then vector matches).
func (handler *NutritionRecipeHandler) resolveSubstituteIngredientCatalog(
	request *http.Request,
	recipeRecord *models.Recipe,
	targetIngredientName string,
	availableIngredients []string,
	allergies []string,
) ([]nutrition.IngredientCatalogEntry, []string, error) {
	recipeIngredientRows, recipeResolveError := handler.resolveIngredientRowsForRecipes(request, []models.Recipe{*recipeRecord})
	if recipeResolveError != nil {
		return nil, nil, recipeResolveError
	}

	enrichedRows := deduplicateIngredientRows(recipeIngredientRows)
	candidateNames := []string{}
	targetCategory := findIngredientCategoryByName(recipeIngredientRows, targetIngredientName)

	for _, pantryTerm := range availableIngredients {
		trimmedTerm := strings.TrimSpace(pantryTerm)
		if trimmedTerm == "" {
			continue
		}
		pantryMatches, _, searchError := handler.nutritionCatalogRepository.SearchIngredients(
			request.Context(),
			trimmedTerm,
			"",
			10,
			0,
		)
		if searchError != nil {
			return nil, nil, searchError
		}
		enrichedRows = mergeUniqueIngredientRows(enrichedRows, pantryMatches)
		candidateNames = appendUniqueIngredientLabels(candidateNames, ingredientLabelsFromRows(pantryMatches))
	}

	if targetCategory != "" {
		categoryMatches, _, categorySearchError := handler.nutritionCatalogRepository.SearchIngredients(
			request.Context(),
			"",
			targetCategory,
			25,
			0,
		)
		if categorySearchError != nil {
			return nil, nil, categorySearchError
		}
		enrichedRows = mergeUniqueIngredientRows(enrichedRows, categoryMatches)
		candidateNames = appendUniqueIngredientLabels(candidateNames, ingredientLabelsFromRows(categoryMatches))
	}

	similarRows := handler.retrieveSimilarSubstituteIngredientRows(
		request,
		targetIngredientName,
		availableIngredients,
		allergies,
	)
	if len(similarRows) > 0 {
		enrichedRows = mergeUniqueIngredientRows(enrichedRows, similarRows)
		candidateNames = appendUniqueIngredientLabels(candidateNames, ingredientLabelsFromRows(similarRows))
	}

	return buildIngredientCatalogEntries(enrichedRows), candidateNames, nil
}

// buildRecipeImagePath renders the seeded SVG image path for a recipe meal type.
func buildRecipeImagePath(meal string) string {
	return "/images/recipes/" + strings.ToLower(strings.TrimSpace(meal)) + ".svg"
}

// isCanonicalMealType reports whether meal is one of breakfast, lunch, dinner, or snack.
func isCanonicalMealType(meal string) bool {
	_, exists := canonicalRecipeMealTypes[strings.ToLower(strings.TrimSpace(meal))]
	return exists
}

// validateAndNormalizeCustomRecipe validates required fields and canonical units for a manual custom recipe.
func validateAndNormalizeCustomRecipe(payload CreateCustomRecipeRequestPayload) (*CreateCustomRecipeRequestPayload, error) {
	normalizedMeal := strings.ToLower(strings.TrimSpace(payload.Meal))
	if !isCanonicalMealType(normalizedMeal) {
		return nil, errors.New("meal must be one of breakfast, lunch, dinner, snack")
	}

	if strings.TrimSpace(payload.Title) == "" {
		return nil, errors.New("title is required")
	}

	if strings.TrimSpace(payload.Cuisine) == "" {
		return nil, errors.New("cuisine is required")
	}

	if payload.Servings < minimumRecipeServings || payload.Servings > maximumRecipeServings {
		return nil, errors.New("servings must be between 1 and 24")
	}

	if payload.Time < minimumRecipeTimeMinutes || payload.Time > maximumRecipeTimeMinutes {
		return nil, errors.New("time must be between 1 and 600 minutes")
	}

	normalizedDifficulty := strings.ToLower(strings.TrimSpace(payload.DifficultyLevel))
	if _, valid := canonicalRecipeDifficultyLevels[normalizedDifficulty]; !valid {
		return nil, errors.New("difficulty_level must be one of easy, medium, hard")
	}

	if len(payload.Ingredients) == 0 {
		return nil, errors.New("at least one ingredient is required")
	}

	normalizedIngredients := make([]CreateCustomRecipeIngredientPayload, 0, len(payload.Ingredients))
	for _, ingredient := range payload.Ingredients {
		if strings.TrimSpace(ingredient.Name) == "" {
			return nil, errors.New("every ingredient must have a non-blank name")
		}
		if !isFinitePositiveQuantity(ingredient.Quantity) {
			return nil, errors.New("every ingredient must have a positive finite quantity")
		}
		unit := "gram"
		if ingredient.Unit != nil && strings.TrimSpace(*ingredient.Unit) != "" {
			resolvedUnit, unitError := normalizeCanonicalRecipeUnit(*ingredient.Unit)
			if unitError != nil {
				return nil, unitError
			}
			unit = resolvedUnit
		}
		ingredient.Unit = &unit
		normalizedIngredients = append(normalizedIngredients, ingredient)
	}
	payload.Ingredients = normalizedIngredients

	normalizedDietaryTags := make([]string, 0, len(payload.DietaryTags))
	for _, rawTag := range payload.DietaryTags {
		trimmedTag := strings.ToLower(strings.TrimSpace(rawTag))
		if trimmedTag == "" {
			continue
		}
		if !models.IsCanonicalDietaryPreferenceSlug(trimmedTag) {
			return nil, fmt.Errorf("unsupported dietary tag %q", rawTag)
		}
		normalizedDietaryTags = append(normalizedDietaryTags, trimmedTag)
	}
	payload.DietaryTags = normalizedDietaryTags

	return &payload, nil
}

// normalizeCanonicalRecipeUnit maps gram/milliliter aliases (g, ml) to canonical units and rejects others.
func normalizeCanonicalRecipeUnit(rawUnit string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(rawUnit)) {
	case "gram", "g":
		return "gram", nil
	case "milliliter", "ml":
		return "milliliter", nil
	default:
		return "", fmt.Errorf("unsupported unit %q; must be gram or milliliter", rawUnit)
	}
}

// isFinitePositiveQuantity reports whether value is a finite number strictly greater than zero.
func isFinitePositiveQuantity(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value > 0
}

// isFinitePositiveServings reports whether servings is finite and within the inclusive [minimum, maximum] range.
func isFinitePositiveServings(servings float64, minimum float64, maximum float64) bool {
	return !math.IsNaN(servings) && !math.IsInf(servings, 0) && servings >= minimum && servings <= maximum
}

// parseOptionalIntQueryParam parses rawValue as an int, returning defaultValue when blank.
func parseOptionalIntQueryParam(rawValue string, defaultValue int) (int, error) {
	trimmedValue := strings.TrimSpace(rawValue)
	if trimmedValue == "" {
		return defaultValue, nil
	}
	parsedValue, parseError := strconv.Atoi(trimmedValue)
	if parseError != nil {
		return 0, parseError
	}
	return parsedValue, nil
}

// parseOptionalFloatQueryParam parses rawValue as a float64, returning nil when blank.
func parseOptionalFloatQueryParam(rawValue string) (*float64, error) {
	trimmedValue := strings.TrimSpace(rawValue)
	if trimmedValue == "" {
		return nil, nil
	}
	parsedValue, parseError := strconv.ParseFloat(trimmedValue, 64)
	if parseError != nil {
		return nil, parseError
	}
	if math.IsNaN(parsedValue) || math.IsInf(parsedValue, 0) {
		return nil, errors.New("value must be finite")
	}
	return &parsedValue, nil
}

// parseBoolQueryParam parses rawValue as a boolean, returning defaultValue when blank or malformed.
func parseBoolQueryParam(rawValue string, defaultValue bool) bool {
	trimmedValue := strings.ToLower(strings.TrimSpace(rawValue))
	if trimmedValue == "" {
		return defaultValue
	}
	parsedValue, parseError := strconv.ParseBool(trimmedValue)
	if parseError != nil {
		return defaultValue
	}
	return parsedValue
}

// parseNonNegativeIntDefault parses rawValue as a non-negative int, returning defaultValue when blank/malformed.
func parseNonNegativeIntDefault(rawValue string, defaultValue int) int {
	parsedValue, parseError := parseOptionalIntQueryParam(rawValue, defaultValue)
	if parseError != nil || parsedValue < 0 {
		return defaultValue
	}
	return parsedValue
}

// splitCommaSeparatedAndNormalize splits a comma-separated string, trimming, lowercasing, and deduplicating entries.
func splitCommaSeparatedAndNormalize(rawValue string) []string {
	trimmedValue := strings.TrimSpace(rawValue)
	if trimmedValue == "" {
		return []string{}
	}
	seen := make(map[string]struct{})
	result := make([]string, 0)
	for _, rawPart := range strings.Split(trimmedValue, ",") {
		part := strings.ToLower(strings.TrimSpace(rawPart))
		if part == "" {
			continue
		}
		if _, exists := seen[part]; exists {
			continue
		}
		seen[part] = struct{}{}
		result = append(result, part)
	}
	return result
}

// validateNutritionRangeBounds rejects negative bounds or min > max for any nutrient pair.
func validateNutritionRangeBounds(filter repositories.RecipeSearchFilter) error {
	if validationError := validateRangePair("calories", filter.MinCalories, filter.MaxCalories); validationError != nil {
		return validationError
	}
	if validationError := validateRangePair("protein", filter.MinProtein, filter.MaxProtein); validationError != nil {
		return validationError
	}
	if validationError := validateRangePair("carbs", filter.MinCarbs, filter.MaxCarbs); validationError != nil {
		return validationError
	}
	if validationError := validateRangePair("fats", filter.MinFats, filter.MaxFats); validationError != nil {
		return validationError
	}
	return validateMicronutrientFilterBounds(filter)
}

// validateMicronutrientFilterBounds rejects negative micronutrient minimum/maximum filter values.
func validateMicronutrientFilterBounds(filter repositories.RecipeSearchFilter) error {
	minimums := map[string]*float64{
		"minVitaminD":   filter.MinVitaminD,
		"minVitaminB12": filter.MinVitaminB12,
		"minVitaminC":   filter.MinVitaminC,
		"minIron":       filter.MinIron,
		"minCalcium":    filter.MinCalcium,
		"minMagnesium":  filter.MinMagnesium,
		"minPotassium":  filter.MinPotassium,
		"minFiber":      filter.MinFiber,
	}
	for fieldName, value := range minimums {
		if value != nil && *value < 0 {
			return fmt.Errorf("%s must not be negative", fieldName)
		}
	}
	if filter.MaxSodium != nil && *filter.MaxSodium < 0 {
		return fmt.Errorf("maxSodium must not be negative")
	}
	return nil
}

// validateRangePair rejects negative values and min > max for a single nutrient dimension.
func validateRangePair(fieldName string, minimum *float64, maximum *float64) error {
	if minimum != nil && *minimum < 0 {
		return fmt.Errorf("%s must not be negative", fieldName)
	}
	if maximum != nil && *maximum < 0 {
		return fmt.Errorf("%s must not be negative", fieldName)
	}
	if minimum != nil && maximum != nil && *minimum > *maximum {
		return fmt.Errorf("min%s must not exceed max%s", fieldName, fieldName)
	}
	return nil
}

// resolveRecipePaginationFromFilter normalizes the filter's page and pageSize for the response.
func resolveRecipePaginationFromFilter(filter repositories.RecipeSearchFilter) (int, int) {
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
	return page, pageSize
}

// ingredientReference captures the ID or name of a recipe ingredient used for catalog resolution.
type ingredientReference struct {
	ID   string
	Name string
}

// recipeIngredientReferences maps request ingredient payloads into catalog lookup references.
func recipeIngredientReferences(ingredients []CreateCustomRecipeIngredientPayload) []ingredientReference {
	references := make([]ingredientReference, 0, len(ingredients))
	for _, ingredient := range ingredients {
		references = append(references, ingredientReference{
			ID:   dereferenceOptionalString(ingredient.ID),
			Name: ingredient.Name,
		})
	}
	return references
}

// generatedRecipeIngredientReferences maps generated ingredient rows into catalog lookup references.
func generatedRecipeIngredientReferences(ingredients []nutrition.GeneratedRecipeIngredient) []ingredientReference {
	references := make([]ingredientReference, 0, len(ingredients))
	for _, ingredient := range ingredients {
		references = append(references, ingredientReference{
			ID:   dereferenceOptionalString(ingredient.ID),
			Name: ingredient.Name,
		})
	}
	return references
}

// recipeIngredientInputsFromPayload converts request ingredient payloads into calculate-nutrition inputs.
func recipeIngredientInputsFromPayload(ingredients []CreateCustomRecipeIngredientPayload) []nutrition.NutritionIngredientInput {
	inputs := make([]nutrition.NutritionIngredientInput, 0, len(ingredients))
	for _, ingredient := range ingredients {
		unit := "gram"
		if ingredient.Unit != nil && strings.TrimSpace(*ingredient.Unit) != "" {
			unit = *ingredient.Unit
		}
		inputs = append(inputs, nutrition.NutritionIngredientInput{
			ID:       ingredient.ID,
			Name:     ingredient.Name,
			Quantity: ingredient.Quantity,
			Unit:     unit,
		})
	}
	return inputs
}

// recipeIngredientsFromPayload converts request ingredient payloads into models.RecipeIngredient rows.
func recipeIngredientsFromPayload(ingredients []CreateCustomRecipeIngredientPayload) []models.RecipeIngredient {
	recipeIngredients := make([]models.RecipeIngredient, 0, len(ingredients))
	for _, ingredient := range ingredients {
		recipeIngredients = append(recipeIngredients, models.RecipeIngredient{
			ID:       dereferenceOptionalString(ingredient.ID),
			Name:     ingredient.Name,
			Quantity: ingredient.Quantity,
		})
	}
	return recipeIngredients
}

// normalizePreparationSteps ensures a non-nil preparation slice.
func normalizePreparationSteps(steps []models.PreparationStep) []models.PreparationStep {
	if steps == nil {
		return []models.PreparationStep{}
	}
	return steps
}

// buildCalculateNutritionRequest assembles the calculate-nutrition request from ingredients, servings, and catalog.
func buildCalculateNutritionRequest(
	ingredients []nutrition.NutritionIngredientInput,
	servings float64,
	ingredientCatalog []nutrition.IngredientCatalogEntry,
) *nutrition.CalculateNutritionRequest {
	if ingredientCatalog == nil {
		ingredientCatalog = []nutrition.IngredientCatalogEntry{}
	}
	return &nutrition.CalculateNutritionRequest{
		Ingredients:           ingredients,
		Servings:              servings,
		IngredientCatalog:     ingredientCatalog,
		AllowLLMOrchestration: true,
	}
}

// buildIngredientCatalogEntries converts catalog Ingredient rows into the stateless py-ai catalog entries.
func buildIngredientCatalogEntries(ingredients []models.Ingredient) []nutrition.IngredientCatalogEntry {
	entries := make([]nutrition.IngredientCatalogEntry, 0, len(ingredients))
	for _, ingredient := range ingredients {
		entries = append(entries, nutrition.IngredientCatalogEntry{
			ID:             ingredient.ID,
			Label:          ingredient.Label,
			Unit:           ingredient.Unit,
			Quantity:       ingredient.Quantity,
			Allergens:      ingredient.Allergens,
			Nutrition:      nutritionValuesFromModel(ingredient.Nutrition),
			Micronutrients: micronutrientMapFromModel(ingredient.Micronutrients),
		})
	}
	return entries
}

// deduplicateIngredientRows returns catalog Ingredient rows deduplicated by ID, preserving first-seen order.
func deduplicateIngredientRows(ingredients []models.Ingredient) []models.Ingredient {
	seen := make(map[string]struct{}, len(ingredients))
	deduplicated := make([]models.Ingredient, 0, len(ingredients))
	for _, ingredient := range ingredients {
		if _, alreadySeen := seen[ingredient.ID]; alreadySeen {
			continue
		}
		seen[ingredient.ID] = struct{}{}
		deduplicated = append(deduplicated, ingredient)
	}
	return deduplicated
}

// mergeUniqueIngredientRows appends additions to existing and deduplicates the combined rows by ID.
func mergeUniqueIngredientRows(existing []models.Ingredient, additions []models.Ingredient) []models.Ingredient {
	return deduplicateIngredientRows(append(existing, additions...))
}

// ingredientLabelsFromRows extracts the non-blank label of every catalog Ingredient row.
func ingredientLabelsFromRows(ingredients []models.Ingredient) []string {
	labels := make([]string, 0, len(ingredients))
	for _, ingredient := range ingredients {
		labels = append(labels, ingredient.Label)
	}
	return labels
}

// appendUniqueIngredientLabels appends non-blank labels to existing, deduplicating case-insensitively while
// preserving first-seen casing and order.
func appendUniqueIngredientLabels(existing []string, additions []string) []string {
	seen := make(map[string]struct{}, len(existing)+len(additions))
	merged := make([]string, 0, len(existing)+len(additions))
	appendLabel := func(rawLabel string) {
		trimmedLabel := strings.TrimSpace(rawLabel)
		if trimmedLabel == "" {
			return
		}
		normalizedKey := strings.ToLower(trimmedLabel)
		if _, alreadyAdded := seen[normalizedKey]; alreadyAdded {
			return
		}
		seen[normalizedKey] = struct{}{}
		merged = append(merged, trimmedLabel)
	}
	for _, label := range existing {
		appendLabel(label)
	}
	for _, label := range additions {
		appendLabel(label)
	}
	return merged
}

// findIngredientCategoryByName returns the category of the ingredient whose label matches targetName
// case-insensitively, or an empty string when no match exists.
func findIngredientCategoryByName(ingredients []models.Ingredient, targetName string) string {
	normalizedTarget := strings.ToLower(strings.TrimSpace(targetName))
	for _, ingredient := range ingredients {
		if strings.ToLower(strings.TrimSpace(ingredient.Label)) == normalizedTarget {
			return ingredient.Category
		}
	}
	return ""
}

// nutritionValuesFromModel converts models.NutritionFacts into nutrition.NutritionValues.
func nutritionValuesFromModel(facts models.NutritionFacts) nutrition.NutritionValues {
	return nutrition.NutritionValues{
		Calories: facts.Calories,
		Carbs:    facts.Carbs,
		Protein:  facts.Protein,
		Fats:     facts.Fats,
	}
}

// micronutrientMapFromModel converts the fixed Micronutrients struct into a canonical snake_case map.
func micronutrientMapFromModel(micronutrients models.Micronutrients) map[string]float64 {
	return map[string]float64{
		"vitamin_d_mcg":   micronutrients.VitaminDMcg,
		"vitamin_b12_mcg": micronutrients.VitaminB12Mcg,
		"vitamin_c_mg":    micronutrients.VitaminCMg,
		"iron_mg":         micronutrients.IronMg,
		"calcium_mg":      micronutrients.CalciumMg,
		"magnesium_mg":    micronutrients.MagnesiumMg,
		"potassium_mg":    micronutrients.PotassiumMg,
		"sodium_mg":       micronutrients.SodiumMg,
		"fiber_g":         micronutrients.FiberG,
	}
}

// micronutrientsModelFromMap maps canonical per-serving micronutrient keys into the fixed Micronutrients model.
func micronutrientsModelFromMap(values map[string]float64) models.Micronutrients {
	return models.Micronutrients{
		VitaminDMcg:   values["vitamin_d_mcg"],
		VitaminB12Mcg: values["vitamin_b12_mcg"],
		VitaminCMg:    values["vitamin_c_mg"],
		IronMg:        values["iron_mg"],
		CalciumMg:     values["calcium_mg"],
		MagnesiumMg:   values["magnesium_mg"],
		PotassiumMg:   values["potassium_mg"],
		SodiumMg:      values["sodium_mg"],
		FiberG:        values["fiber_g"],
	}
}

// computeDeterministicEnhancedNutritionForRecipe derives populated Q5 enhanced nutrition metadata
// deterministically from resolved catalog ingredients, per-serving macros, and per-serving micronutrients.
func computeDeterministicEnhancedNutritionForRecipe(
	ingredientRows []models.Ingredient,
	perServingNutrition nutrition.NutritionValues,
	micronutrients models.Micronutrients,
) models.EnhancedNutrition {
	return models.EnhancedNutrition{
		GlycemicIndex:        computeDeterministicGlycemicIndexForIngredientRows(ingredientRows),
		AntioxidantProfile:   computeDeterministicAntioxidantProfileForRecipe(ingredientRows, micronutrients),
		NutrientDensityScore: computeDeterministicNutrientDensityScoreForRecipe(perServingNutrition, micronutrients),
		ProcessingLevel:      computeDeterministicProcessingLevelForIngredientRows(ingredientRows),
		EnvironmentalImpact:  computeDeterministicEnvironmentalImpactForIngredientRows(ingredientRows),
		SatietyIndex:         computeDeterministicSatietyIndexForRecipe(perServingNutrition, micronutrients),
	}
}

// computeDeterministicGlycemicIndexForIngredientRows estimates glycemic index from ingredient labels/categories.
func computeDeterministicGlycemicIndexForIngredientRows(ingredientRows []models.Ingredient) int {
	glycemicIndex := 45
	for _, ingredientRow := range ingredientRows {
		normalizedLabel := strings.ToLower(strings.TrimSpace(ingredientRow.Label))
		normalizedCategory := strings.ToLower(strings.TrimSpace(ingredientRow.Category))
		if recipeIngredientLabelContainsAnyTerm(normalizedLabel, []string{
			"sugar", "honey", "syrup", "white rice", "jasmine rice", "basmati rice", "flour",
			"bread", "pasta", "pastry", "potato", "banana", "mango", "dates", "raisins", "corn",
		}) {
			glycemicIndex += 6
		} else if recipeIngredientLabelContainsAnyTerm(normalizedLabel, []string{
			"brown rice", "wild rice", "quinoa", "oats", "buckwheat", "lentil", "bean", "chickpea",
			"broccoli", "spinach", "kale", "tofu", "avocado", "olive oil", "chicken", "fish", "egg",
		}) {
			glycemicIndex -= 3
		} else if normalizedCategory == "grains-bakery" {
			glycemicIndex += 2
		}
	}
	return clampInteger(glycemicIndex, 30, 85)
}

// computeDeterministicAntioxidantProfile classifies polyphenols, flavonoids, and carotenoids from ingredients.
func computeDeterministicAntioxidantProfileForRecipe(
	ingredientRows []models.Ingredient,
	micronutrients models.Micronutrients,
) models.AntioxidantProfile {
	produceCount := 0
	for _, ingredientRow := range ingredientRows {
		if strings.EqualFold(strings.TrimSpace(ingredientRow.Category), "produce") {
			produceCount++
		}
	}

	polyphenols := "low"
	if micronutrients.VitaminCMg >= 60 || len(ingredientRows) >= 8 || produceCount >= 4 {
		polyphenols = "high"
	} else if micronutrients.VitaminCMg >= 15 || produceCount >= 1 {
		polyphenols = "medium"
	}

	flavonoids := "low"
	if micronutrients.VitaminCMg >= 40 {
		flavonoids = "high"
	} else if micronutrients.VitaminCMg >= 10 || produceCount >= 1 {
		flavonoids = "medium"
	}

	carotenoids := "low"
	for _, ingredientRow := range ingredientRows {
		normalizedLabel := strings.ToLower(strings.TrimSpace(ingredientRow.Label))
		if recipeIngredientLabelContainsAnyTerm(normalizedLabel, []string{
			"carrot", "sweet potato", "pumpkin", "spinach", "kale", "tomato", "red bell pepper",
		}) {
			carotenoids = "high"
			break
		}
		if recipeIngredientLabelContainsAnyTerm(normalizedLabel, []string{"broccoli", "zucchini", "corn", "peas"}) {
			carotenoids = "medium"
		}
	}

	return models.AntioxidantProfile{
		Polyphenols: polyphenols,
		Flavonoids:  flavonoids,
		Carotenoids: carotenoids,
	}
}

// computeDeterministicNutrientDensityScoreForRecipe computes a bounded 1..10 nutrient density score.
func computeDeterministicNutrientDensityScoreForRecipe(
	perServingNutrition nutrition.NutritionValues,
	micronutrients models.Micronutrients,
) float64 {
	score := 2.0 +
		math.Max(0, micronutrients.FiberG)*0.5 +
		math.Max(0, perServingNutrition.Protein)/8.0 +
		math.Max(0, micronutrients.IronMg)*0.2 +
		math.Max(0, micronutrients.CalciumMg)*0.01
	return math.Round(math.Min(10.0, math.Max(1.0, score))*10) / 10
}

// computeDeterministicProcessingLevelForIngredientRows classifies processing level from ingredient labels/categories.
func computeDeterministicProcessingLevelForIngredientRows(ingredientRows []models.Ingredient) string {
	processingLevel := "minimally processed"
	for _, ingredientRow := range ingredientRows {
		normalizedLabel := strings.ToLower(strings.TrimSpace(ingredientRow.Label))
		normalizedCategory := strings.ToLower(strings.TrimSpace(ingredientRow.Category))
		if recipeIngredientLabelContainsAnyTerm(normalizedLabel, []string{
			"hot dog", "salami", "bacon", "chips", "instant noodles", "pretzels",
			"protein bar", "granola bar", "candy", "soda",
		}) {
			return "ultra-processed"
		}
		if normalizedCategory == "oils-condiments" ||
			normalizedCategory == "frozen-other" ||
			recipeIngredientLabelContainsAnyTerm(normalizedLabel, []string{
				"bread", "pasta", "flour", "sugar", "syrup", "sauce", "canned",
				"smoked", "cheese", "butter", "oil", "vinegar",
			}) {
			processingLevel = "processed"
		}
	}
	return processingLevel
}

// computeDeterministicEnvironmentalImpactForIngredientRows classifies carbon and water impact from ingredients.
func computeDeterministicEnvironmentalImpactForIngredientRows(ingredientRows []models.Ingredient) models.EnvironmentalImpact {
	carbonFootprint := "low"
	waterUsage := "low"
	for _, ingredientRow := range ingredientRows {
		normalizedLabel := strings.ToLower(strings.TrimSpace(ingredientRow.Label))
		if recipeIngredientLabelContainsAnyTerm(normalizedLabel, []string{
			"beef", "lamb", "pork belly", "veal",
		}) {
			carbonFootprint = "high"
			waterUsage = "high"
			continue
		}
		if carbonFootprint != "high" && recipeIngredientLabelContainsAnyTerm(normalizedLabel, []string{
			"chicken", "turkey", "pork", "salmon", "shrimp", "fish", "cheese", "milk",
			"yogurt", "egg", "olive oil", "canola oil", "avocado oil",
		}) {
			carbonFootprint = "medium"
		}
		if waterUsage != "high" && recipeIngredientLabelContainsAnyTerm(normalizedLabel, []string{
			"almond", "walnut", "pecan", "cashew", "rice", "tofu", "chicken", "salmon",
		}) {
			waterUsage = "medium"
		}
	}
	return models.EnvironmentalImpact{
		CarbonFootprint: carbonFootprint,
		WaterUsage:      waterUsage,
	}
}

// computeDeterministicSatietyIndexForRecipe computes a bounded 15..100 satiety index from protein, fiber, and fats.
func computeDeterministicSatietyIndexForRecipe(
	perServingNutrition nutrition.NutritionValues,
	micronutrients models.Micronutrients,
) int {
	rawSatietyScore := 40.0 +
		math.Max(0, perServingNutrition.Protein)*2.2 +
		math.Max(0, micronutrients.FiberG)*6.0 +
		math.Max(0, perServingNutrition.Fats)*0.6
	return clampInteger(int(math.Round(rawSatietyScore)), 15, 100)
}

// recipeIngredientLabelContainsAnyTerm reports whether normalizedLabel contains any lowercase term.
func recipeIngredientLabelContainsAnyTerm(normalizedLabel string, terms []string) bool {
	for _, term := range terms {
		if strings.Contains(normalizedLabel, term) {
			return true
		}
	}
	return false
}

// clampInteger bounds value within the inclusive range [minimum, maximum].
func clampInteger(value int, minimum int, maximum int) int {
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}

// buildRecipeUserProfile builds the anonymized py-ai user profile from a HealthProfile with safe defaults.
func buildRecipeUserProfile(profileRecord *models.HealthProfile) nutrition.RecipeUserProfile {
	bmiValue := 22.0
	age := 30
	gender := "other"
	activityLevel := "moderately_active"
	primaryGoal := "maintain_weight"
	medicalConditions := ""
	allowAIProcessing := true

	if profileRecord != nil {
		if profileRecord.Age > 0 {
			age = profileRecord.Age
		}
		if strings.TrimSpace(profileRecord.Gender) != "" {
			gender = strings.TrimSpace(profileRecord.Gender)
		}
		if strings.TrimSpace(profileRecord.ActivityLevel) != "" {
			activityLevel = strings.TrimSpace(profileRecord.ActivityLevel)
		}
		if strings.TrimSpace(profileRecord.PrimaryGoal) != "" {
			primaryGoal = strings.TrimSpace(profileRecord.PrimaryGoal)
		}
		medicalConditions = strings.TrimSpace(profileRecord.MedicalConditions)
		allowAIProcessing = profileRecord.AllowAIProcessing

		if profileRecord.HeightCm > 0 && profileRecord.CurrentWeightKg > 0 {
			if computedBMI, _, bmiError := health.CalculateAndValidateBMI(profileRecord.CurrentWeightKg, profileRecord.HeightCm); bmiError == nil {
				bmiValue = computedBMI
			}
		}
	}

	return nutrition.RecipeUserProfile{
		BMI:               bmiValue,
		Age:               age,
		Gender:            gender,
		ActivityLevel:     activityLevel,
		PrimaryGoal:       primaryGoal,
		MedicalConditions: medicalConditions,
		AllowAIProcessing: allowAIProcessing,
	}
}

// buildRecipeUserPreferences builds the anonymized py-ai preference block from saved preferences with deterministic defaults.
func buildRecipeUserPreferences(
	preferenceRecord *models.NutritionPreference,
	profileRecord *models.HealthProfile,
	dietaryPreferences []string,
	allergies []string,
) nutrition.RecipeUserPreferences {
	calorieTarget := 2000
	proteinTarget := 100
	carbsTarget := 250
	fatsTarget := 67
	mealsPerDay := 3
	snacksPerDay := 1
	timezone := "UTC"

	if preferenceRecord != nil {
		calorieTarget = preferenceRecord.CalorieTargetKcal
		proteinTarget = preferenceRecord.ProteinTargetG
		carbsTarget = preferenceRecord.CarbsTargetG
		fatsTarget = preferenceRecord.FatsTargetG
		mealsPerDay = preferenceRecord.MealsPerDay
		snacksPerDay = preferenceRecord.SnacksPerDay
		timezone = preferenceRecord.Timezone
	} else {
		defaults := nutrition.CalculateDeterministicNutritionDefaults(profileRecord, dietaryPreferences, "UTC", true)
		if defaults != nil {
			calorieTarget = defaults.CalorieTarget
			proteinTarget = defaults.MacronutrientTargets.Protein
			carbsTarget = defaults.MacronutrientTargets.Carbs
			fatsTarget = defaults.MacronutrientTargets.Fats
			mealsPerDay = defaults.MealsPerDay
			snacksPerDay = defaults.SnacksPerDay
		}
	}

	dislikedIngredients := []string{}
	cuisinePreferences := []string{}
	mealStructure := []string{"breakfast", "lunch", "snack", "dinner"}
	if preferenceRecord != nil {
		dislikedIngredients = unmarshalStringSliceJSON(preferenceRecord.DislikedIngredientsJSON)
		cuisinePreferences = unmarshalStringSliceJSON(preferenceRecord.CuisinePreferencesJSON)
		mealStructure = unmarshalStringSliceJSON(preferenceRecord.MealStructureJSON)
	}

	return nutrition.RecipeUserPreferences{
		Timezone:            timezone,
		DietaryPreferences:  dietaryPreferences,
		Allergies:           allergies,
		DislikedIngredients: dislikedIngredients,
		CuisinePreferences:  cuisinePreferences,
		CalorieTarget:       calorieTarget,
		MacronutrientTargets: &nutrition.MacronutrientTargets{
			Protein: proteinTarget,
			Carbs:   carbsTarget,
			Fats:    fatsTarget,
		},
		MealsPerDay:        mealsPerDay,
		SnacksPerDay:       snacksPerDay,
		MealStructure:      mealStructure,
		PreferredMealTimes: map[string]string{},
	}
}

// buildRecipeRAGQueryText composes the embedding query from meal, cuisine, theme prompt, and dietary preferences.
func buildRecipeRAGQueryText(payload GenerateCustomRecipeRequestPayload, dietaryPreferences []string) string {
	parts := []string{
		strings.TrimSpace(payload.Meal),
		strings.TrimSpace(payload.Cuisine),
		strings.TrimSpace(payload.ThemePrompt),
	}
	parts = append(parts, dietaryPreferences...)

	nonBlank := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			nonBlank = append(nonBlank, strings.TrimSpace(part))
		}
	}
	return strings.Join(nonBlank, " ")
}

// resolveCanonicalUnitFromCatalog looks up an ingredient's canonical unit ("gram" or "milliliter")
// in the resolved ingredient catalog by ID first, then lowercase label, defaulting to "gram".
func resolveCanonicalUnitFromCatalog(
	ingredientID string,
	ingredientName string,
	catalog []nutrition.IngredientCatalogEntry,
) string {
	trimmedID := strings.TrimSpace(ingredientID)
	if trimmedID != "" {
		for _, entry := range catalog {
			if strings.TrimSpace(entry.ID) == trimmedID && strings.TrimSpace(entry.Unit) != "" {
				return entry.Unit
			}
		}
	}
	normalizedName := strings.ToLower(strings.TrimSpace(ingredientName))
	if normalizedName != "" {
		for _, entry := range catalog {
			if strings.ToLower(strings.TrimSpace(entry.Label)) == normalizedName && strings.TrimSpace(entry.Unit) != "" {
				return entry.Unit
			}
		}
	}
	return "gram"
}

// buildRetrievedRecipes converts catalog Recipe rows into the py-ai RetrievedRecipe payload.
func buildRetrievedRecipes(recipes []models.Recipe, catalog []nutrition.IngredientCatalogEntry) []nutrition.RetrievedRecipe {
	retrieved := make([]nutrition.RetrievedRecipe, 0, len(recipes))
	for _, recipe := range recipes {
		ingredients := make([]nutrition.RetrievedRecipeIngredient, 0, len(recipe.Ingredients))
		for _, ingredient := range recipe.Ingredients {
			ingredients = append(ingredients, nutrition.RetrievedRecipeIngredient{
				ID:       optionalStringPointer(ingredient.ID),
				Name:     ingredient.Name,
				Quantity: ingredient.Quantity,
				Unit:     resolveCanonicalUnitFromCatalog(ingredient.ID, ingredient.Name, catalog),
			})
		}

		preparation := make([]nutrition.RetrievedRecipePreparationStep, 0, len(recipe.Preparation))
		for _, step := range recipe.Preparation {
			preparation = append(preparation, nutrition.RetrievedRecipePreparationStep{
				Step:        step.Step,
				Description: step.Description,
				Ingredients: step.Ingredients,
			})
		}

		retrieved = append(retrieved, nutrition.RetrievedRecipe{
			ID:              recipe.ID,
			Title:           recipe.Title,
			Cuisine:         recipe.Cuisine,
			Meal:            recipe.Meal,
			Servings:        float64(recipe.Servings),
			Time:            recipe.TimeMinutes,
			DifficultyLevel: recipe.DifficultyLevel,
			Summary:         recipe.Summary,
			DietaryTags:     recipe.DietaryTags,
			Allergens:       recipe.Allergens,
			Source:          recipe.Source,
			Img:             recipe.ImagePath,
			Ingredients:     ingredients,
			Preparation:     preparation,
			RelevanceScore:  0,
		})
	}
	return retrieved
}

// buildSubstituteIngredientRequest assembles the anonymized SubstituteIngredientRequest for py-ai.
func buildSubstituteIngredientRequest(
	recipeRecord *models.Recipe,
	payload SubstituteRecipeIngredientRequestPayload,
	allergies []string,
	dietaryPreferences []string,
	candidateIngredients []string,
	dislikedIngredients []string,
	ingredientCatalog []nutrition.IngredientCatalogEntry,
) *nutrition.SubstituteIngredientRequest {
	ingredients := make([]nutrition.RetrievedRecipeIngredient, 0, len(recipeRecord.Ingredients))
	for _, ingredient := range recipeRecord.Ingredients {
		ingredients = append(ingredients, nutrition.RetrievedRecipeIngredient{
			ID:       optionalStringPointer(ingredient.ID),
			Name:     ingredient.Name,
			Quantity: ingredient.Quantity,
			Unit:     resolveCanonicalUnitFromCatalog(ingredient.ID, ingredient.Name, ingredientCatalog),
		})
	}

	return &nutrition.SubstituteIngredientRequest{
		RecipeTitle:          recipeRecord.Title,
		Servings:             float64(recipeRecord.Servings),
		Ingredients:          ingredients,
		TargetIngredientName: payload.TargetIngredientName,
		AvailableIngredients: payload.AvailableIngredients,
		CandidateIngredients: candidateIngredients,
		Allergies:            allergies,
		DietaryPreferences:   dietaryPreferences,
		DislikedIngredients:  dislikedIngredients,
		IngredientCatalog:    ingredientCatalog,
		AllowAIProcessing:    true,
	}
}

// scaleRecipeIngredients scales every ingredient quantity by scaleFactor, rounding to 2 decimal places.
func scaleRecipeIngredients(ingredients []models.RecipeIngredient, scaleFactor float64) []models.RecipeIngredient {
	scaled := make([]models.RecipeIngredient, 0, len(ingredients))
	for _, ingredient := range ingredients {
		scaled = append(scaled, models.RecipeIngredient{
			ID:       ingredient.ID,
			Name:     ingredient.Name,
			Quantity: roundToTwoDecimalPlaces(ingredient.Quantity * scaleFactor),
		})
	}
	return scaled
}

// recipeIngredientInputsFromRecipeIngredients converts recipe ingredients into calculate-nutrition inputs,
// resolving each ingredient's canonical unit ("gram" or "milliliter") from the matched catalog entry.
func recipeIngredientInputsFromRecipeIngredients(
	ingredients []models.RecipeIngredient,
	catalog []nutrition.IngredientCatalogEntry,
) []nutrition.NutritionIngredientInput {
	inputs := make([]nutrition.NutritionIngredientInput, 0, len(ingredients))
	for _, ingredient := range ingredients {
		inputs = append(inputs, nutrition.NutritionIngredientInput{
			ID:       optionalStringPointer(ingredient.ID),
			Name:     ingredient.Name,
			Quantity: ingredient.Quantity,
			Unit:     resolveCanonicalUnitFromCatalog(ingredient.ID, ingredient.Name, catalog),
		})
	}
	return inputs
}

// recipeIngredientsFromGenerated converts py-ai generated ingredients into models.RecipeIngredient rows.
func recipeIngredientsFromGenerated(ingredients []nutrition.GeneratedRecipeIngredient) []models.RecipeIngredient {
	recipeIngredients := make([]models.RecipeIngredient, 0, len(ingredients))
	for _, ingredient := range ingredients {
		recipeIngredients = append(recipeIngredients, models.RecipeIngredient{
			ID:       dereferenceOptionalString(ingredient.ID),
			Name:     ingredient.Name,
			Quantity: ingredient.Quantity,
		})
	}
	return recipeIngredients
}

// preparationStepsFromGenerated converts py-ai generated preparation steps into models.PreparationStep rows.
func preparationStepsFromGenerated(steps []nutrition.GeneratedRecipePreparationStep) []models.PreparationStep {
	if steps == nil {
		return []models.PreparationStep{}
	}
	preparation := make([]models.PreparationStep, 0, len(steps))
	for _, step := range steps {
		preparation = append(preparation, models.PreparationStep{
			Step:        step.Step,
			Description: step.Description,
			Ingredients: step.Ingredients,
		})
	}
	return preparation
}

// resolveGeneratedRecipeServings converts a float servings value into a positive int (default 1).
func resolveGeneratedRecipeServings(servings float64) int {
	resolved := int(math.Round(servings))
	if resolved < minimumRecipeServings {
		resolved = minimumRecipeServings
	}
	if resolved > maximumRecipeServings {
		resolved = maximumRecipeServings
	}
	return resolved
}

// roundToTwoDecimalPlaces rounds value to 2 decimal places.
func roundToTwoDecimalPlaces(value float64) float64 {
	return math.Round(value*100) / 100
}

// dereferenceOptionalString returns the pointed-to string or "" when nil.
func dereferenceOptionalString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// optionalStringPointer returns nil for an empty string, otherwise a pointer to value.
func optionalStringPointer(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return &value
}
