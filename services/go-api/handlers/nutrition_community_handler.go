// This file implements the authenticated Slice 6A community & quality HTTP handlers:
// GET /api/nutrition/feedback-history, GET/POST /api/nutrition/recipes/{id}/reviews,
// GET /api/nutrition/moderation/queue, POST /api/nutrition/moderation/{entityType}/{id},
// and GET /api/nutrition/analysis/micronutrients. Every read/write is scoped strictly to the
// authenticated session's user_id, and the feedback summary is PII-free.
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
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
	maximumFeedbackHistoryLimit     = 25
	minimumMicronutrientDays        = 1
	maximumMicronutrientDays        = 30
	defaultMicronutrientDays        = 7
	micronutrientDeficientThreshold = 70.0
	micronutrientSodiumExcessLimit  = 150.0
	micronutrientGeneralExcessLimit = 200.0
	micronutrientSuggestedFoodLimit = 3
	maximumCompactPreferencePhrases = 8
)

// canonicalMicronutrientMetadata maps each tracked nutrient key to its human label and unit, in deterministic order.
var canonicalMicronutrientMetadata = []micronutrientMetadata{
	{Key: "vitamin_d_mcg", Label: "Vitamin D", Unit: "mcg"},
	{Key: "vitamin_b12_mcg", Label: "Vitamin B12", Unit: "mcg"},
	{Key: "vitamin_c_mg", Label: "Vitamin C", Unit: "mg"},
	{Key: "iron_mg", Label: "Iron", Unit: "mg"},
	{Key: "calcium_mg", Label: "Calcium", Unit: "mg"},
	{Key: "magnesium_mg", Label: "Magnesium", Unit: "mg"},
	{Key: "potassium_mg", Label: "Potassium", Unit: "mg"},
	{Key: "sodium_mg", Label: "Sodium", Unit: "mg"},
	{Key: "fiber_g", Label: "Fiber", Unit: "g"},
}

// micronutrientMetadata pairs a nutrient key with its display label and unit.
type micronutrientMetadata struct {
	Key   string
	Label string
	Unit  string
}

// NutritionFeedbackHistoryResponse is the JSON response for GET /api/nutrition/feedback-history.
type NutritionFeedbackHistoryResponse struct {
	Events  []models.NutritionFeedbackEvent `json:"events"`
	Summary string                          `json:"summary"`
}

// RecipeReviewsResponse is the JSON response for GET /api/nutrition/recipes/{id}/reviews.
type RecipeReviewsResponse struct {
	Reviews       []models.RecipeReview `json:"reviews"`
	AverageRating float64               `json:"averageRating"`
	ReviewCount   int                   `json:"reviewCount"`
	IsVerified    bool                  `json:"isVerified"`
}

// CreateRecipeReviewRequestPayload is the request body for POST /api/nutrition/recipes/{id}/reviews.
type CreateRecipeReviewRequestPayload struct {
	Rating  int    `json:"rating"`
	Comment string `json:"comment"`
}

// CreateRecipeReviewResponse is the JSON response for POST /api/nutrition/recipes/{id}/reviews.
type CreateRecipeReviewResponse struct {
	Review        models.RecipeReview `json:"review"`
	AverageRating float64             `json:"averageRating"`
	ReviewCount   int                 `json:"reviewCount"`
}

// ModerateEntityRequestPayload is the request body for POST /api/nutrition/moderation/{entityType}/{id}.
type ModerateEntityRequestPayload struct {
	Action string `json:"action"`
	Verify bool   `json:"verify"`
}

// MicronutrientStatusItem reports the average intake and RDA status for one nutrient.
type MicronutrientStatusItem struct {
	Key              string  `json:"key"`
	Label            string  `json:"label"`
	Unit             string  `json:"unit"`
	AverageIntake    float64 `json:"averageIntake"`
	RecommendedDaily float64 `json:"recommendedDaily"`
	PercentOfRda     float64 `json:"percentOfRda"`
	Status           string  `json:"status"`
}

