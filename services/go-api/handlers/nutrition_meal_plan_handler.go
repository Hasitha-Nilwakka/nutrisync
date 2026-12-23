// This file implements the eleven authenticated Slice 4A meal plan and immutable versioning HTTP handlers:
// list, generate daily/weekly, get detail, delete, regenerate whole plan, regenerate single entry,
// select alternative, swap entries within/across days, manual custom meal via function calling,
// list versions, and non-destructive version restore.
package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"nutrysync/go-api/auth"
	"nutrysync/go-api/models"
	"nutrysync/go-api/nutrition"
	"nutrysync/go-api/repositories"
)

const (
	maximumMealPlanRequestBodyBytes = 2 << 20
	maximumMealPlanRetrievedRecipes = 40
	maximumMealPlanMealStructure    = 10
	maximumMealPlanServings         = 24
	minimumRegenerateTargetCalories = 50
	maximumRegenerateTargetCalories = 6000
)

// MealPlanDetailResponse is the full meal plan response including its current active entries.
type MealPlanDetailResponse struct {
	models.MealPlan
	Entries         []models.MealPlanEntry   `json:"entries"`
	EnhancedMetrics *MealPlanEnhancedMetrics `json:"enhancedMetrics,omitempty"`
}

// MealPlanEnhancedMetrics is the Q5 deterministic quality breakdown attached to a meal plan detail response.
type MealPlanEnhancedMetrics struct {
	NutritionalBalanceScore float64                       `json:"nutritional_balance_score"`
	DiversityIndex          float64                       `json:"diversity_index"`
	MicronutrientCoverage   MealPlanMicronutrientCoverage `json:"micronutrient_coverage"`
	WeeklyTrends            MealPlanWeeklyTrends          `json:"weekly_trends"`
	SustainabilityMetrics   MealPlanSustainabilityMetrics `json:"sustainability_metrics"`
}

// MealPlanMicronutrientCoverage summarizes micronutrient RDA coverage across the plan's entries.
type MealPlanMicronutrientCoverage struct {
	Percentage   int      `json:"percentage"`
	Deficiencies []string `json:"deficiencies"`
	Excess       []string `json:"excess"`
}

// MealPlanWeeklyTrends describes macro consistency and fiber/sugar directionality across the plan days.
type MealPlanWeeklyTrends struct {
	ProteinConsistency string `json:"protein_consistency"`
	FiberTrend         string `json:"fiber_trend"`
	SugarTrend         string `json:"sugar_trend"`
}

// MealPlanSustainabilityMetrics estimates the plant-to-animal ratio and seasonal produce share.
type MealPlanSustainabilityMetrics struct {
	PlantToAnimalRatio           float64 `json:"plant_to_animal_ratio"`
	SeasonalIngredientPercentage int     `json:"seasonal_ingredient_percentage"`
}

// MealPlanVersionSummaryResponse is the compact version history item returned by GET versions.
type MealPlanVersionSummaryResponse struct {
	VersionNumber int       `json:"versionNumber"`
	ChangeReason  string    `json:"changeReason"`
	CreatedAt     time.Time `json:"createdAt"`
}

// GenerateMealPlanRequestPayload is the request body for POST /api/nutrition/meal-plans/generate.
type GenerateMealPlanRequestPayload struct {
	Title         string   `json:"title"`
	Duration      string   `json:"duration"`
	StartDate     string   `json:"startDate"`
	MealsPerDay   *int     `json:"mealsPerDay"`
	SnacksPerDay  *int     `json:"snacksPerDay"`
	MealStructure []string `json:"mealStructure"`
}

// SwapMealPlanEntriesRequestPayload is the request body for POST /api/nutrition/meal-plans/{id}/entries/swap.
type SwapMealPlanEntriesRequestPayload struct {
	EntryIDOne string `json:"entryIdA"`
	EntryIDTwo string `json:"entryIdB"`
}

// SelectMealPlanAlternativeRequestPayload is the request body for POST .../select-alternative.
type SelectMealPlanAlternativeRequestPayload struct {
	AlternativeRecipeID string `json:"alternativeRecipeId"`
}

// ManualMealPlanIngredientPayload is one ingredient line in a manually added custom meal.
type ManualMealPlanIngredientPayload struct {
	ID       *string `json:"id,omitempty"`
	Name     string  `json:"name"`
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit"`
}

// AddManualMealPlanEntryRequestPayload is the request body for POST /api/nutrition/meal-plans/{id}/entries.
type AddManualMealPlanEntryRequestPayload struct {
	DayDate       string                            `json:"dayDate"`
	MealType      string                            `json:"mealType"`
	ScheduledTime string                            `json:"scheduledTime"`
	Title         string                            `json:"title"`
	Servings      float64                           `json:"servings"`
	Ingredients   []ManualMealPlanIngredientPayload `json:"ingredients"`
}

// NutritionMealPlanHandler coordinates authenticated meal plan, entry mutation, and versioning endpoints.
type NutritionMealPlanHandler struct {
	mealPlanRepository            repositories.MealPlanRepository
	nutritionCatalogRepository    repositories.NutritionCatalogRepository
	healthProfileRepository       repositories.HealthProfileRepository
	nutritionPreferenceRepository repositories.NutritionPreferenceRepository
	sessionRepository             repositories.UserSessionRepository
	nutritionCommunityRepository  repositories.NutritionCommunityRepository
	recipeAIClient                nutrition.RecipeAIClient
	mealPlanAIClient              nutrition.MealPlanAIClient
	embeddingClient               nutrition.NutritionEmbeddingClient
	jwtSecret                     string
}

// NewNutritionMealPlanHandler constructs a NutritionMealPlanHandler after validating required dependencies.
func NewNutritionMealPlanHandler(
	mealPlanRepository repositories.MealPlanRepository,
	nutritionCatalogRepository repositories.NutritionCatalogRepository,
	healthProfileRepository repositories.HealthProfileRepository,
	nutritionPreferenceRepository repositories.NutritionPreferenceRepository,
	sessionRepository repositories.UserSessionRepository,
	jwtSecret string,
	recipeAIClient nutrition.RecipeAIClient,
	mealPlanAIClient nutrition.MealPlanAIClient,
) (*NutritionMealPlanHandler, error) {
	if mealPlanRepository == nil {
		return nil, errors.New("meal plan repository must not be nil")
	}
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

	resolvedRecipeAIClient := recipeAIClient
	if resolvedRecipeAIClient == nil {
		resolvedRecipeAIClient = nutrition.NewHTTPRecipeAIClient("", nil)
	}
	resolvedMealPlanAIClient := mealPlanAIClient
	if resolvedMealPlanAIClient == nil {
		resolvedMealPlanAIClient = nutrition.NewHTTPMealPlanAIClient("", nil)
	}

	return &NutritionMealPlanHandler{
		mealPlanRepository:            mealPlanRepository,
		nutritionCatalogRepository:    nutritionCatalogRepository,
		healthProfileRepository:       healthProfileRepository,
		nutritionPreferenceRepository: nutritionPreferenceRepository,
		sessionRepository:             sessionRepository,
		recipeAIClient:                resolvedRecipeAIClient,
		mealPlanAIClient:              resolvedMealPlanAIClient,
		embeddingClient:               nutrition.NewHTTPNutritionEmbeddingClient("", nil),
		jwtSecret:                     trimmedJWTSecret,
	}, nil
}

// SetEmbeddingClient overrides the py-ai embedding client used for meal plan RAG recipe retrieval.
func (handler *NutritionMealPlanHandler) SetEmbeddingClient(embeddingClient nutrition.NutritionEmbeddingClient) {
	if embeddingClient != nil {
		handler.embeddingClient = embeddingClient
	}
}

// SetNutritionCommunityRepository injects the community repository used for Q2 preference history and feedback events.
func (handler *NutritionMealPlanHandler) SetNutritionCommunityRepository(communityRepository repositories.NutritionCommunityRepository) {
	if communityRepository != nil {
		handler.nutritionCommunityRepository = communityRepository
	}
}

// authenticateSessionFromRequest validates the access_token cookie and returns the active session.
func (handler *NutritionMealPlanHandler) authenticateSessionFromRequest(request *http.Request) (*models.Session, error) {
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

// HandleListMealPlans handles GET /api/nutrition/meal-plans for the authenticated user.
func (handler *NutritionMealPlanHandler) HandleListMealPlans(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	plans, listError := handler.mealPlanRepository.ListMealPlansByUserID(request.Context(), sessionRecord.UserID)
	if listError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to list meal plans")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusOK, plans)
}

// HandleGenerateMealPlan handles POST /api/nutrition/meal-plans/generate for daily or weekly plans.
func (handler *NutritionMealPlanHandler) HandleGenerateMealPlan(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumMealPlanRequestBodyBytes)
	var payload GenerateMealPlanRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}

	normalizedDuration := strings.ToLower(strings.TrimSpace(payload.Duration))
	if normalizedDuration != "daily" && normalizedDuration != "weekly" {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "duration must be daily or weekly")
		return
	}
	startDateText, startDate, dateError := parseMealPlanISO8601Date(payload.StartDate)
	if dateError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "startDate must be an ISO 8601 YYYY-MM-DD date")
		return
	}
	if payload.MealsPerDay != nil && (*payload.MealsPerDay < 1 || *payload.MealsPerDay > 6) {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "mealsPerDay must be between 1 and 6")
		return
	}
	if payload.SnacksPerDay != nil && (*payload.SnacksPerDay < 0 || *payload.SnacksPerDay > 4) {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "snacksPerDay must be between 0 and 4")
		return
	}
	normalizedMealStructure, structureError := normalizeMealPlanMealStructure(payload.MealStructure)
	if structureError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, structureError.Error())
		return
	}

	profileRecord, _ := handler.healthProfileRepository.FindHealthProfileByUserID(request.Context(), sessionRecord.UserID)
	preferenceRecord, _ := handler.nutritionPreferenceRepository.FindNutritionPreferenceByUserID(request.Context(), sessionRecord.UserID)
	if startDateText < resolveMealPlanLocalDateString(resolveUserNutritionLocation(preferenceRecord), time.Now()) {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "startDate cannot be in the past")
		return
	}
	dietaryPreferences, allergies := resolveMealPlanUserDietaryPreferencesAndAllergies(profileRecord, preferenceRecord)

	userProfile := buildRecipeUserProfile(profileRecord)
	userPreferences := buildRecipeUserPreferences(preferenceRecord, profileRecord, dietaryPreferences, allergies)
	if payload.MealsPerDay != nil {
		userPreferences.MealsPerDay = *payload.MealsPerDay
	}
	if payload.SnacksPerDay != nil {
		userPreferences.SnacksPerDay = *payload.SnacksPerDay
	}
	if len(normalizedMealStructure) > 0 {
		userPreferences.MealStructure = normalizedMealStructure
	}

	ragQueryText := buildMealPlanRAGQueryText(normalizedDuration, dietaryPreferences, userProfile.PrimaryGoal, userPreferences)
	candidateRecipes, retrievalError := handler.retrieveMealPlanCandidateRecipes(request, sessionRecord.UserID, ragQueryText, allergies)
	if retrievalError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to retrieve recipe candidates")
		return
	}
	if len(candidateRecipes) == 0 {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "No suitable recipes available for meal plan generation")
		return
	}

	ingredientCatalog, catalogError := handler.resolveMealPlanIngredientCatalogForRecipes(request, candidateRecipes)
	if catalogError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to resolve ingredient catalog")
		return
	}

	anonymousID, _ := nutrition.BuildAnonymousMealPlanIdentifier(sessionRecord.UserID)
	preferenceHistorySummary := handler.buildPreferenceHistorySummary(request, sessionRecord.UserID)
	generateRequest := &nutrition.GenerateMealPlanRequest{
		AnonymousID:              anonymousID,
		UserProfile:              userProfile,
		UserPreferences:          userPreferences,
		Duration:                 normalizedDuration,
		StartDate:                startDateText,
		RetrievedRecipes:         buildMealPlanRetrievedRecipes(candidateRecipes, ingredientCatalog),
		IngredientCatalog:        ingredientCatalog,
		PreferenceHistorySummary: preferenceHistorySummary,
	}

	generateResponse, generateError := handler.mealPlanAIClient.GenerateMealPlan(request.Context(), generateRequest)
	if generateError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to generate meal plan")
		return
	}

	planID, uuidError := generateRandomUUIDv4()
	if uuidError != nil || strings.TrimSpace(planID) == "" {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to create meal plan identifier")
		return
	}
	endDateText := strings.TrimSpace(generateResponse.EndDate)
	if endDateText == "" {
		endDateText = computeMealPlanEndDate(startDate, normalizedDuration)
	}

	entries := buildMealPlanEntriesFromGenerateResponse(planID, generateResponse, ingredientCatalog, userPreferences)
	dailyTotalsJSON := computeMealPlanDailyTotalsJSON(entries)
	title := strings.TrimSpace(payload.Title)
	if title == "" {
		if normalizedDuration == "weekly" {
			title = "Weekly Meal Plan"
		} else {
			title = "Daily Meal Plan"
		}
	}

	planToCreate := &models.MealPlan{
		ID:                      planID,
		UserID:                  sessionRecord.UserID,
		Title:                   title,
		Duration:                normalizedDuration,
		StartDate:               startDateText,
		EndDate:                 endDateText,
		CurrentVersion:          1,
		Status:                  "active",
		PreferencesSnapshotJSON: marshalMealPlanJSONValue(userPreferences, "{}"),
		DailyTotalsJSON:         dailyTotalsJSON,
		AIStrategySummary:       generateResponse.StrategySummary,
		PipelineStepsJSON:       marshalMealPlanJSONValue(generateResponse.PipelineSteps, "[]"),
		FallbackUsed:            generateResponse.FallbackUsed,
	}

	if _, createError := handler.mealPlanRepository.CreateMealPlanWithInitialVersion(
		request.Context(),
		planToCreate,
		entries,
		"Initial meal plan generation",
	); createError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to save meal plan")
		return
	}

	detailResponse, detailError := handler.loadMealPlanDetailResponse(request, sessionRecord.UserID, planID)
	if detailError != nil || detailResponse == nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusCreated, detailResponse)
}