// MicronutrientSuggestedFood is one allergen-safe catalog ingredient suggested for a deficient nutrient.
type MicronutrientSuggestedFood struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Unit      string   `json:"unit"`
	Quantity  float64  `json:"quantity"`
	Value     float64  `json:"value"`
	Allergens []string `json:"allergens"`
}

// MicronutrientSuggestedFoodGroup groups top ingredient suggestions for a single deficient nutrient.
type MicronutrientSuggestedFoodGroup struct {
	NutrientKey string                       `json:"nutrientKey"`
	Foods       []MicronutrientSuggestedFood `json:"foods"`
}

// MicronutrientAnalysisResponse is the JSON response for GET /api/nutrition/analysis/micronutrients.
type MicronutrientAnalysisResponse struct {
	Nutrients          []MicronutrientStatusItem         `json:"nutrients"`
	CoveragePercentage float64                           `json:"coveragePercentage"`
	Deficiencies       []string                          `json:"deficiencies"`
	Excess             []string                          `json:"excess"`
	SuggestedFoods     []MicronutrientSuggestedFoodGroup `json:"suggestedFoods"`
}

// NutritionCommunityHandler coordinates authenticated community feedback, review, moderation, and micronutrient endpoints.
type NutritionCommunityHandler struct {
	nutritionCommunityRepository  repositories.NutritionCommunityRepository
	nutritionCatalogRepository    repositories.NutritionCatalogRepository
	nutritionLogRepository        repositories.NutritionLogRepository
	nutritionPreferenceRepository repositories.NutritionPreferenceRepository
	healthProfileRepository       repositories.HealthProfileRepository
	sessionRepository             repositories.UserSessionRepository
	embeddingClient               nutrition.NutritionEmbeddingClient
	jwtSecret                     string
}

// NewNutritionCommunityHandler constructs a NutritionCommunityHandler after validating required dependencies.
func NewNutritionCommunityHandler(
	nutritionCommunityRepository repositories.NutritionCommunityRepository,
	nutritionCatalogRepository repositories.NutritionCatalogRepository,
	nutritionLogRepository repositories.NutritionLogRepository,
	nutritionPreferenceRepository repositories.NutritionPreferenceRepository,
	healthProfileRepository repositories.HealthProfileRepository,
	sessionRepository repositories.UserSessionRepository,
	jwtSecret string,
) (*NutritionCommunityHandler, error) {
	if nutritionCommunityRepository == nil {
		return nil, errors.New("nutrition community repository must not be nil")
	}
	if nutritionCatalogRepository == nil {
		return nil, errors.New("nutrition catalog repository must not be nil")
	}
	if nutritionLogRepository == nil {
		return nil, errors.New("nutrition log repository must not be nil")
	}
	if nutritionPreferenceRepository == nil {
		return nil, errors.New("nutrition preference repository must not be nil")
	}
	if healthProfileRepository == nil {
		return nil, errors.New("health profile repository must not be nil")
	}
	if sessionRepository == nil {
		return nil, errors.New("session repository must not be nil")
	}
	trimmedJWTSecret := strings.TrimSpace(jwtSecret)
	if trimmedJWTSecret == "" {
		return nil, errors.New("JWT secret must not be empty")
	}

	return &NutritionCommunityHandler{
		nutritionCommunityRepository:  nutritionCommunityRepository,
		nutritionCatalogRepository:    nutritionCatalogRepository,
		nutritionLogRepository:        nutritionLogRepository,
		nutritionPreferenceRepository: nutritionPreferenceRepository,
		healthProfileRepository:       healthProfileRepository,
		sessionRepository:             sessionRepository,
		jwtSecret:                     trimmedJWTSecret,
	}, nil
}