// HandleGetMealPlanByID handles GET /api/nutrition/meal-plans/{id}.
func (handler *NutritionMealPlanHandler) HandleGetMealPlanByID(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	detailResponse, detailError := handler.loadMealPlanDetailResponse(request, sessionRecord.UserID, request.PathValue("id"))
	if detailError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	if detailResponse == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan not found")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusOK, detailResponse)
}

// HandleDeleteMealPlan handles DELETE /api/nutrition/meal-plans/{id}.
func (handler *NutritionMealPlanHandler) HandleDeleteMealPlan(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodDelete {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	deleted, deleteError := handler.mealPlanRepository.DeleteMealPlanForUser(request.Context(), sessionRecord.UserID, request.PathValue("id"))
	if deleteError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to delete meal plan")
		return
	}
	if !deleted {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan not found")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusOK, map[string]string{"message": "Meal plan deleted"})
}

// HandleRegenerateMealPlan handles POST /api/nutrition/meal-plans/{id}/regenerate (whole plan).
func (handler *NutritionMealPlanHandler) HandleRegenerateMealPlan(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	planRecord, entries, lookupError := handler.mealPlanRepository.FindMealPlanWithEntriesByIDForUser(
		request.Context(), request.PathValue("id"), sessionRecord.UserID,
	)
	if lookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	if planRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan not found")
		return
	}
	if len(entries) == 0 {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Meal plan has no entries to regenerate")
		return
	}

	profileRecord, _ := handler.healthProfileRepository.FindHealthProfileByUserID(request.Context(), sessionRecord.UserID)
	preferenceRecord, _ := handler.nutritionPreferenceRepository.FindNutritionPreferenceByUserID(request.Context(), sessionRecord.UserID)
	dietaryPreferences, allergies := resolveMealPlanUserDietaryPreferencesAndAllergies(profileRecord, preferenceRecord)
	userProfile := buildRecipeUserProfile(profileRecord)
	userPreferences := buildRecipeUserPreferences(preferenceRecord, profileRecord, dietaryPreferences, allergies)

	candidateRecipes, retrievalError := handler.retrieveMealPlanCandidateRecipes(
		request, sessionRecord.UserID,
		buildMealPlanRAGQueryText(planRecord.Duration, dietaryPreferences, userProfile.PrimaryGoal, userPreferences),
		allergies,
	)
	if retrievalError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to retrieve recipe candidates")
		return
	}
	if len(candidateRecipes) == 0 {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "No suitable recipes available for meal plan generation")
		return
	}
	ingredientCatalog, catalogError := handler.resolveMealPlanIngredientCatalogForRecipes(request, candidateRecipes)
	if catalogError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to resolve ingredient catalog")
		return
	}
	retrievedRecipes := buildMealPlanRetrievedRecipes(candidateRecipes, ingredientCatalog)

	for index := range entries {
		regenerateRequest := buildRegenerateMealSlotRequest(
			entries[index], userProfile, userPreferences, retrievedRecipes, ingredientCatalog,
		)
		regeneratedSlot, regenerateError := handler.mealPlanAIClient.RegenerateMealSlot(request.Context(), regenerateRequest)
		if regenerateError != nil {
			writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to regenerate meal plan")
			return
		}
		applyGeneratedMealSlotToEntry(&entries[index], regeneratedSlot, ingredientCatalog)
	}

	dailyTotalsJSON := computeMealPlanDailyTotalsJSON(entries)
	if _, replaceError := handler.mealPlanRepository.ReplaceMealPlanEntriesAsNewVersion(
		request.Context(), sessionRecord.UserID, planRecord.ID, entries,
		dailyTotalsJSON, planRecord.AIStrategySummary, planRecord.PipelineStepsJSON,
		"Regenerated meal plan",
	); replaceError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to save regenerated meal plan")
		return
	}
	recordNutritionFeedbackEventBestEffort(
		request.Context(), handler.nutritionCommunityRepository, sessionRecord.UserID,
		models.NutritionFeedbackEventTypeRegenerate, planRecord.Title, "",
	)

	detailResponse, detailError := handler.loadMealPlanDetailResponse(request, sessionRecord.UserID, planRecord.ID)
	if detailError != nil || detailResponse == nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusOK, detailResponse)
}

// HandleRegenerateMealPlanEntry handles POST /api/nutrition/meal-plans/{id}/entries/{entryId}/regenerate.
func (handler *NutritionMealPlanHandler) HandleRegenerateMealPlanEntry(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	planRecord, entries, lookupError := handler.mealPlanRepository.FindMealPlanWithEntriesByIDForUser(
		request.Context(), request.PathValue("id"), sessionRecord.UserID,
	)
	if lookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	if planRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan not found")
		return
	}
	entryIndex := findMealPlanEntryIndexByID(entries, request.PathValue("entryId"))
	if entryIndex < 0 {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan entry not found")
		return
	}

	profileRecord, _ := handler.healthProfileRepository.FindHealthProfileByUserID(request.Context(), sessionRecord.UserID)
	preferenceRecord, _ := handler.nutritionPreferenceRepository.FindNutritionPreferenceByUserID(request.Context(), sessionRecord.UserID)
	dietaryPreferences, allergies := resolveMealPlanUserDietaryPreferencesAndAllergies(profileRecord, preferenceRecord)
	userProfile := buildRecipeUserProfile(profileRecord)
	userPreferences := buildRecipeUserPreferences(preferenceRecord, profileRecord, dietaryPreferences, allergies)

	candidateRecipes, retrievalError := handler.retrieveMealPlanCandidateRecipes(
		request, sessionRecord.UserID,
		buildMealPlanRAGQueryText(planRecord.Duration, dietaryPreferences, userProfile.PrimaryGoal, userPreferences),
		allergies,
	)
	if retrievalError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to retrieve recipe candidates")
		return
	}
	if len(candidateRecipes) == 0 {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "No suitable recipes available for meal regeneration")
		return
	}
	ingredientCatalog, catalogError := handler.resolveMealPlanIngredientCatalogForRecipes(request, candidateRecipes)
	if catalogError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to resolve ingredient catalog")
		return
	}

	regenerateRequest := buildRegenerateMealSlotRequest(
		entries[entryIndex], userProfile, userPreferences,
		buildMealPlanRetrievedRecipes(candidateRecipes, ingredientCatalog), ingredientCatalog,
	)
	regeneratedSlot, regenerateError := handler.mealPlanAIClient.RegenerateMealSlot(request.Context(), regenerateRequest)
	if regenerateError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to regenerate meal entry")
		return
	}
	previousTitle := strings.TrimSpace(entries[entryIndex].Title)
	previousMealType := strings.TrimSpace(entries[entryIndex].MealType)
	applyGeneratedMealSlotToEntry(&entries[entryIndex], regeneratedSlot, ingredientCatalog)

	dailyTotalsJSON := computeMealPlanDailyTotalsJSON(entries)
	if _, replaceError := handler.mealPlanRepository.ReplaceMealPlanEntriesAsNewVersion(
		request.Context(), sessionRecord.UserID, planRecord.ID, entries,
		dailyTotalsJSON, planRecord.AIStrategySummary, planRecord.PipelineStepsJSON,
		"Regenerated meal entry",
	); replaceError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to save regenerated meal entry")
		return
	}
	regeneratedEntity := previousTitle
	regeneratedSummary := previousMealType
	if regeneratedEntity == "" {
		regeneratedEntity = previousMealType
		regeneratedSummary = ""
	}
	recordNutritionFeedbackEventBestEffort(
		request.Context(), handler.nutritionCommunityRepository, sessionRecord.UserID,
		models.NutritionFeedbackEventTypeRegenerate, regeneratedEntity, regeneratedSummary,
	)
	detailResponse, detailError := handler.loadMealPlanDetailResponse(request, sessionRecord.UserID, planRecord.ID)
	if detailError != nil || detailResponse == nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusOK, detailResponse)
}