// SetNutritionEmbeddingClient injects the optional py-ai embedding client used to embed approved recipes.
func (handler *NutritionCommunityHandler) SetNutritionEmbeddingClient(embeddingClient nutrition.NutritionEmbeddingClient) {
	if embeddingClient != nil {
		handler.embeddingClient = embeddingClient
	}
}

// authenticateSessionFromRequest validates the access_token cookie and returns the active session.
func (handler *NutritionCommunityHandler) authenticateSessionFromRequest(request *http.Request) (*models.Session, error) {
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

// HandleGetFeedbackHistory handles GET /api/nutrition/feedback-history, returning the user's recent 25 events
// plus a compact PII-free preference history summary.
func (handler *NutritionCommunityHandler) HandleGetFeedbackHistory(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	events, listError := handler.nutritionCommunityRepository.ListRecentNutritionFeedbackEvents(
		request.Context(), sessionRecord.UserID, maximumFeedbackHistoryLimit,
	)
	if listError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load feedback history")
		return
	}

	WriteJSONResponse(responseWriter, http.StatusOK, NutritionFeedbackHistoryResponse{
		Events:  events,
		Summary: BuildCompactPreferenceHistorySummary(events),
	})
}

// HandleListRecipeReviews handles GET /api/nutrition/recipes/{id}/reviews, returning approved reviews plus the
// authenticated user's own review together with the recipe's rating summary and verified badge.
func (handler *NutritionCommunityHandler) HandleListRecipeReviews(responseWriter http.ResponseWriter, request *http.Request) {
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
		request.Context(), request.PathValue("id"), sessionRecord.UserID,
	)
	if lookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load recipe")
		return
	}
	if recipeRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Recipe not found")
		return
	}

	reviews, reviewError := handler.nutritionCommunityRepository.ListRecipeReviewsForViewer(
		request.Context(), recipeRecord.ID, sessionRecord.UserID,
	)
	if reviewError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load reviews")
		return
	}

	WriteJSONResponse(responseWriter, http.StatusOK, RecipeReviewsResponse{
		Reviews:       reviews,
		AverageRating: recipeRecord.AverageRating,
		ReviewCount:   recipeRecord.ReviewCount,
		IsVerified:    recipeRecord.IsVerified,
	})
}

// HandleCreateRecipeReview handles POST /api/nutrition/recipes/{id}/reviews, creating or updating the user's
// 1..5 rating and comment, recomputing the recipe rating, and recording a Q2 rate feedback event.
func (handler *NutritionCommunityHandler) HandleCreateRecipeReview(responseWriter http.ResponseWriter, request *http.Request) {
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
		request.Context(), request.PathValue("id"), sessionRecord.UserID,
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
	var payload CreateRecipeReviewRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}
	if payload.Rating < 1 || payload.Rating > 5 {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "rating must be between 1 and 5")
		return
	}

	moderationStatus := models.RecipeReviewModerationStatusApproved
	if strings.TrimSpace(payload.Comment) != "" {
		moderationStatus = models.RecipeReviewModerationStatusPending
	}

	reviewToSave := &models.RecipeReview{
		RecipeID:         recipeRecord.ID,
		UserID:           sessionRecord.UserID,
		Rating:           payload.Rating,
		Comment:          strings.TrimSpace(payload.Comment),
		ModerationStatus: moderationStatus,
	}
	savedReview, saveError := handler.nutritionCommunityRepository.UpsertRecipeReview(request.Context(), reviewToSave)
	if saveError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to save review")
		return
	}

	updatedRecipe, ratingError := handler.nutritionCommunityRepository.ComputeAndUpdateRecipeRating(request.Context(), recipeRecord.ID)
	if ratingError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to update recipe rating")
		return
	}

	recordNutritionFeedbackEventBestEffort(
		request.Context(),
		handler.nutritionCommunityRepository,
		sessionRecord.UserID,
		models.NutritionFeedbackEventTypeRate,
		recipeRecord.Title,
		strconv.Itoa(payload.Rating),
	)

	WriteJSONResponse(responseWriter, http.StatusOK, CreateRecipeReviewResponse{
		Review:        *savedReview,
		AverageRating: dereferenceRecipeAverageRating(updatedRecipe),
		ReviewCount:   dereferenceRecipeReviewCount(updatedRecipe),
	})
}