// HandleSelectMealPlanAlternative handles POST .../entries/{entryId}/select-alternative.
func (handler *NutritionMealPlanHandler) HandleSelectMealPlanAlternative(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	planRecord, entries, lookupError := handler.mealPlanRepository.FindMealPlanWithEntriesByIDForUser(
		request.Context(), request.PathValue("id"), sessionRecord.UserID,
	)
	if lookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	if planRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan not found")
		return
	}
	entryIndex := findMealPlanEntryIndexByID(entries, request.PathValue("entryId"))
	if entryIndex < 0 {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan entry not found")
		return
	}

	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumMealPlanRequestBodyBytes)
	var payload SelectMealPlanAlternativeRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}
	alternativeRecipeID := strings.TrimSpace(payload.AlternativeRecipeID)
	if alternativeRecipeID == "" {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "alternativeRecipeId is required")
		return
	}

	targetEntry := &entries[entryIndex]
	alternatives := handler.resolveMealPlanAlternativesWithCatalogTitles(
		request, sessionRecord.UserID, parseMealPlanAlternativesJSON(targetEntry.AlternativesJSON),
	)
	alternativeIndex := findMealPlanAlternativeIndexByRecipeID(alternatives, alternativeRecipeID)
	alternativeRecipe, recipeLookupError := handler.nutritionCatalogRepository.FindRecipeByIDForUser(
		request.Context(), alternativeRecipeID, sessionRecord.UserID,
	)
	if recipeLookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load alternative recipe")
		return
	}
	if alternativeRecipe == nil && alternativeIndex < 0 {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Alternative recipe not found")
		return
	}

	previousAlternative := buildMealPlanAlternativeFromEntry(*targetEntry)
	if alternativeRecipe != nil {
		recipeCatalog, catalogError := handler.resolveMealPlanIngredientCatalogForRecipes(request, []models.Recipe{*alternativeRecipe})
		if catalogError != nil {
			writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to resolve ingredient catalog")
			return
		}
		ingredients := buildMealPlanIngredientsFromRecipe(alternativeRecipe.Ingredients, recipeCatalog)
		servings := float64(alternativeRecipe.Servings)
		if servings <= 0 {
			servings = 1
		}
		targetEntry.RecipeID = optionalStringPointer(alternativeRecipe.ID)
		targetEntry.Title = alternativeRecipe.Title
		targetEntry.Cuisine = alternativeRecipe.Cuisine
		targetEntry.Servings = servings
		targetEntry.TimeMinutes = alternativeRecipe.TimeMinutes
		targetEntry.DifficultyLevel = alternativeRecipe.DifficultyLevel
		targetEntry.Summary = alternativeRecipe.Summary
		targetEntry.DietaryTagsJSON = marshalStringSliceJSON(alternativeRecipe.DietaryTags)
		targetEntry.AllergensJSON = marshalStringSliceJSON(alternativeRecipe.Allergens)
		targetEntry.ImagePath = alternativeRecipe.ImagePath
		targetEntry.IngredientsJSON = marshalMealPlanJSONValue(ingredients, "[]")
		targetEntry.PreparationJSON = marshalMealPlanJSONValue(alternativeRecipe.Preparation, "[]")
		targetEntry.NutritionJSON = marshalMealPlanJSONValue(alternativeRecipe.Nutrition, "{}")
		targetEntry.MicronutrientsJSON = marshalMealPlanJSONValue(map[string]float64{}, "{}")
	} else {
		chosenAlternative := alternatives[alternativeIndex]
		servings := chosenAlternative.Servings
		if servings <= 0 {
			servings = 1
		}
		targetEntry.RecipeID = optionalStringPointer(chosenAlternative.RecipeID)
		targetEntry.Title = chosenAlternative.Title
		targetEntry.Cuisine = chosenAlternative.Cuisine
		targetEntry.Servings = servings
		targetEntry.TimeMinutes = chosenAlternative.TimeMinutes
		targetEntry.DifficultyLevel = chosenAlternative.DifficultyLevel
		targetEntry.Summary = chosenAlternative.Summary
		targetEntry.DietaryTagsJSON = marshalStringSliceJSON(chosenAlternative.DietaryTags)
		targetEntry.AllergensJSON = marshalStringSliceJSON(chosenAlternative.Allergens)
		targetEntry.ImagePath = chosenAlternative.Img
		targetEntry.IngredientsJSON = marshalMealPlanJSONValue(nonNilMealPlanIngredients(chosenAlternative.Ingredients), "[]")
		targetEntry.PreparationJSON = marshalMealPlanJSONValue(chosenAlternative.Preparation, "[]")
		targetEntry.NutritionJSON = marshalMealPlanJSONValue(chosenAlternative.Nutrition, "{}")
		targetEntry.MicronutrientsJSON = marshalMealPlanJSONValue(nonNilFloatMap(chosenAlternative.Micronutrients), "{}")
	}
	targetEntry.IsManual = false

	remainingAlternatives := make([]models.MealPlanAlternative, 0, len(alternatives)+1)
	for index, alternative := range alternatives {
		if index == alternativeIndex || strings.EqualFold(strings.TrimSpace(alternative.RecipeID), alternativeRecipeID) {
			continue
		}
		remainingAlternatives = append(remainingAlternatives, alternative)
	}
	remainingAlternatives = append(remainingAlternatives, previousAlternative)
	remainingAlternatives = handler.resolveMealPlanAlternativesWithCatalogTitles(
		request, sessionRecord.UserID, remainingAlternatives,
	)
	remainingAlternatives = filterDistinctMealPlanAlternativesForEntry(
		remainingAlternatives, *targetEntry,
	)
	targetEntry.AlternativesJSON = marshalMealPlanJSONValue(remainingAlternatives, "[]")

	dailyTotalsJSON := computeMealPlanDailyTotalsJSON(entries)
	if _, replaceError := handler.mealPlanRepository.ReplaceMealPlanEntriesAsNewVersion(
		request.Context(), sessionRecord.UserID, planRecord.ID, entries,
		dailyTotalsJSON, planRecord.AIStrategySummary, planRecord.PipelineStepsJSON,
		"Selected alternative meal",
	); replaceError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to save alternative selection")
		return
	}
	selectedAlternativeLabel := strings.TrimSpace(targetEntry.Title)
	if selectedAlternativeLabel == "" {
		selectedAlternativeLabel = alternativeRecipeID
	}
	recordNutritionFeedbackEventBestEffort(
		request.Context(), handler.nutritionCommunityRepository, sessionRecord.UserID,
		models.NutritionFeedbackEventTypeSelectAlternative, selectedAlternativeLabel, "",
	)
	detailResponse, detailError := handler.loadMealPlanDetailResponse(request, sessionRecord.UserID, planRecord.ID)
	if detailError != nil || detailResponse == nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusOK, detailResponse)
}

// HandleSwapMealPlanEntries handles POST .../entries/swap within the same day or across days.
func (handler *NutritionMealPlanHandler) HandleSwapMealPlanEntries(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	planRecord, entries, lookupError := handler.mealPlanRepository.FindMealPlanWithEntriesByIDForUser(
		request.Context(), request.PathValue("id"), sessionRecord.UserID,
	)
	if lookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	if planRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan not found")
		return
	}

	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumMealPlanRequestBodyBytes)
	var payload SwapMealPlanEntriesRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}
	entryIDOne := strings.TrimSpace(payload.EntryIDOne)
	entryIDTwo := strings.TrimSpace(payload.EntryIDTwo)
	if entryIDOne == "" || entryIDTwo == "" {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "entryIdA and entryIdB are required")
		return
	}
	if entryIDOne == entryIDTwo {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "entryIdA and entryIdB must be different entries")
		return
	}
	indexOne := findMealPlanEntryIndexByID(entries, entryIDOne)
	indexTwo := findMealPlanEntryIndexByID(entries, entryIDTwo)
	if indexOne < 0 || indexTwo < 0 {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan entry not found")
		return
	}

	swapMealPlanEntryContent(&entries[indexOne], &entries[indexTwo])

	dailyTotalsJSON := computeMealPlanDailyTotalsJSON(entries)
	if _, replaceError := handler.mealPlanRepository.ReplaceMealPlanEntriesAsNewVersion(
		request.Context(), sessionRecord.UserID, planRecord.ID, entries,
		dailyTotalsJSON, planRecord.AIStrategySummary, planRecord.PipelineStepsJSON,
		"Swapped meals",
	); replaceError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to save swapped meals")
		return
	}
	swappedFirstTitle := strings.TrimSpace(entries[indexOne].Title)
	swappedSecondTitle := strings.TrimSpace(entries[indexTwo].Title)
	if swappedFirstTitle == "" {
		swappedFirstTitle = planRecord.Title
	}
	recordNutritionFeedbackEventBestEffort(
		request.Context(), handler.nutritionCommunityRepository, sessionRecord.UserID,
		models.NutritionFeedbackEventTypeSwap, swappedFirstTitle, swappedSecondTitle,
	)
	detailResponse, detailError := handler.loadMealPlanDetailResponse(request, sessionRecord.UserID, planRecord.ID)
	if detailError != nil || detailResponse == nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusOK, detailResponse)
}