// HandleGetModerationQueue handles GET /api/nutrition/moderation/queue, listing pending reviews and recipes.
func (handler *NutritionCommunityHandler) HandleGetModerationQueue(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if _, authError := handler.authenticateSessionFromRequest(request); authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	queue, queueError := handler.nutritionCommunityRepository.ListModerationQueue(request.Context())
	if queueError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load moderation queue")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusOK, queue)
}

// HandleModerateEntity handles POST /api/nutrition/moderation/{entityType}/{id}, applying an approve/reject action.
func (handler *NutritionCommunityHandler) HandleModerateEntity(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if _, authError := handler.authenticateSessionFromRequest(request); authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumRecipeRequestBodyBytes)
	var payload ModerateEntityRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}

	entityType := request.PathValue("entityType")
	entityID := request.PathValue("id")
	moderationError := handler.nutritionCommunityRepository.ModerateEntity(
		request.Context(),
		entityType,
		entityID,
		payload.Action,
		payload.Verify,
	)
	if moderationError != nil {
		if errors.Is(moderationError, repositories.ErrNutritionCommunityEntityNotFound) {
			writeNutritionJSONError(responseWriter, http.StatusNotFound, "Moderation entity not found")
			return
		}
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, moderationError.Error())
		return
	}
	if strings.EqualFold(strings.TrimSpace(entityType), repositories.NutritionCommunityEntityRecipe) &&
		strings.EqualFold(strings.TrimSpace(payload.Action), repositories.NutritionCommunityActionApprove) {
		handler.embedApprovedRecipeBestEffort(request.Context(), entityID)
	}
	WriteJSONResponse(responseWriter, http.StatusOK, map[string]string{"message": "Moderation applied"})
}

// embedApprovedRecipeBestEffort generates and persists a missing 384-dimension embedding for an approved
// community recipe without failing moderation when py-ai is unavailable; warnings contain no recipe content.
func (handler *NutritionCommunityHandler) embedApprovedRecipeBestEffort(ctx context.Context, recipeID string) {
	if handler.embeddingClient == nil {
		return
	}

	recipeRecord, lookupError := handler.nutritionCatalogRepository.FindRecipeByID(ctx, strings.TrimSpace(recipeID))
	if lookupError != nil || recipeRecord == nil {
		log.Printf("nutrition community: unable to load approved recipe for embedding")
		return
	}
	if recipeRecord.Embedding != nil {
		return
	}

	vectors, embedError := handler.embeddingClient.EmbedTexts(ctx, []string{recipeRecord.BuildEmbeddingText()})
	if embedError != nil || len(vectors) != 1 || len(vectors[0].Slice()) != models.NutritionEmbeddingDimensionCount {
		log.Printf("nutrition community: failed to generate embedding for approved recipe")
		return
	}

	if updateError := handler.nutritionCatalogRepository.UpdateRecipeEmbeddingByID(ctx, recipeRecord.ID, vectors[0]); updateError != nil {
		log.Printf("nutrition community: failed to persist embedding for approved recipe")
	}
}

// HandleGetMicronutrientAnalysis handles GET /api/nutrition/analysis/micronutrients?days=7, comparing the user's
// average daily micronutrient intake against canonical RDAs and suggesting top allergen-safe foods per deficiency.
func (handler *NutritionCommunityHandler) HandleGetMicronutrientAnalysis(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	days, daysError := parseOptionalIntQueryParam(request.URL.Query().Get("days"), defaultMicronutrientDays)
	if daysError != nil || days < minimumMicronutrientDays || days > maximumMicronutrientDays {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "days must be an integer between 1 and 30")
		return
	}

	startDate, endDate := resolveMicronutrientDateWindow(days)
	logs, listError := handler.nutritionLogRepository.ListNutritionLogsByUserAndDateRange(
		request.Context(), sessionRecord.UserID, startDate, endDate,
	)
	if listError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load nutrition logs")
		return
	}

	profileRecord, _ := handler.healthProfileRepository.FindHealthProfileByUserID(request.Context(), sessionRecord.UserID)
	preferenceRecord, _ := handler.nutritionPreferenceRepository.FindNutritionPreferenceByUserID(request.Context(), sessionRecord.UserID)
	allergies := resolveCommunityUserAllergies(profileRecord, preferenceRecord)

	response := buildMicronutrientAnalysisResponse(request.Context(), handler, logs, allergies)
	WriteJSONResponse(responseWriter, http.StatusOK, response)
}

// resolveCommunityUserAllergies derives canonical allergy slugs from the user's saved NutritionPreference
// or falls back to the Part 1 HealthProfile dietary restrictions.
func resolveCommunityUserAllergies(
	profileRecord *models.HealthProfile,
	preferenceRecord *models.NutritionPreference,
) []string {
	if preferenceRecord != nil {
		return unmarshalStringSliceJSON(preferenceRecord.AllergiesJSON)
	}
	if profileRecord != nil {
		_, allergies := nutrition.NormalizeHealthProfileDietaryAndAllergySlugs(
			profileRecord.DietaryPreferencesJSON,
			profileRecord.DietaryRestrictionsJSON,
		)
		return allergies
	}
	return []string{}
}

// buildMicronutrientAnalysisResponse aggregates logs by day, computes RDA coverage, and resolves deficiency foods.
func buildMicronutrientAnalysisResponse(
	ctx context.Context,
	handler *NutritionCommunityHandler,
	logs []models.NutritionLog,
	allergies []string,
) MicronutrientAnalysisResponse {
	averages, distinctDays := aggregateMicronutrientDailyAverages(logs)

	nutrients := make([]MicronutrientStatusItem, 0, len(canonicalMicronutrientMetadata))
	deficiencies := make([]string, 0)
	excess := make([]string, 0)
	coverageSum := 0.0

	for _, metadata := range canonicalMicronutrientMetadata {
		recommended := micronutrientReferenceDailyValues[metadata.Key]
		averageIntake := roundToTwoDecimalPlaces(averages[metadata.Key])
		percentOfRda := 0.0
		if recommended > 0 {
			percentOfRda = roundToOneDecimalPlace((averageIntake / recommended) * 100.0)
		}
		status := resolveMicronutrientStatus(metadata.Key, percentOfRda)
		if status == "deficient" {
			deficiencies = append(deficiencies, metadata.Key)
		} else if status == "excess" {
			excess = append(excess, metadata.Key)
		}
		coverageSum += math.Min(100.0, percentOfRda)
		nutrients = append(nutrients, MicronutrientStatusItem{
			Key:              metadata.Key,
			Label:            metadata.Label,
			Unit:             metadata.Unit,
			AverageIntake:    averageIntake,
			RecommendedDaily: recommended,
			PercentOfRda:     percentOfRda,
			Status:           status,
		})
	}

	coveragePercentage := 0.0
	if len(nutrients) > 0 {
		coveragePercentage = roundToTwoDecimalPlaces(coverageSum / float64(len(nutrients)))
	}
	_ = distinctDays

	suggestedFoods := handler.resolveDeficiencySuggestedFoods(ctx, deficiencies, allergies)

	return MicronutrientAnalysisResponse{
		Nutrients:          nutrients,
		CoveragePercentage: coveragePercentage,
		Deficiencies:       deficiencies,
		Excess:             excess,
		SuggestedFoods:     suggestedFoods,
	}
}