// HandleAddManualMealPlanEntry handles POST /api/nutrition/meal-plans/{id}/entries.
func (handler *NutritionMealPlanHandler) HandleAddManualMealPlanEntry(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	planRecord, entries, lookupError := handler.mealPlanRepository.FindMealPlanWithEntriesByIDForUser(
		request.Context(), request.PathValue("id"), sessionRecord.UserID,
	)
	if lookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	if planRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan not found")
		return
	}

	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumMealPlanRequestBodyBytes)
	var payload AddManualMealPlanEntryRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}

	dayDateText, _, dateError := parseMealPlanISO8601Date(payload.DayDate)
	if dateError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "dayDate must be an ISO 8601 YYYY-MM-DD date")
		return
	}
	normalizedMealType := strings.ToLower(strings.TrimSpace(payload.MealType))
	if !isCanonicalMealType(normalizedMealType) {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "mealType must be one of breakfast, lunch, dinner, snack")
		return
	}
	scheduledTimeText := strings.TrimSpace(payload.ScheduledTime)
	if _, timeParseError := time.Parse(time.RFC3339, scheduledTimeText); timeParseError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "scheduledTime must be an ISO 8601 timestamp")
		return
	}
	title := strings.TrimSpace(payload.Title)
	if title == "" {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "title is required")
		return
	}
	if !isFinitePositiveServings(payload.Servings, 0.1, maximumMealPlanServings) {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "servings must be a finite number between 0.1 and 24")
		return
	}
	if len(payload.Ingredients) == 0 {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "at least one ingredient is required")
		return
	}

	normalizedIngredients := make([]ManualMealPlanIngredientPayload, 0, len(payload.Ingredients))
	for _, ingredient := range payload.Ingredients {
		name := strings.TrimSpace(ingredient.Name)
		if name == "" {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, "every ingredient must have a non-blank name")
			return
		}
		if !isFinitePositiveQuantity(ingredient.Quantity) {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, "every ingredient must have a positive finite quantity")
			return
		}
		canonicalUnit, unitError := normalizeCanonicalRecipeUnit(ingredient.Unit)
		if unitError != nil {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, unitError.Error())
			return
		}
		ingredient.Name = name
		ingredient.Unit = canonicalUnit
		normalizedIngredients = append(normalizedIngredients, ingredient)
	}
	payload.Ingredients = normalizedIngredients

	ids := make([]string, 0, len(payload.Ingredients))
	labels := make([]string, 0, len(payload.Ingredients))
	for _, ingredient := range payload.Ingredients {
		if ingredient.ID != nil && strings.TrimSpace(*ingredient.ID) != "" {
			ids = append(ids, strings.TrimSpace(*ingredient.ID))
		}
		labels = append(labels, ingredient.Name)
	}
	resolvedCatalogIngredients, catalogLookupError := handler.nutritionCatalogRepository.FindIngredientsByIDsOrLabels(
		request.Context(), ids, labels, 100,
	)
	if catalogLookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to resolve ingredient catalog")
		return
	}
	resolvedCatalogIngredients, catalogSearchError := handler.enrichManualEntryCatalogIngredients(
		request, resolvedCatalogIngredients, payload.Ingredients,
	)
	if catalogSearchError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to resolve ingredient catalog")
		return
	}
	ingredientCatalog := buildIngredientCatalogEntries(resolvedCatalogIngredients)
	if len(ingredientCatalog) == 0 {
		writeNutritionJSONError(
			responseWriter,
			http.StatusBadRequest,
			"Could not match those ingredients in the nutrition catalog. Try selecting ingredients from the catalog suggestions.",
		)
		return
	}

	ingredientInputs := make([]nutrition.NutritionIngredientInput, 0, len(payload.Ingredients))
	savedIngredients := make([]models.MealPlanIngredient, 0, len(payload.Ingredients))
	for _, ingredient := range payload.Ingredients {
		ingredientID := ""
		if ingredient.ID != nil {
			ingredientID = strings.TrimSpace(*ingredient.ID)
		}
		resolvedName := ingredient.Name
		resolvedUnit := ingredient.Unit
		matchedRow, matchedRowFound := findCatalogIngredientRowMatchingInput(
			resolvedCatalogIngredients, ingredientID, ingredient.Name,
		)
		if matchedRowFound {
			if strings.TrimSpace(matchedRow.ID) != "" {
				ingredientID = matchedRow.ID
			}
		} else if fallbackRow, fallbackMatchFound := findBestCatalogIngredientRowForSearchName(
			resolvedCatalogIngredients, ingredient.Name,
		); fallbackMatchFound {
			matchedRow = fallbackRow
			matchedRowFound = true
			ingredientID = matchedRow.ID
			resolvedName = matchedRow.Label
		}
		if matchedRowFound {
			canonicalMatchedUnit, canonicalUnitError := normalizeCanonicalRecipeUnit(matchedRow.Unit)
			if canonicalUnitError == nil && canonicalMatchedUnit != resolvedUnit {
				resolvedUnit = canonicalMatchedUnit
			}
		}
		ingredientInputs = append(ingredientInputs, nutrition.NutritionIngredientInput{
			ID:       optionalStringPointer(ingredientID),
			Name:     resolvedName,
			Quantity: ingredient.Quantity,
			Unit:     resolvedUnit,
		})
		savedIngredients = append(savedIngredients, models.MealPlanIngredient{
			ID:       ingredientID,
			Name:     resolvedName,
			Quantity: ingredient.Quantity,
			Unit:     resolvedUnit,
		})
	}

	calculateRequest := buildCalculateNutritionRequest(ingredientInputs, payload.Servings, ingredientCatalog)
	calculateResponse, calculateError := handler.recipeAIClient.CalculateNutrition(request.Context(), calculateRequest)
	if calculateError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to calculate nutrition")
		return
	}

	entryID, uuidError := generateRandomUUIDv4()
	if uuidError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to create meal entry identifier")
		return
	}
	nutritionFacts := models.NutritionFacts{
		Calories: calculateResponse.PerServing.Calories,
		Carbs:    calculateResponse.PerServing.Carbs,
		Protein:  calculateResponse.PerServing.Protein,
		Fats:     calculateResponse.PerServing.Fats,
	}
	newEntry := models.MealPlanEntry{
		ID:                 entryID,
		MealPlanID:         planRecord.ID,
		Version:            planRecord.CurrentVersion + 1,
		DayDate:            dayDateText,
		SlotIndex:          computeNextMealPlanSlotIndex(entries, dayDateText),
		MealType:           normalizedMealType,
		ScheduledTime:      scheduledTimeText,
		RecipeID:           nil,
		Title:              title,
		Cuisine:            "",
		Servings:           payload.Servings,
		TimeMinutes:        0,
		DifficultyLevel:    "",
		Summary:            "",
		DietaryTagsJSON:    "[]",
		AllergensJSON:      marshalStringSliceJSON(calculateResponse.Allergens),
		ImagePath:          "",
		IngredientsJSON:    marshalMealPlanJSONValue(savedIngredients, "[]"),
		PreparationJSON:    "[]",
		NutritionJSON:      marshalMealPlanJSONValue(nutritionFacts, "{}"),
		MicronutrientsJSON: marshalMealPlanJSONValue(nonNilFloatMap(calculateResponse.PerServingMicronutrients), "{}"),
		IsManual:           true,
		AlternativesJSON:   "[]",
	}
	entries = append(entries, newEntry)

	dailyTotalsJSON := computeMealPlanDailyTotalsJSON(entries)
	if _, replaceError := handler.mealPlanRepository.ReplaceMealPlanEntriesAsNewVersion(
		request.Context(), sessionRecord.UserID, planRecord.ID, entries,
		dailyTotalsJSON, planRecord.AIStrategySummary, planRecord.PipelineStepsJSON,
		"Added custom meal",
	); replaceError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to save custom meal")
		return
	}
	detailResponse, detailError := handler.loadMealPlanDetailResponse(request, sessionRecord.UserID, planRecord.ID)
	if detailError != nil || detailResponse == nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusCreated, detailResponse)
}

// HandleListMealPlanVersions handles GET /api/nutrition/meal-plans/{id}/versions.
func (handler *NutritionMealPlanHandler) HandleListMealPlanVersions(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	mealPlanID := strings.TrimSpace(request.PathValue("id"))
	planRecord, _, lookupError := handler.mealPlanRepository.FindMealPlanWithEntriesByIDForUser(
		request.Context(), mealPlanID, sessionRecord.UserID,
	)
	if lookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	if planRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan not found")
		return
	}
	versions, versionsError := handler.mealPlanRepository.ListMealPlanVersionsForUser(
		request.Context(), sessionRecord.UserID, mealPlanID,
	)
	if versionsError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to list meal plan versions")
		return
	}
	summaries := make([]MealPlanVersionSummaryResponse, 0, len(versions))
	for _, version := range versions {
		summaries = append(summaries, MealPlanVersionSummaryResponse{
			VersionNumber: version.VersionNumber,
			ChangeReason:  version.ChangeReason,
			CreatedAt:     version.CreatedAt,
		})
	}
	WriteJSONResponse(responseWriter, http.StatusOK, summaries)
}

// HandleRestoreMealPlanVersion handles POST /api/nutrition/meal-plans/{id}/versions/{version}/restore.
func (handler *NutritionMealPlanHandler) HandleRestoreMealPlanVersion(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	targetVersionNumber, parseError := strconv.Atoi(strings.TrimSpace(request.PathValue("version")))
	if parseError != nil || targetVersionNumber < 1 {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "version must be a positive integer")
		return
	}
	mealPlanID := strings.TrimSpace(request.PathValue("id"))
	restoredPlan, restoreError := handler.mealPlanRepository.RestoreMealPlanVersion(
		request.Context(), sessionRecord.UserID, mealPlanID, targetVersionNumber,
	)
	if restoreError != nil {
		if errors.Is(restoreError, repositories.ErrMealPlanNotFound) || errors.Is(restoreError, repositories.ErrMealPlanVersionNotFound) {
			writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan or version not found")
			return
		}
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to restore meal plan version")
		return
	}
	detailResponse, detailError := handler.loadMealPlanDetailResponse(request, sessionRecord.UserID, restoredPlan.ID)
	if detailError != nil || detailResponse == nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusOK, detailResponse)
}

// loadMealPlanDetailResponse loads a user-owned meal plan with its current active entries and Q5 enhanced metrics.
func (handler *NutritionMealPlanHandler) loadMealPlanDetailResponse(
	request *http.Request,
	userID string,
	mealPlanID string,
) (*MealPlanDetailResponse, error) {
	planRecord, entries, lookupError := handler.mealPlanRepository.FindMealPlanWithEntriesByIDForUser(
		request.Context(), mealPlanID, userID,
	)
	if lookupError != nil {
		return nil, lookupError
	}
	if planRecord == nil {
		return nil, nil
	}
	for index := range entries {
		resolvedAlternatives := handler.resolveMealPlanAlternativesWithCatalogTitles(
			request, userID, parseMealPlanAlternativesJSON(entries[index].AlternativesJSON),
		)
		distinctAlternatives := filterDistinctMealPlanAlternativesForEntry(
			resolvedAlternatives, entries[index],
		)
		entries[index].AlternativesJSON = marshalMealPlanJSONValue(distinctAlternatives, "[]")
	}
	catalogMap := handler.resolveMealPlanIngredientCatalogMap(request, entries)
	return &MealPlanDetailResponse{
		MealPlan:        *planRecord,
		Entries:         entries,
		EnhancedMetrics: computeMealPlanEnhancedMetrics(entries, catalogMap),
	}, nil
}

// resolveMealPlanUserDietaryPreferencesAndAllergies mirrors recipe resolution with Part 2 preference precedence.
func resolveMealPlanUserDietaryPreferencesAndAllergies(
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

// parseMealPlanISO8601Date validates a strict ISO 8601 calendar date in YYYY-MM-DD form.
func parseMealPlanISO8601Date(rawDate string) (string, time.Time, error) {
	trimmedDate := strings.TrimSpace(rawDate)
	if trimmedDate == "" {
		return "", time.Time{}, errors.New("date must not be blank")
	}
	parsedDate, parseError := time.Parse("2006-01-02", trimmedDate)
	if parseError != nil {
		return "", time.Time{}, parseError
	}
	return trimmedDate, parsedDate.UTC(), nil
}

// resolveMealPlanLocalDateString formats referenceTime's calendar date in location, falling back to UTC.
func resolveMealPlanLocalDateString(location *time.Location, referenceTime time.Time) string {
	if location == nil {
		location = time.UTC
	}
	return referenceTime.In(location).Format("2006-01-02")
}

// computeMealPlanEndDate computes the inclusive end date for a daily/weekly plan.
func computeMealPlanEndDate(startDate time.Time, duration string) string {
	dayOffset := 0
	if duration == "weekly" {
		dayOffset = 6
	}
	return startDate.AddDate(0, 0, dayOffset).Format("2006-01-02")
}

// normalizeMealPlanMealStructure validates and normalizes custom meal structure slots.
func normalizeMealPlanMealStructure(rawStructure []string) ([]string, error) {
	if len(rawStructure) == 0 {
		return nil, nil
	}
	if len(rawStructure) > maximumMealPlanMealStructure {
		return nil, fmt.Errorf("mealStructure must contain at most %d slots", maximumMealPlanMealStructure)
	}
	normalized := make([]string, 0, len(rawStructure))
	for _, rawSlot := range rawStructure {
		slot := strings.ToLower(strings.TrimSpace(rawSlot))
		if !isCanonicalMealType(slot) {
			return nil, fmt.Errorf("mealStructure slots must be one of breakfast, lunch, dinner, snack")
		}
		normalized = append(normalized, slot)
	}
	return normalized, nil
}

// buildMealPlanRAGQueryText composes the embedding/fallback query from plan duration and preferences.
func buildMealPlanRAGQueryText(
	duration string,
	dietaryPreferences []string,
	primaryGoal string,
	userPreferences nutrition.RecipeUserPreferences,
) string {
	parts := []string{"meal plan", strings.TrimSpace(duration), strings.TrimSpace(primaryGoal)}
	parts = append(parts, userPreferences.CuisinePreferences...)
	parts = append(parts, dietaryPreferences...)
	nonBlank := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			nonBlank = append(nonBlank, strings.TrimSpace(part))
		}
	}
	if len(nonBlank) == 0 {
		return "healthy meal plan"
	}
	return strings.Join(nonBlank, " ")
}