// aggregateMicronutrientDailyAverages sums micronutrients across logs and averages by distinct logged day count.
func aggregateMicronutrientDailyAverages(logs []models.NutritionLog) (map[string]float64, int) {
	totals := map[string]float64{}
	distinctDays := map[string]struct{}{}
	for _, logRecord := range logs {
		distinctDays[logRecord.LogDate] = struct{}{}
		for nutrientKey, amount := range parseNutritionMicronutrientsJSON(logRecord.MicronutrientsJSON) {
			totals[nutrientKey] += amount
		}
	}

	averages := map[string]float64{}
	dayCount := len(distinctDays)
	if dayCount > 0 {
		for nutrientKey, total := range totals {
			averages[nutrientKey] = total / float64(dayCount)
		}
	}
	return averages, dayCount
}

// resolveMicronutrientStatus classifies a nutrient as deficient, optimal, or excess using threshold percentages.
// Sodium is never treated as deficient: up to 150% of its daily limit is optimal and above 150% is excess.
func resolveMicronutrientStatus(nutrientKey string, percentOfRda float64) string {
	if nutrientKey == "sodium_mg" {
		if percentOfRda > micronutrientSodiumExcessLimit {
			return "excess"
		}
		return "optimal"
	}
	if percentOfRda < micronutrientDeficientThreshold {
		return "deficient"
	}
	if percentOfRda > micronutrientGeneralExcessLimit {
		return "excess"
	}
	return "optimal"
}

// resolveDeficiencySuggestedFoods returns top allergen-safe catalog ingredients for each deficient nutrient.
func (handler *NutritionCommunityHandler) resolveDeficiencySuggestedFoods(
	ctx context.Context,
	deficiencies []string,
	allergies []string,
) []MicronutrientSuggestedFoodGroup {
	lookupRepository, supportsLookup := handler.nutritionCatalogRepository.(repositories.TopRichIngredientLookupRepository)
	if !supportsLookup {
		return []MicronutrientSuggestedFoodGroup{}
	}

	groups := make([]MicronutrientSuggestedFoodGroup, 0, len(deficiencies))
	for _, nutrientKey := range deficiencies {
		ingredients, lookupError := lookupRepository.FindTopRichIngredientsByMicronutrient(
			ctx, nutrientKey, micronutrientSuggestedFoodLimit, allergies,
		)
		if lookupError != nil || len(ingredients) == 0 {
			continue
		}
		foods := make([]MicronutrientSuggestedFood, 0, len(ingredients))
		for _, ingredient := range ingredients {
			foods = append(foods, MicronutrientSuggestedFood{
				ID:        ingredient.ID,
				Label:     ingredient.Label,
				Unit:      ingredient.Unit,
				Quantity:  ingredient.Quantity,
				Value:     micronutrientValueForKey(ingredient.Micronutrients, nutrientKey),
				Allergens: ingredient.Allergens,
			})
		}
		groups = append(groups, MicronutrientSuggestedFoodGroup{NutrientKey: nutrientKey, Foods: foods})
	}
	return groups
}

// micronutrientValueForKey extracts one micronutrient scalar by canonical key.
func micronutrientValueForKey(micronutrients models.Micronutrients, nutrientKey string) float64 {
	switch nutrientKey {
	case "vitamin_d_mcg":
		return micronutrients.VitaminDMcg
	case "vitamin_b12_mcg":
		return micronutrients.VitaminB12Mcg
	case "vitamin_c_mg":
		return micronutrients.VitaminCMg
	case "iron_mg":
		return micronutrients.IronMg
	case "calcium_mg":
		return micronutrients.CalciumMg
	case "magnesium_mg":
		return micronutrients.MagnesiumMg
	case "potassium_mg":
		return micronutrients.PotassiumMg
	case "sodium_mg":
		return micronutrients.SodiumMg
	case "fiber_g":
		return micronutrients.FiberG
	default:
		return 0
	}
}

// resolveMicronutrientDateWindow computes the inclusive [startDate, endDate] ISO 8601 window for the last `days` days.
func resolveMicronutrientDateWindow(days int) (string, string) {
	endDate := time.Now().UTC()
	startDate := endDate.AddDate(0, 0, -(days - 1))
	return startDate.Format("2006-01-02"), endDate.Format("2006-01-02")
}

// BuildCompactPreferenceHistorySummary renders a short PII-free summary of recent feedback events.
func BuildCompactPreferenceHistorySummary(events []models.NutritionFeedbackEvent) string {
	if len(events) == 0 {
		return ""
	}
	parts := make([]string, 0, maximumCompactPreferencePhrases)
	for _, event := range events {
		if len(parts) >= maximumCompactPreferencePhrases {
			break
		}
		if phrase := renderFeedbackEventPhrase(event); phrase != "" {
			parts = append(parts, phrase)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "Recent user preferences: " + strings.Join(parts, "; ") + "."
}

// renderFeedbackEventPhrase converts a single feedback event into a compact human-readable phrase.
func renderFeedbackEventPhrase(event models.NutritionFeedbackEvent) string {
	entity := strings.TrimSpace(event.EntityID)
	summary := strings.TrimSpace(event.Summary)
	switch event.EventType {
	case models.NutritionFeedbackEventTypeRate:
		if entity == "" {
			return ""
		}
		rating := summary
		if rating == "" {
			rating = "5"
		}
		return "rated '" + entity + "' " + rating + "/5"
	case models.NutritionFeedbackEventTypeSwap:
		if entity == "" {
			return ""
		}
		if summary != "" {
			return "swapped '" + entity + "' with '" + summary + "'"
		}
		return "swapped out '" + entity + "'"
	case models.NutritionFeedbackEventTypeSelectAlternative:
		if entity == "" {
			return ""
		}
		return "selected alternative '" + entity + "'"
	case models.NutritionFeedbackEventTypeSubstitute:
		if entity == "" {
			return ""
		}
		return "substituted '" + entity + "'"
	case models.NutritionFeedbackEventTypeRegenerate:
		if entity == "" {
			return "regenerated meal"
		}
		if summary != "" {
			return "regenerated " + summary + " ('" + entity + "')"
		}
		return "regenerated " + entity
	default:
		return ""
	}
}

// truncateFeedbackEntityIdentifier trims and caps entityID to 64 runes to match the varchar(64) column.
func truncateFeedbackEntityIdentifier(rawEntityID string) string {
	trimmed := strings.TrimSpace(rawEntityID)
	runes := []rune(trimmed)
	if len(runes) <= 64 {
		return trimmed
	}
	return string(runes[:64])
}

// recordNutritionFeedbackEventBestEffort records a Q2 feedback event without failing the request on error.
func recordNutritionFeedbackEventBestEffort(
	ctx context.Context,
	communityRepository repositories.NutritionCommunityRepository,
	userID string,
	eventType string,
	entityID string,
	summary string,
) {
	if communityRepository == nil {
		return
	}
	_, _ = communityRepository.RecordNutritionFeedbackEvent(ctx, &models.NutritionFeedbackEvent{
		UserID:    userID,
		EventType: eventType,
		EntityID:  truncateFeedbackEntityIdentifier(entityID),
		Summary:   strings.TrimSpace(summary),
	})
}

// dereferenceRecipeAverageRating returns the recipe's average rating or 0 when the recipe is nil.
func dereferenceRecipeAverageRating(recipeRecord *models.Recipe) float64 {
	if recipeRecord == nil {
		return 0
	}
	return recipeRecord.AverageRating
}

// dereferenceRecipeReviewCount returns the recipe's review count or 0 when the recipe is nil.
func dereferenceRecipeReviewCount(recipeRecord *models.Recipe) int {
	if recipeRecord == nil {
		return 0
	}
	return recipeRecord.ReviewCount
}

// roundToOneDecimalPlace rounds value to 1 decimal place.
func roundToOneDecimalPlace(value float64) float64 {
	return math.Round(value*10) / 10
}