// retrieveMealPlanCandidateRecipes retrieves up to 40 allergen-safe candidate recipes balanced across
// breakfast, lunch, dinner, and snack, using RAG retrieval with an allergen-safe SQL fallback.
func (handler *NutritionMealPlanHandler) retrieveMealPlanCandidateRecipes(
	request *http.Request,
	userID string,
	queryText string,
	allergies []string,
) ([]models.Recipe, error) {
	initialRecipes := []models.Recipe{}
	if handler.embeddingClient != nil && strings.TrimSpace(queryText) != "" {
		vectors, embedError := handler.embeddingClient.EmbedTexts(request.Context(), []string{queryText})
		if embedError == nil && len(vectors) > 0 {
			recipes, searchError := handler.nutritionCatalogRepository.SearchSimilarRecipes(
				request.Context(), vectors[0], allergies, maximumMealPlanRetrievedRecipes,
			)
			if searchError == nil && len(recipes) > 0 {
				initialRecipes = recipes
			}
		}
	}

	if len(initialRecipes) == 0 {
		filter := repositories.RecipeSearchFilter{
			ExcludedAllergens: allergies,
			Page:              1,
			PageSize:          maximumMealPlanRetrievedRecipes,
		}
		recipes, _, searchError := handler.nutritionCatalogRepository.SearchAndFilterRecipes(
			request.Context(), userID, filter,
		)
		if searchError != nil {
			return nil, searchError
		}
		initialRecipes = recipes
	}

	return handler.balanceMealPlanCandidateRecipesByMealType(request, userID, initialRecipes, allergies)
}

// mealPlanCandidateMealTypeOrder defines the deterministic meal-type slots used to balance recipe candidates.
var mealPlanCandidateMealTypeOrder = []string{"breakfast", "lunch", "dinner", "snack"}

// balanceMealPlanCandidateRecipesByMealType deduplicates retrieved recipes and fills up to
// maximumMealPlanRetrievedRecipes evenly across breakfast, lunch, dinner, and snack, topping up
// underrepresented meal types with allergen-safe catalog search results.
func (handler *NutritionMealPlanHandler) balanceMealPlanCandidateRecipesByMealType(
	request *http.Request,
	userID string,
	initialRecipes []models.Recipe,
	allergies []string,
) ([]models.Recipe, error) {
	targetPerMealType := maximumMealPlanRetrievedRecipes / len(mealPlanCandidateMealTypeOrder)
	recipesByMealType := make(map[string][]models.Recipe, len(mealPlanCandidateMealTypeOrder))
	seenRecipeKeys := make(map[string]struct{}, maximumMealPlanRetrievedRecipes)
	appendUniqueCandidateRecipe := func(mealType string, recipe models.Recipe) {
		if len(recipesByMealType[mealType]) >= targetPerMealType {
			return
		}
		if !strings.EqualFold(strings.TrimSpace(recipe.Meal), mealType) {
			return
		}
		recipeKey := strings.TrimSpace(recipe.ID)
		if recipeKey == "" {
			recipeKey = strings.ToLower(strings.TrimSpace(recipe.Title))
		}
		if recipeKey != "" {
			if _, seen := seenRecipeKeys[recipeKey]; seen {
				return
			}
			seenRecipeKeys[recipeKey] = struct{}{}
		}
		recipesByMealType[mealType] = append(recipesByMealType[mealType], recipe)
	}

	for _, recipe := range initialRecipes {
		mealType := strings.ToLower(strings.TrimSpace(recipe.Meal))
		if !isCanonicalMealType(mealType) {
			continue
		}
		appendUniqueCandidateRecipe(mealType, recipe)
	}

	for _, mealType := range mealPlanCandidateMealTypeOrder {
		if len(recipesByMealType[mealType]) >= targetPerMealType {
			continue
		}
		topUpFilter := repositories.RecipeSearchFilter{
			Meal:              mealType,
			ExcludedAllergens: allergies,
			Page:              1,
			PageSize:          maximumMealPlanRetrievedRecipes,
		}
		topUpRecipes, _, searchError := handler.nutritionCatalogRepository.SearchAndFilterRecipes(
			request.Context(), userID, topUpFilter,
		)
		if searchError != nil {
			return nil, searchError
		}
		for _, recipe := range topUpRecipes {
			if len(recipesByMealType[mealType]) >= targetPerMealType {
				break
			}
			appendUniqueCandidateRecipe(mealType, recipe)
		}
	}

	balancedRecipes := make([]models.Recipe, 0, maximumMealPlanRetrievedRecipes)
	for _, mealType := range mealPlanCandidateMealTypeOrder {
		balancedRecipes = append(balancedRecipes, recipesByMealType[mealType]...)
	}
	return balancedRecipes, nil
}

// resolveMealPlanIngredientCatalogForRecipes resolves all recipe ingredients into stateless catalog entries.
func (handler *NutritionMealPlanHandler) resolveMealPlanIngredientCatalogForRecipes(
	request *http.Request,
	recipes []models.Recipe,
) ([]nutrition.IngredientCatalogEntry, error) {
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
		request.Context(), ids, labels, 120,
	)
	if lookupError != nil {
		return nil, lookupError
	}
	return buildIngredientCatalogEntries(ingredients), nil
}

// buildMealPlanRetrievedRecipes builds py-ai retrieved recipes resolving every unit from the catalog.
func buildMealPlanRetrievedRecipes(
	recipes []models.Recipe,
	catalog []nutrition.IngredientCatalogEntry,
) []nutrition.RetrievedRecipe {
	retrieved := make([]nutrition.RetrievedRecipe, 0, len(recipes))
	for _, recipe := range recipes {
		ingredients := make([]nutrition.RetrievedRecipeIngredient, 0, len(recipe.Ingredients))
		for _, ingredient := range recipe.Ingredients {
			unit := nutrition.ResolveCanonicalMealPlanIngredientUnit(ingredient.ID, ingredient.Name, "", catalog)
			ingredients = append(ingredients, nutrition.RetrievedRecipeIngredient{
				ID:       optionalStringPointer(ingredient.ID),
				Name:     ingredient.Name,
				Quantity: ingredient.Quantity,
				Unit:     unit,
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
		})
	}
	return retrieved
}

// buildMealPlanEntriesFromGenerateResponse maps generated days/slots into persisted entry models.
func buildMealPlanEntriesFromGenerateResponse(
	mealPlanID string,
	response *nutrition.GenerateMealPlanResponse,
	catalog []nutrition.IngredientCatalogEntry,
	userPreferences nutrition.RecipeUserPreferences,
) []models.MealPlanEntry {
	entries := make([]models.MealPlanEntry, 0)
	if response == nil {
		return entries
	}
	for _, day := range response.Days {
		for _, meal := range day.Meals {
			entry := buildMealPlanEntryFromGeneratedSlot(meal, day.DayDate, mealPlanID, 1, catalog)
			if strings.TrimSpace(entry.ScheduledTime) == "" {
				entry.ScheduledTime = buildDefaultMealPlanScheduledTime(entry.DayDate, entry.MealType, userPreferences.PreferredMealTimes)
			}
			entries = append(entries, entry)
		}
	}
	return entries
}

// buildMealPlanEntryFromGeneratedSlot creates one entry model from a generated meal slot.
func buildMealPlanEntryFromGeneratedSlot(
	slot nutrition.GeneratedMealSlot,
	dayDate string,
	mealPlanID string,
	version int,
	catalog []nutrition.IngredientCatalogEntry,
) models.MealPlanEntry {
	entryID, _ := generateRandomUUIDv4()
	resolvedDayDate := strings.TrimSpace(dayDate)
	if resolvedDayDate == "" {
		resolvedDayDate = strings.TrimSpace(slot.ScheduledTime)
	}
	servings := slot.Servings
	if servings <= 0 {
		servings = 1
	}
	mealType := strings.ToLower(strings.TrimSpace(slot.MealType))
	if !isCanonicalMealType(mealType) {
		mealType = "dinner"
	}
	ingredients := buildMealPlanIngredientsFromGenerated(slot.Ingredients, catalog)
	preparation := preparationStepsFromGenerated(slot.Preparation)
	alternatives := buildMealPlanAlternativesFromGenerated(slot.Alternatives)
	nutritionFacts := models.NutritionFacts{
		Calories: slot.Nutrition.Calories,
		Carbs:    slot.Nutrition.Carbs,
		Protein:  slot.Nutrition.Protein,
		Fats:     slot.Nutrition.Fats,
	}
	return models.MealPlanEntry{
		ID:                 entryID,
		MealPlanID:         mealPlanID,
		Version:            version,
		DayDate:            resolvedDayDate,
		SlotIndex:          slot.SlotIndex,
		MealType:           mealType,
		ScheduledTime:      strings.TrimSpace(slot.ScheduledTime),
		RecipeID:           optionalStringPointer(slot.RecipeID),
		Title:              slot.Title,
		Cuisine:            slot.Cuisine,
		Servings:           servings,
		TimeMinutes:        slot.Time,
		DifficultyLevel:    slot.DifficultyLevel,
		Summary:            slot.Summary,
		DietaryTagsJSON:    marshalStringSliceJSON(slot.DietaryTags),
		AllergensJSON:      marshalStringSliceJSON(slot.Allergens),
		ImagePath:          slot.Img,
		IngredientsJSON:    marshalMealPlanJSONValue(ingredients, "[]"),
		PreparationJSON:    marshalMealPlanJSONValue(preparation, "[]"),
		NutritionJSON:      marshalMealPlanJSONValue(nutritionFacts, "{}"),
		MicronutrientsJSON: marshalMealPlanJSONValue(nonNilFloatMap(slot.Micronutrients), "{}"),
		IsManual:           false,
		AlternativesJSON:   marshalMealPlanJSONValue(alternatives, "[]"),
	}
}

// buildMealPlanIngredientsFromGenerated maps generated ingredients resolving units from the catalog.
func buildMealPlanIngredientsFromGenerated(
	ingredients []nutrition.GeneratedRecipeIngredient,
	catalog []nutrition.IngredientCatalogEntry,
) []models.MealPlanIngredient {
	mapped := make([]models.MealPlanIngredient, 0, len(ingredients))
	for _, ingredient := range ingredients {
		ingredientID := dereferenceOptionalString(ingredient.ID)
		mapped = append(mapped, models.MealPlanIngredient{
			ID:       ingredientID,
			Name:     strings.TrimSpace(ingredient.Name),
			Quantity: ingredient.Quantity,
			Unit:     nutrition.ResolveCanonicalMealPlanIngredientUnit(ingredientID, ingredient.Name, ingredient.Unit, catalog),
		})
	}
	return mapped
}

// buildMealPlanIngredientsFromRecipe maps recipe ingredients resolving units from the catalog.
func buildMealPlanIngredientsFromRecipe(
	ingredients []models.RecipeIngredient,
	catalog []nutrition.IngredientCatalogEntry,
) []models.MealPlanIngredient {
	mapped := make([]models.MealPlanIngredient, 0, len(ingredients))
	for _, ingredient := range ingredients {
		mapped = append(mapped, models.MealPlanIngredient{
			ID:       strings.TrimSpace(ingredient.ID),
			Name:     strings.TrimSpace(ingredient.Name),
			Quantity: ingredient.Quantity,
			Unit:     nutrition.ResolveCanonicalMealPlanIngredientUnit(ingredient.ID, ingredient.Name, "", catalog),
		})
	}
	return mapped
}

// buildMealPlanAlternativesFromGenerated maps generated alternatives into stored alternatives.
func buildMealPlanAlternativesFromGenerated(alternatives []nutrition.GeneratedMealAlternative) []models.MealPlanAlternative {
	mapped := make([]models.MealPlanAlternative, 0, len(alternatives))
	for _, alternative := range alternatives {
		mapped = append(mapped, models.MealPlanAlternative{
			RecipeID:  alternative.RecipeID,
			Title:     alternative.Title,
			Servings:  alternative.Servings,
			Allergens: nonNilStringSlice(alternative.Allergens),
			Img:       alternative.Img,
			Nutrition: models.NutritionFacts{
				Calories: alternative.Nutrition.Calories,
				Carbs:    alternative.Nutrition.Carbs,
				Protein:  alternative.Nutrition.Protein,
				Fats:     alternative.Nutrition.Fats,
			},
		})
	}
	return mapped
}

// applyGeneratedMealSlotToEntry replaces an entry's meal content while preserving its slot metadata.
func applyGeneratedMealSlotToEntry(
	entry *models.MealPlanEntry,
	slot *nutrition.GeneratedMealSlot,
	catalog []nutrition.IngredientCatalogEntry,
) {
	if entry == nil || slot == nil {
		return
	}
	servings := slot.Servings
	if servings <= 0 {
		servings = 1
	}
	ingredients := buildMealPlanIngredientsFromGenerated(slot.Ingredients, catalog)
	preparation := preparationStepsFromGenerated(slot.Preparation)
	alternatives := buildMealPlanAlternativesFromGenerated(slot.Alternatives)
	nutritionFacts := models.NutritionFacts{
		Calories: slot.Nutrition.Calories,
		Carbs:    slot.Nutrition.Carbs,
		Protein:  slot.Nutrition.Protein,
		Fats:     slot.Nutrition.Fats,
	}
	entry.RecipeID = optionalStringPointer(slot.RecipeID)
	entry.Title = slot.Title
	entry.Cuisine = slot.Cuisine
	entry.Servings = servings
	entry.TimeMinutes = slot.Time
	entry.DifficultyLevel = slot.DifficultyLevel
	entry.Summary = slot.Summary
	entry.DietaryTagsJSON = marshalStringSliceJSON(slot.DietaryTags)
	entry.AllergensJSON = marshalStringSliceJSON(slot.Allergens)
	entry.ImagePath = slot.Img
	entry.IngredientsJSON = marshalMealPlanJSONValue(ingredients, "[]")
	entry.PreparationJSON = marshalMealPlanJSONValue(preparation, "[]")
	entry.NutritionJSON = marshalMealPlanJSONValue(nutritionFacts, "{}")
	entry.MicronutrientsJSON = marshalMealPlanJSONValue(nonNilFloatMap(slot.Micronutrients), "{}")
	entry.IsManual = false
	entry.AlternativesJSON = marshalMealPlanJSONValue(alternatives, "[]")
}

// buildRegenerateMealSlotRequest assembles the anonymized regeneration payload for one entry.
func buildRegenerateMealSlotRequest(
	entry models.MealPlanEntry,
	userProfile nutrition.RecipeUserProfile,
	userPreferences nutrition.RecipeUserPreferences,
	retrievedRecipes []nutrition.RetrievedRecipe,
	catalog []nutrition.IngredientCatalogEntry,
) *nutrition.RegenerateMealRequest {
	entryNutrition := parseMealPlanEntryNutrition(entry)
	servings := entry.Servings
	if servings <= 0 {
		servings = 1
	}
	targetCalories := entryNutrition.Calories * servings
	if targetCalories < minimumRegenerateTargetCalories {
		targetCalories = float64(userPreferences.CalorieTarget) / 3.0
	}
	if targetCalories < minimumRegenerateTargetCalories {
		targetCalories = minimumRegenerateTargetCalories
	}
	if targetCalories > maximumRegenerateTargetCalories {
		targetCalories = maximumRegenerateTargetCalories
	}

	excluded := make([]string, 0)
	if entry.RecipeID != nil && strings.TrimSpace(*entry.RecipeID) != "" {
		excluded = append(excluded, strings.TrimSpace(*entry.RecipeID))
	}
	for _, alternative := range parseMealPlanAlternativesJSON(entry.AlternativesJSON) {
		if trimmedID := strings.TrimSpace(alternative.RecipeID); trimmedID != "" {
			excluded = append(excluded, trimmedID)
		}
	}

	return &nutrition.RegenerateMealRequest{
		UserProfile:       userProfile,
		UserPreferences:   userPreferences,
		DayDate:           entry.DayDate,
		SlotIndex:         entry.SlotIndex,
		MealType:          entry.MealType,
		ScheduledTime:     entry.ScheduledTime,
		TargetCalories:    targetCalories,
		ExcludedRecipeIDs: excluded,
		RetrievedRecipes:  retrievedRecipes,
		IngredientCatalog: catalog,
	}
}

// swapMealPlanEntryContent swaps meal content fields while preserving each slot's date/time/type/index.
func swapMealPlanEntryContent(first *models.MealPlanEntry, second *models.MealPlanEntry) {
	first.RecipeID, second.RecipeID = second.RecipeID, first.RecipeID
	first.Title, second.Title = second.Title, first.Title
	first.Cuisine, second.Cuisine = second.Cuisine, first.Cuisine
	first.Servings, second.Servings = second.Servings, first.Servings
	first.TimeMinutes, second.TimeMinutes = second.TimeMinutes, first.TimeMinutes
	first.DifficultyLevel, second.DifficultyLevel = second.DifficultyLevel, first.DifficultyLevel
	first.Summary, second.Summary = second.Summary, first.Summary
	first.DietaryTagsJSON, second.DietaryTagsJSON = second.DietaryTagsJSON, first.DietaryTagsJSON
	first.AllergensJSON, second.AllergensJSON = second.AllergensJSON, first.AllergensJSON
	first.ImagePath, second.ImagePath = second.ImagePath, first.ImagePath
	first.IngredientsJSON, second.IngredientsJSON = second.IngredientsJSON, first.IngredientsJSON
	first.PreparationJSON, second.PreparationJSON = second.PreparationJSON, first.PreparationJSON
	first.NutritionJSON, second.NutritionJSON = second.NutritionJSON, first.NutritionJSON
	first.MicronutrientsJSON, second.MicronutrientsJSON = second.MicronutrientsJSON, first.MicronutrientsJSON
	first.IsManual, second.IsManual = second.IsManual, first.IsManual
	first.AlternativesJSON, second.AlternativesJSON = second.AlternativesJSON, first.AlternativesJSON
}

// computeMealPlanDailyTotalsJSON aggregates nutrition * servings per dayDate into a JSON object string.
func computeMealPlanDailyTotalsJSON(entries []models.MealPlanEntry) string {
	totalsByDay := make(map[string]models.NutritionFacts)
	for _, entry := range entries {
		entryNutrition := parseMealPlanEntryNutrition(entry)
		servings := entry.Servings
		if servings <= 0 {
			servings = 1
		}
		current := totalsByDay[entry.DayDate]
		current.Calories += entryNutrition.Calories * servings
		current.Carbs += entryNutrition.Carbs * servings
		current.Protein += entryNutrition.Protein * servings
		current.Fats += entryNutrition.Fats * servings
		totalsByDay[entry.DayDate] = current
	}
	for dayDate, totals := range totalsByDay {
		totals.Calories = roundToTwoDecimalPlaces(totals.Calories)
		totals.Carbs = roundToTwoDecimalPlaces(totals.Carbs)
		totals.Protein = roundToTwoDecimalPlaces(totals.Protein)
		totals.Fats = roundToTwoDecimalPlaces(totals.Fats)
		totalsByDay[dayDate] = totals
	}
	return marshalMealPlanJSONValue(totalsByDay, "{}")
}

// parseMealPlanEntryNutrition decodes an entry's per-serving NutritionJSON.
func parseMealPlanEntryNutrition(entry models.MealPlanEntry) models.NutritionFacts {
	var facts models.NutritionFacts
	if strings.TrimSpace(entry.NutritionJSON) == "" {
		return facts
	}
	_ = json.Unmarshal([]byte(entry.NutritionJSON), &facts)
	return facts
}

// parseMealPlanAlternativesJSON decodes AlternativesJSON into a non-nil slice.
func parseMealPlanAlternativesJSON(rawJSON string) []models.MealPlanAlternative {
	if strings.TrimSpace(rawJSON) == "" {
		return []models.MealPlanAlternative{}
	}
	var alternatives []models.MealPlanAlternative
	if unmarshalError := json.Unmarshal([]byte(rawJSON), &alternatives); unmarshalError != nil || alternatives == nil {
		return []models.MealPlanAlternative{}
	}
	return alternatives
}

// resolveMealPlanAlternativesWithCatalogTitles fills blank alternative titles from the recipe catalog by
// RecipeID and drops alternatives whose titles cannot be resolved so blank titles never reach the UI.
func (handler *NutritionMealPlanHandler) resolveMealPlanAlternativesWithCatalogTitles(
	request *http.Request,
	userID string,
	alternatives []models.MealPlanAlternative,
) []models.MealPlanAlternative {
	resolved := make([]models.MealPlanAlternative, 0, len(alternatives))
	for _, alternative := range alternatives {
		if strings.TrimSpace(alternative.Title) == "" {
			alternativeRecipeID := strings.TrimSpace(alternative.RecipeID)
			if alternativeRecipeID == "" {
				continue
			}
			alternativeRecipe, lookupError := handler.nutritionCatalogRepository.FindRecipeByIDForUser(
				request.Context(), alternativeRecipeID, userID,
			)
			if lookupError != nil || alternativeRecipe == nil || strings.TrimSpace(alternativeRecipe.Title) == "" {
				continue
			}
			alternative.RecipeID = alternativeRecipe.ID
			alternative.Title = strings.TrimSpace(alternativeRecipe.Title)
		}
		resolved = append(resolved, alternative)
	}
	return resolved
}

// filterDistinctMealPlanAlternativesForEntry removes alternatives that match the entry's own
// recipe or title and deduplicates the remaining alternatives by RecipeID while preserving order.
func filterDistinctMealPlanAlternativesForEntry(
	alternatives []models.MealPlanAlternative,
	entry models.MealPlanEntry,
) []models.MealPlanAlternative {
	primaryRecipeID := strings.TrimSpace(dereferenceOptionalString(entry.RecipeID))
	primaryTitle := strings.ToLower(strings.TrimSpace(entry.Title))
	filteredAlternatives := make([]models.MealPlanAlternative, 0, len(alternatives))
	seenNormalizedRecipeIDs := make(map[string]struct{}, len(alternatives))
	for _, alternative := range alternatives {
		alternativeRecipeID := strings.TrimSpace(alternative.RecipeID)
		if primaryRecipeID != "" && strings.EqualFold(alternativeRecipeID, primaryRecipeID) {
			continue
		}
		normalizedRecipeID := strings.ToLower(alternativeRecipeID)
		if _, alreadySeen := seenNormalizedRecipeIDs[normalizedRecipeID]; alreadySeen {
			continue
		}
		alternativeTitle := strings.ToLower(strings.TrimSpace(alternative.Title))
		if primaryTitle != "" && alternativeTitle == primaryTitle {
			continue
		}
		filteredAlternatives = append(filteredAlternatives, alternative)
		seenNormalizedRecipeIDs[normalizedRecipeID] = struct{}{}
	}
	return filteredAlternatives
}

// buildMealPlanAlternativeFromEntry converts the active meal content into an alternative record.
func buildMealPlanAlternativeFromEntry(entry models.MealPlanEntry) models.MealPlanAlternative {
	var ingredients []models.MealPlanIngredient
	_ = json.Unmarshal([]byte(entry.IngredientsJSON), &ingredients)
	var preparation []models.PreparationStep
	_ = json.Unmarshal([]byte(entry.PreparationJSON), &preparation)
	var micronutrients map[string]float64
	_ = json.Unmarshal([]byte(entry.MicronutrientsJSON), &micronutrients)
	return models.MealPlanAlternative{
		RecipeID:        dereferenceOptionalString(entry.RecipeID),
		Title:           entry.Title,
		Cuisine:         entry.Cuisine,
		Servings:        entry.Servings,
		TimeMinutes:     entry.TimeMinutes,
		DifficultyLevel: entry.DifficultyLevel,
		Summary:         entry.Summary,
		DietaryTags:     unmarshalStringSliceJSON(entry.DietaryTagsJSON),
		Allergens:       unmarshalStringSliceJSON(entry.AllergensJSON),
		Img:             entry.ImagePath,
		Ingredients:     nonNilMealPlanIngredients(ingredients),
		Preparation:     nonNilPreparationSteps(preparation),
		Nutrition:       parseMealPlanEntryNutrition(entry),
		Micronutrients:  nonNilFloatMap(micronutrients),
	}
}

// findMealPlanEntryIndexByID returns the index of the entry with matching ID or -1.
func findMealPlanEntryIndexByID(entries []models.MealPlanEntry, targetID string) int {
	trimmedTargetID := strings.TrimSpace(targetID)
	for index, entry := range entries {
		if entry.ID == trimmedTargetID {
			return index
		}
	}
	return -1
}

// findMealPlanAlternativeIndexByRecipeID returns the index of the alternative with matching recipe ID or -1.
func findMealPlanAlternativeIndexByRecipeID(alternatives []models.MealPlanAlternative, targetRecipeID string) int {
	trimmedTargetID := strings.TrimSpace(targetRecipeID)
	for index, alternative := range alternatives {
		if strings.EqualFold(strings.TrimSpace(alternative.RecipeID), trimmedTargetID) {
			return index
		}
	}
	return -1
}

// computeNextMealPlanSlotIndex returns max slot index for dayDate + 1 (or 0 when none).
func computeNextMealPlanSlotIndex(entries []models.MealPlanEntry, dayDate string) int {
	highestSlotIndex := -1
	for _, entry := range entries {
		if entry.DayDate != dayDate {
			continue
		}
		if entry.SlotIndex > highestSlotIndex {
			highestSlotIndex = entry.SlotIndex
		}
	}
	return highestSlotIndex + 1
}

// enrichManualEntryCatalogIngredients searches the catalog for manually entered ingredient names that did not
// match directly by ID or exact label and merges unique search matches into the resolved catalog rows.
func (handler *NutritionMealPlanHandler) enrichManualEntryCatalogIngredients(
	request *http.Request,
	resolvedIngredients []models.Ingredient,
	manualIngredients []ManualMealPlanIngredientPayload,
) ([]models.Ingredient, error) {
	enrichedIngredients := resolvedIngredients
	for _, ingredient := range manualIngredients {
		inputID := ""
		if ingredient.ID != nil {
			inputID = strings.TrimSpace(*ingredient.ID)
		}
		if _, directMatchFound := findCatalogIngredientRowMatchingInput(enrichedIngredients, inputID, ingredient.Name); directMatchFound {
			continue
		}
		searchMatches, _, searchError := handler.nutritionCatalogRepository.SearchIngredients(
			request.Context(), ingredient.Name, "", 5, 0,
		)
		if searchError != nil {
			return nil, searchError
		}
		enrichedIngredients = mergeUniqueIngredientRows(enrichedIngredients, searchMatches)
	}
	return enrichedIngredients, nil
}

// findCatalogIngredientRowMatchingInput returns the catalog row matching inputID or an exact case-insensitive label.
func findCatalogIngredientRowMatchingInput(
	ingredients []models.Ingredient,
	inputID string,
	inputName string,
) (models.Ingredient, bool) {
	trimmedID := strings.TrimSpace(inputID)
	normalizedName := strings.ToLower(strings.TrimSpace(inputName))
	for _, ingredient := range ingredients {
		if trimmedID != "" && strings.EqualFold(strings.TrimSpace(ingredient.ID), trimmedID) {
			return ingredient, true
		}
		if normalizedName != "" && strings.ToLower(strings.TrimSpace(ingredient.Label)) == normalizedName {
			return ingredient, true
		}
	}
	return models.Ingredient{}, false
}

// findBestCatalogIngredientRowForSearchName picks the closest catalog label for a searched ingredient name.
func findBestCatalogIngredientRowForSearchName(
	ingredients []models.Ingredient,
	searchName string,
) (models.Ingredient, bool) {
	normalizedName := strings.ToLower(strings.TrimSpace(searchName))
	if normalizedName == "" {
		return models.Ingredient{}, false
	}
	bestMatch := models.Ingredient{}
	bestRank := -1
	bestLabelLength := 0
	for _, ingredient := range ingredients {
		normalizedLabel := strings.ToLower(strings.TrimSpace(ingredient.Label))
		if normalizedLabel == "" {
			continue
		}
		matchRank := 0
		switch {
		case normalizedLabel == normalizedName:
			matchRank = 3
		case strings.HasPrefix(normalizedLabel, normalizedName):
			matchRank = 2
		case strings.Contains(normalizedLabel, normalizedName):
			matchRank = 1
		default:
			continue
		}
		if matchRank > bestRank || (matchRank == bestRank && (bestLabelLength == 0 || len(normalizedLabel) < bestLabelLength)) {
			bestMatch = ingredient
			bestRank = matchRank
			bestLabelLength = len(normalizedLabel)
		}
	}
	if bestRank < 0 {
		return models.Ingredient{}, false
	}
	return bestMatch, true
}

// findIngredientCatalogIDByLabel resolves a catalog ingredient ID by case-insensitive label.
func findIngredientCatalogIDByLabel(catalog []nutrition.IngredientCatalogEntry, label string) string {
	normalizedLabel := strings.ToLower(strings.TrimSpace(label))
	for _, entry := range catalog {
		if strings.ToLower(strings.TrimSpace(entry.Label)) == normalizedLabel {
			return entry.ID
		}
	}
	return ""
}

// buildDefaultMealPlanScheduledTime returns a fallback ISO 8601 time for a day/meal type.
func buildDefaultMealPlanScheduledTime(dayDate string, mealType string, preferredTimes map[string]string) string {
	trimmedDayDate := strings.TrimSpace(dayDate)
	if trimmedDayDate == "" {
		return ""
	}
	if preferredTime, exists := preferredTimes[strings.ToLower(strings.TrimSpace(mealType))]; exists && strings.TrimSpace(preferredTime) != "" {
		if parsedTime, parseError := time.Parse(time.RFC3339, preferredTime); parseError == nil {
			return fmt.Sprintf("%sT%02d:%02d:%02dZ", trimmedDayDate, parsedTime.Hour(), parsedTime.Minute(), parsedTime.Second())
		}
	}
	hourByMeal := map[string]int{"breakfast": 8, "lunch": 12, "snack": 16, "dinner": 19}
	hour, exists := hourByMeal[strings.ToLower(strings.TrimSpace(mealType))]
	if !exists {
		hour = 12
	}
	return fmt.Sprintf("%sT%02d:00:00Z", trimmedDayDate, hour)
}

// marshalMealPlanJSONValue marshals value to JSON, returning fallback on failure.
func marshalMealPlanJSONValue(value any, fallback string) string {
	encodedBytes, encodeError := json.Marshal(value)
	if encodeError != nil || string(encodedBytes) == "null" {
		return fallback
	}
	return string(encodedBytes)
}

// nonNilMealPlanIngredients ensures a non-nil ingredients slice.
func nonNilMealPlanIngredients(ingredients []models.MealPlanIngredient) []models.MealPlanIngredient {
	if ingredients == nil {
		return []models.MealPlanIngredient{}
	}
	return ingredients
}

// nonNilPreparationSteps ensures a non-nil preparation slice.
func nonNilPreparationSteps(steps []models.PreparationStep) []models.PreparationStep {
	if steps == nil {
		return []models.PreparationStep{}
	}
	return steps
}

// nonNilFloatMap ensures a non-nil float map.
func nonNilFloatMap(values map[string]float64) map[string]float64 {
	if values == nil {
		return map[string]float64{}
	}
	return values
}

// nonNilStringSlice ensures a non-nil string slice.
func nonNilStringSlice(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// buildPreferenceHistorySummary loads the user's recent feedback events and renders a compact PII-free summary.
func (handler *NutritionMealPlanHandler) buildPreferenceHistorySummary(request *http.Request, userID string) string {
	if handler.nutritionCommunityRepository == nil {
		return ""
	}
	events, listError := handler.nutritionCommunityRepository.ListRecentNutritionFeedbackEvents(
		request.Context(), userID, maximumFeedbackHistoryLimit,
	)
	if listError != nil {
		return ""
	}
	return BuildCompactPreferenceHistorySummary(events)
}

// resolveMealPlanIngredientCatalogMap resolves the ingredients referenced by the plan entries into a lookup map
// keyed by lowercase ingredient ID and label, used to classify plant/animal and seasonal ingredients.
func (handler *NutritionMealPlanHandler) resolveMealPlanIngredientCatalogMap(
	request *http.Request,
	entries []models.MealPlanEntry,
) map[string]models.Ingredient {
	ids := make([]string, 0)
	labels := make([]string, 0)
	for _, entry := range entries {
		var ingredients []models.MealPlanIngredient
		_ = json.Unmarshal([]byte(entry.IngredientsJSON), &ingredients)
		for _, ingredient := range ingredients {
			if strings.TrimSpace(ingredient.ID) != "" {
				ids = append(ids, strings.TrimSpace(ingredient.ID))
			}
			if strings.TrimSpace(ingredient.Name) != "" {
				labels = append(labels, strings.TrimSpace(ingredient.Name))
			}
		}
	}
	if len(ids) == 0 && len(labels) == 0 {
		return map[string]models.Ingredient{}
	}

	ingredients, lookupError := handler.nutritionCatalogRepository.FindIngredientsByIDsOrLabels(
		request.Context(), ids, labels, 200,
	)
	if lookupError != nil {
		return map[string]models.Ingredient{}
	}

	catalogMap := make(map[string]models.Ingredient, len(ingredients)*2)
	for _, ingredient := range ingredients {
		catalogMap["id:"+strings.ToLower(strings.TrimSpace(ingredient.ID))] = ingredient
		catalogMap["label:"+strings.ToLower(strings.TrimSpace(ingredient.Label))] = ingredient
	}
	return catalogMap
}

// computeMealPlanEnhancedMetrics derives the deterministic Q5 quality metrics from the plan entries and catalog.
func computeMealPlanEnhancedMetrics(
	entries []models.MealPlanEntry,
	catalogMap map[string]models.Ingredient,
) *MealPlanEnhancedMetrics {
	if len(entries) == 0 {
		return nil
	}

	return &MealPlanEnhancedMetrics{
		NutritionalBalanceScore: computeMealPlanNutritionalBalanceScore(entries),
		DiversityIndex:          computeMealPlanDiversityIndex(entries),
		MicronutrientCoverage:   computeMealPlanMicronutrientCoverage(entries),
		WeeklyTrends:            computeMealPlanWeeklyTrends(entries),
		SustainabilityMetrics:   computeMealPlanSustainabilityMetrics(entries, catalogMap),
	}
}

// computeMealPlanNutritionalBalanceScore aggregates each day's total protein, carbs, and fats
// (scaled by servings) and scores how close the daily macro split is to a balanced 25% protein /
// 45% carbs / 30% fats target, averaged across days with macro intake.
func computeMealPlanNutritionalBalanceScore(entries []models.MealPlanEntry) float64 {
	type dailyMacronutrientTotals struct {
		protein float64
		carbs   float64
		fats    float64
	}
	totalsByDay := map[string]*dailyMacronutrientTotals{}
	for _, entry := range entries {
		servings := entry.Servings
		if servings <= 0 {
			servings = 1
		}
		facts := parseMealPlanEntryNutrition(entry)
		dayTotals := totalsByDay[entry.DayDate]
		if dayTotals == nil {
			dayTotals = &dailyMacronutrientTotals{}
			totalsByDay[entry.DayDate] = dayTotals
		}
		dayTotals.protein += facts.Protein * servings
		dayTotals.carbs += facts.Carbs * servings
		dayTotals.fats += facts.Fats * servings
	}

	totalScore := 0.0
	scoredDays := 0.0
	for _, dayTotals := range totalsByDay {
		macroTotal := dayTotals.protein + dayTotals.carbs + dayTotals.fats
		if macroTotal <= 0 {
			continue
		}
		proteinShare := dayTotals.protein / macroTotal
		carbsShare := dayTotals.carbs / macroTotal
		fatsShare := dayTotals.fats / macroTotal
		deviation := math.Abs(proteinShare-0.25) + math.Abs(carbsShare-0.45) + math.Abs(fatsShare-0.30)
		totalScore += clampMealPlanScore(10.0 - deviation*10.0)
		scoredDays++
	}
	if scoredDays == 0 {
		return 0
	}
	return roundToOneDecimalPlace(totalScore / scoredDays)
}

// computeMealPlanDiversityIndex scores 0-10 based on the number of distinct ingredients across the plan.
func computeMealPlanDiversityIndex(entries []models.MealPlanEntry) float64 {
	uniqueIngredients := map[string]struct{}{}
	for _, entry := range entries {
		var ingredients []models.MealPlanIngredient
		_ = json.Unmarshal([]byte(entry.IngredientsJSON), &ingredients)
		for _, ingredient := range ingredients {
			key := strings.TrimSpace(ingredient.ID)
			if key == "" {
				key = strings.ToLower(strings.TrimSpace(ingredient.Name))
			}
			if key != "" {
				uniqueIngredients[key] = struct{}{}
			}
		}
	}
	diversity := math.Min(10.0, float64(len(uniqueIngredients))/2.0)
	return roundToOneDecimalPlace(diversity)
}

// computeMealPlanMicronutrientCoverage aggregates per-serving micronutrients scaled by servings, averages them
// per distinct day, and compares against canonical RDAs to produce percentage, deficiencies, and excess.
func computeMealPlanMicronutrientCoverage(entries []models.MealPlanEntry) MealPlanMicronutrientCoverage {
	totalsByDay := map[string]map[string]float64{}
	for _, entry := range entries {
		servings := entry.Servings
		if servings <= 0 {
			servings = 1
		}
		dayTotals := totalsByDay[entry.DayDate]
		if dayTotals == nil {
			dayTotals = map[string]float64{}
		}
		for nutrientKey, perServing := range parseMealPlanEntryMicronutrients(entry) {
			dayTotals[nutrientKey] += perServing * servings
		}
		totalsByDay[entry.DayDate] = dayTotals
	}

	dayCount := len(totalsByDay)
	averages := map[string]float64{}
	for _, dayTotals := range totalsByDay {
		for nutrientKey, total := range dayTotals {
			averages[nutrientKey] += total
		}
	}
	if dayCount > 0 {
		for nutrientKey := range averages {
			averages[nutrientKey] /= float64(dayCount)
		}
	}

	deficiencies := []string{}
	excess := []string{}
	coverageSum := 0.0
	nutrientCount := 0
	for _, metadata := range canonicalMicronutrientMetadata {
		recommended := micronutrientReferenceDailyValues[metadata.Key]
		percentOfRda := 0.0
		if recommended > 0 {
			percentOfRda = (averages[metadata.Key] / recommended) * 100.0
		}
		coverageSum += math.Min(100.0, percentOfRda)
		nutrientCount++
		if metadata.Key == "sodium_mg" {
			if percentOfRda > micronutrientSodiumExcessLimit {
				excess = append(excess, metadata.Key)
			}
			continue
		}
		status := resolveMicronutrientStatus(metadata.Key, percentOfRda)
		if status == "deficient" {
			deficiencies = append(deficiencies, metadata.Key)
		} else if status == "excess" {
			excess = append(excess, metadata.Key)
		}
	}

	percentage := 0
	if nutrientCount > 0 {
		percentage = int(math.Round(coverageSum / float64(nutrientCount)))
	}

	return MealPlanMicronutrientCoverage{
		Percentage:   percentage,
		Deficiencies: deficiencies,
		Excess:       excess,
	}
}

// computeMealPlanWeeklyTrends derives protein consistency and fiber/sugar directionality from daily totals.
func computeMealPlanWeeklyTrends(entries []models.MealPlanEntry) MealPlanWeeklyTrends {
	dailyProtein := []float64{}
	dailyFiber := []float64{}
	dailyCarbs := []float64{}

	proteinByDay := map[string]float64{}
	fiberByDay := map[string]float64{}
	carbsByDay := map[string]float64{}
	orderedDays := []string{}
	seenDays := map[string]struct{}{}

	for _, entry := range entries {
		servings := entry.Servings
		if servings <= 0 {
			servings = 1
		}
		facts := parseMealPlanEntryNutrition(entry)
		micronutrients := parseMealPlanEntryMicronutrients(entry)
		if _, seen := seenDays[entry.DayDate]; !seen {
			seenDays[entry.DayDate] = struct{}{}
			orderedDays = append(orderedDays, entry.DayDate)
		}
		proteinByDay[entry.DayDate] += facts.Protein * servings
		fiberByDay[entry.DayDate] += micronutrients["fiber_g"] * servings
		carbsByDay[entry.DayDate] += facts.Carbs * servings
	}

	sortStrings(orderedDays)
	for _, dayDate := range orderedDays {
		dailyProtein = append(dailyProtein, proteinByDay[dayDate])
		dailyFiber = append(dailyFiber, fiberByDay[dayDate])
		dailyCarbs = append(dailyCarbs, carbsByDay[dayDate])
	}

	return MealPlanWeeklyTrends{
		ProteinConsistency: classifyMealPlanConsistency(dailyProtein),
		FiberTrend:         classifyMealPlanTrend(dailyFiber),
		SugarTrend:         classifyMealPlanTrend(dailyCarbs),
	}
}

// computeMealPlanSustainabilityMetrics estimates plant-to-animal ingredient ratio and seasonal produce share.
func computeMealPlanSustainabilityMetrics(
	entries []models.MealPlanEntry,
	catalogMap map[string]models.Ingredient,
) MealPlanSustainabilityMetrics {
	plantCount := 0
	animalCount := 0
	seasonalCount := 0
	totalClassified := 0

	for _, entry := range entries {
		var ingredients []models.MealPlanIngredient
		_ = json.Unmarshal([]byte(entry.IngredientsJSON), &ingredients)
		for _, ingredient := range ingredients {
			catalogIngredient, found := resolveMealPlanCatalogIngredient(ingredient, catalogMap)
			if found {
				totalClassified++
				if isAnimalIngredientCategory(catalogIngredient.Category) {
					animalCount++
				} else {
					plantCount++
				}
				if isSeasonalIngredientCategory(catalogIngredient.Category) {
					seasonalCount++
				}
			}
		}
	}

	ratio := 0.0
	if animalCount > 0 {
		ratio = roundToOneDecimalPlace(float64(plantCount) / float64(animalCount))
	} else if plantCount > 0 {
		ratio = float64(plantCount)
	}

	seasonalPercentage := 0
	if totalClassified > 0 {
		seasonalPercentage = int(math.Round(float64(seasonalCount) / float64(totalClassified) * 100.0))
	}

	return MealPlanSustainabilityMetrics{
		PlantToAnimalRatio:           ratio,
		SeasonalIngredientPercentage: seasonalPercentage,
	}
}

// resolveMealPlanCatalogIngredient resolves a meal plan ingredient against the catalog map by ID then label.
func resolveMealPlanCatalogIngredient(
	ingredient models.MealPlanIngredient,
	catalogMap map[string]models.Ingredient,
) (models.Ingredient, bool) {
	if trimmedID := strings.ToLower(strings.TrimSpace(ingredient.ID)); trimmedID != "" {
		if resolved, exists := catalogMap["id:"+trimmedID]; exists {
			return resolved, true
		}
	}
	if trimmedLabel := strings.ToLower(strings.TrimSpace(ingredient.Name)); trimmedLabel != "" {
		if resolved, exists := catalogMap["label:"+trimmedLabel]; exists {
			return resolved, true
		}
	}
	return models.Ingredient{}, false
}

// parseMealPlanEntryMicronutrients decodes an entry's MicronutrientsJSON into a non-nil float map.
func parseMealPlanEntryMicronutrients(entry models.MealPlanEntry) map[string]float64 {
	var micronutrients map[string]float64
	if strings.TrimSpace(entry.MicronutrientsJSON) == "" {
		return map[string]float64{}
	}
	if unmarshalError := json.Unmarshal([]byte(entry.MicronutrientsJSON), &micronutrients); unmarshalError != nil || micronutrients == nil {
		return map[string]float64{}
	}
	return micronutrients
}

// isAnimalIngredientCategory reports whether an ingredient category maps to animal-derived ingredients.
func isAnimalIngredientCategory(category string) bool {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "meat-seafood", "dairy":
		return true
	default:
		return false
	}
}

// isSeasonalIngredientCategory reports whether an ingredient category represents fresh produce (seasonal proxy).
func isSeasonalIngredientCategory(category string) bool {
	return strings.ToLower(strings.TrimSpace(category)) == "produce"
}

// clampMealPlanScore clamps a score to the inclusive [0, 10] range.
func clampMealPlanScore(score float64) float64 {
	if score < 0 {
		return 0
	}
	if score > 10 {
		return 10
	}
	return score
}

// classifyMealPlanConsistency returns "high", "medium", or "low" based on the coefficient of variation of daily values.
func classifyMealPlanConsistency(values []float64) string {
	if len(values) < 2 {
		return "high"
	}
	mean := 0.0
	for _, value := range values {
		mean += value
	}
	mean /= float64(len(values))
	if mean <= 0 {
		return "high"
	}
	variance := 0.0
	for _, value := range values {
		variance += math.Pow(value-mean, 2)
	}
	coefficientOfVariation := math.Sqrt(variance/float64(len(values))) / mean
	switch {
	case coefficientOfVariation <= 0.2:
		return "high"
	case coefficientOfVariation <= 0.5:
		return "medium"
	default:
		return "low"
	}
}

// classifyMealPlanTrend returns "increasing", "decreasing", or "stable" by comparing the first and second halves.
func classifyMealPlanTrend(values []float64) string {
	if len(values) < 2 {
		return "stable"
	}
	midpoint := len(values) / 2
	firstHalf := averageMealPlanValues(values[:midpoint])
	secondHalf := averageMealPlanValues(values[midpoint:])
	difference := secondHalf - firstHalf
	threshold := math.Max(1.0, math.Abs(firstHalf)*0.05)
	switch {
	case difference > threshold:
		return "increasing"
	case difference < -threshold:
		return "decreasing"
	default:
		return "stable"
	}
}

// averageMealPlanValues computes the arithmetic mean of a non-empty float slice.
func averageMealPlanValues(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	total := 0.0
	for _, value := range values {
		total += value
	}
	return total / float64(len(values))
}

// sortStrings sorts a string slice in place (ascending) for deterministic day ordering.
func sortStrings(values []string) {
	for index := 1; index < len(values); index++ {
		current := values[index]
		position := index - 1
		for position >= 0 && values[position] > current {
			values[position+1] = values[position]
			position--
		}
		values[position+1] = current
	}
}
