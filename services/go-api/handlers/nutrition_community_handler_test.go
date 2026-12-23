// This file contains unit tests for NutritionCommunityHandler covering:
// - 401 Unauthorized on all six community/micronutrient routes
// - 400 validation for rating bounds, micronutrient days, and moderation action/entity type
// - Q2 feedback history listing + compact PII-free preference summary
// - Q3 micronutrient analysis with deficiency detection and allergen-safe food suggestions
// - Q4 recipe reviews/ratings, moderation queue, and approve/reject moderation transitions
// - Q5 deterministic enhanced meal plan metrics
package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/pgvector/pgvector-go"
	"nutrysync/go-api/auth"
	"nutrysync/go-api/models"
	"nutrysync/go-api/repositories"
)

// inMemoryNutritionCommunityRepository is a user-scoped in-memory NutritionCommunityRepository fake
// faithfully mirroring the real GORM repository's validation and rating recomputation behavior.
type inMemoryNutritionCommunityRepository struct {
	feedbackEvents []models.NutritionFeedbackEvent
	reviews        map[string]models.RecipeReview
	reviewKeys     map[string]string
	catalog        *inMemoryNutritionCatalogRepository
}

func newInMemoryNutritionCommunityRepository(catalog *inMemoryNutritionCatalogRepository) *inMemoryNutritionCommunityRepository {
	return &inMemoryNutritionCommunityRepository{
		reviews:    make(map[string]models.RecipeReview),
		reviewKeys: make(map[string]string),
		catalog:    catalog,
	}
}

// findCommunityRecipeIndex returns the index of a recipe in the shared catalog slice or -1.
func findCommunityRecipeIndex(catalog *inMemoryNutritionCatalogRepository, recipeID string) int {
	for index := range catalog.recipes {
		if catalog.recipes[index].ID == recipeID {
			return index
		}
	}
	return -1
}

func (repository *inMemoryNutritionCommunityRepository) RecordNutritionFeedbackEvent(
	_ context.Context,
	event *models.NutritionFeedbackEvent,
) (*models.NutritionFeedbackEvent, error) {
	if event == nil || strings.TrimSpace(event.UserID) == "" {
		return nil, errors.New("nutrition feedback event user ID must not be empty")
	}
	if !models.IsCanonicalNutritionFeedbackEventType(event.EventType) {
		return nil, errors.New("unsupported nutrition feedback event type")
	}
	stored := *event
	if strings.TrimSpace(stored.ID) == "" {
		stored.ID = fmt.Sprintf("feedback-%d", len(repository.feedbackEvents)+1)
	}
	if stored.CreatedAt.IsZero() {
		stored.CreatedAt = time.Now().UTC()
	}
	repository.feedbackEvents = append(repository.feedbackEvents, stored)
	return &stored, nil
}

func (repository *inMemoryNutritionCommunityRepository) ListRecentNutritionFeedbackEvents(
	_ context.Context,
	userID string,
	limit int,
) ([]models.NutritionFeedbackEvent, error) {
	events := make([]models.NutritionFeedbackEvent, 0)
	for _, event := range repository.feedbackEvents {
		if event.UserID != userID {
			continue
		}
		events = append(events, event)
	}
	sort.SliceStable(events, func(left, right int) bool {
		return events[left].CreatedAt.After(events[right].CreatedAt)
	})
	resolvedLimit := limit
	if resolvedLimit <= 0 {
		resolvedLimit = maximumFeedbackHistoryLimit
	}
	if resolvedLimit > maximumFeedbackHistoryLimit {
		resolvedLimit = maximumFeedbackHistoryLimit
	}
	if resolvedLimit < len(events) {
		events = events[:resolvedLimit]
	}
	return events, nil
}

func (repository *inMemoryNutritionCommunityRepository) UpsertRecipeReview(
	_ context.Context,
	review *models.RecipeReview,
) (*models.RecipeReview, error) {
	if review == nil || strings.TrimSpace(review.RecipeID) == "" || strings.TrimSpace(review.UserID) == "" {
		return nil, errors.New("recipe review recipe and user IDs must not be empty")
	}
	if review.Rating < 1 || review.Rating > 5 {
		return nil, errors.New("recipe review rating must be between 1 and 5")
	}
	nowUTC := time.Now().UTC()
	reviewKey := review.RecipeID + "|" + review.UserID
	stored := *review
	if existingID, exists := repository.reviewKeys[reviewKey]; exists {
		existing := repository.reviews[existingID]
		stored.ID = existing.ID
		stored.CreatedAt = existing.CreatedAt
		stored.UpdatedAt = nowUTC
	} else {
		stored.ID = fmt.Sprintf("review-%d", len(repository.reviews)+1)
		stored.CreatedAt = nowUTC
		stored.UpdatedAt = nowUTC
		repository.reviewKeys[reviewKey] = stored.ID
	}
	repository.reviews[stored.ID] = stored
	return &stored, nil
}

func (repository *inMemoryNutritionCommunityRepository) ListRecipeReviewsForViewer(
	_ context.Context,
	recipeID string,
	userID string,
) ([]models.RecipeReview, error) {
	reviews := make([]models.RecipeReview, 0)
	for _, review := range repository.reviews {
		if review.RecipeID != recipeID {
			continue
		}
		if review.ModerationStatus != models.RecipeReviewModerationStatusApproved && review.UserID != userID {
			continue
		}
		reviews = append(reviews, review)
	}
	sort.SliceStable(reviews, func(left, right int) bool {
		return reviews[left].CreatedAt.After(reviews[right].CreatedAt)
	})
	return reviews, nil
}

func (repository *inMemoryNutritionCommunityRepository) ComputeAndUpdateRecipeRating(
	_ context.Context,
	recipeID string,
) (*models.Recipe, error) {
	var ratingTotal float64
	reviewCount := 0
	for _, review := range repository.reviews {
		if review.RecipeID != recipeID || review.ModerationStatus != models.RecipeReviewModerationStatusApproved {
			continue
		}
		ratingTotal += float64(review.Rating)
		reviewCount++
	}
	average := 0.0
	if reviewCount > 0 {
		average = ratingTotal / float64(reviewCount)
	}
	index := findCommunityRecipeIndex(repository.catalog, recipeID)
	if index < 0 {
		return &models.Recipe{ID: recipeID, AverageRating: average, ReviewCount: reviewCount}, nil
	}
	repository.catalog.recipes[index].AverageRating = average
	repository.catalog.recipes[index].ReviewCount = reviewCount
	updated := repository.catalog.recipes[index]
	return &updated, nil
}

func (repository *inMemoryNutritionCommunityRepository) ListModerationQueue(
	_ context.Context,
) (*repositories.ModerationQueuePayload, error) {
	pendingReviews := make([]models.RecipeReview, 0)
	for _, review := range repository.reviews {
		if review.ModerationStatus == models.RecipeReviewModerationStatusPending {
			pendingReviews = append(pendingReviews, review)
		}
	}
	sort.SliceStable(pendingReviews, func(left, right int) bool {
		return pendingReviews[left].CreatedAt.Before(pendingReviews[right].CreatedAt)
	})

	pendingRecipes := make([]models.Recipe, 0)
	for _, recipe := range repository.catalog.recipes {
		if recipe.OwnerUserID == nil {
			continue
		}
		if recipe.ModerationStatus == models.RecipeModerationStatusPending || !recipe.IsVerified {
			pendingRecipes = append(pendingRecipes, recipe)
		}
	}
	sort.SliceStable(pendingRecipes, func(left, right int) bool {
		return pendingRecipes[left].CreatedAt.Before(pendingRecipes[right].CreatedAt)
	})

	return &repositories.ModerationQueuePayload{
		PendingReviews: pendingReviews,
		PendingRecipes: pendingRecipes,
	}, nil
}

func (repository *inMemoryNutritionCommunityRepository) ModerateEntity(
	_ context.Context,
	entityType string,
	entityID string,
	action string,
	verify bool,
) error {
	if strings.TrimSpace(entityID) == "" {
		return errors.New("moderation entity ID must not be empty")
	}
	normalizedAction := strings.ToLower(strings.TrimSpace(action))
	if normalizedAction != repositories.NutritionCommunityActionApprove && normalizedAction != repositories.NutritionCommunityActionReject {
		return errors.New("moderation action must be approve or reject")
	}

	switch strings.ToLower(strings.TrimSpace(entityType)) {
	case repositories.NutritionCommunityEntityReview:
		review, exists := repository.reviews[entityID]
		if !exists {
			return repositories.ErrNutritionCommunityEntityNotFound
		}
		if normalizedAction == repositories.NutritionCommunityActionApprove {
			review.ModerationStatus = models.RecipeReviewModerationStatusApproved
		} else {
			review.ModerationStatus = models.RecipeReviewModerationStatusRejected
		}
		review.UpdatedAt = time.Now().UTC()
		repository.reviews[entityID] = review
		return nil
	case repositories.NutritionCommunityEntityRecipe:
		index := findCommunityRecipeIndex(repository.catalog, entityID)
		if index < 0 {
			return repositories.ErrNutritionCommunityEntityNotFound
		}
		if normalizedAction == repositories.NutritionCommunityActionApprove {
			repository.catalog.recipes[index].ModerationStatus = models.RecipeModerationStatusApproved
			if verify {
				repository.catalog.recipes[index].IsVerified = true
			}
		} else {
			repository.catalog.recipes[index].ModerationStatus = models.RecipeModerationStatusRejected
			repository.catalog.recipes[index].IsVerified = false
		}
		return nil
	default:
		return errors.New("moderation entity type must be review or recipe")
	}
}

// inMemoryTopRichNutritionCatalogRepository extends the base in-memory catalog fake with the
// TopRichIngredientLookupRepository capability used by the micronutrient deficiency suggestions.
type inMemoryTopRichNutritionCatalogRepository struct {
	*inMemoryNutritionCatalogRepository
}

func (repository *inMemoryTopRichNutritionCatalogRepository) FindTopRichIngredientsByMicronutrient(
	_ context.Context,
	nutrientKey string,
	limit int,
	excludedAllergens []string,
) ([]models.Ingredient, error) {
	candidates := make([]models.Ingredient, 0)
	for _, ingredient := range repository.ingredients {
		if recipeOverlapsAnySlug(ingredient.Allergens, excludedAllergens) {
			continue
		}
		if micronutrientValueForKey(ingredient.Micronutrients, nutrientKey) <= 0 {
			continue
		}
		candidates = append(candidates, ingredient)
	}
	sort.SliceStable(candidates, func(left, right int) bool {
		return micronutrientValueForKey(candidates[left].Micronutrients, nutrientKey) >
			micronutrientValueForKey(candidates[right].Micronutrients, nutrientKey)
	})
	if limit > 0 && limit < len(candidates) {
		candidates = candidates[:limit]
	}
	return candidates, nil
}

func createNutritionCommunityHandlerTestHarness(
	testingInstance *testing.T,
) (
	*NutritionCommunityHandler,
	*inMemoryNutritionCommunityRepository,
	*inMemoryNutritionCatalogRepository,
	*inMemoryTopRichNutritionCatalogRepository,
	*inMemoryNutritionLogRepository,
	string,
	string,
) {
	testingInstance.Helper()
	jwtSecret := "test-community-handler-jwt-secret"
	userID := "550e8400-e29b-41d4-a716-446655440001"
	sessionID := "session-community-1"

	baseCatalogRepository := newInMemoryNutritionCatalogRepository()
	catalogRepository := &inMemoryTopRichNutritionCatalogRepository{inMemoryNutritionCatalogRepository: baseCatalogRepository}
	communityRepository := newInMemoryNutritionCommunityRepository(baseCatalogRepository)
	logRepository := newInMemoryNutritionLogRepository()
	preferenceRepository := newInMemoryNutritionPreferenceRepository()
	healthRepository := newInMemoryHealthProfileRepository()
	sessionRepository := &mockUserSessionRepository{
		activeSessionByID: &models.Session{
			ID: sessionID, UserID: userID, Revoked: false, ExpiresAt: time.Now().UTC().Add(time.Hour),
		},
	}

	handler, initError := NewNutritionCommunityHandler(
		communityRepository, catalogRepository, logRepository, preferenceRepository,
		healthRepository, sessionRepository, jwtSecret,
	)
	if initError != nil {
		testingInstance.Fatalf("expected NewNutritionCommunityHandler to succeed, got: %v", initError)
	}
	accessToken, tokenError := auth.GenerateSignedAccessToken(userID, sessionID, jwtSecret, 15*time.Minute)
	if tokenError != nil {
		testingInstance.Fatalf("failed to generate signed access token: %v", tokenError)
	}
	return handler, communityRepository, baseCatalogRepository, catalogRepository, logRepository, userID, accessToken
}

func seedCommunityCatalogRecipes(catalogRepository *inMemoryNutritionCatalogRepository) {
	catalogRepository.recipes = []models.Recipe{
		{
			ID: "rec-1", Title: "Lentil Bolognese", Cuisine: "Italian", Meal: "dinner", Servings: 2,
			Allergens: []string{}, Source: "seeded", ImagePath: "/images/recipes/dinner.svg",
			Nutrition:        models.NutritionFacts{Calories: 400, Carbs: 55, Protein: 22, Fats: 10},
			IsVerified:       true,
			ModerationStatus: models.RecipeModerationStatusApproved,
		},
	}
}

func seedCommunityCatalogIngredients(catalogRepository *inMemoryTopRichNutritionCatalogRepository) {
	catalogRepository.ingredients = []models.Ingredient{
		{
			ID: "ing-spinach", Label: "spinach", Unit: "gram", Quantity: 100, Category: "produce",
			Micronutrients: models.Micronutrients{IronMg: 2.7, VitaminCMg: 28, CalciumMg: 99},
		},
		{
			ID: "ing-lentils", Label: "lentils", Unit: "gram", Quantity: 100, Category: "legumes",
			Micronutrients: models.Micronutrients{IronMg: 6.6, FiberG: 8, MagnesiumMg: 36},
		},
		{
			ID: "ing-orange", Label: "orange", Unit: "gram", Quantity: 100, Category: "produce",
			Micronutrients: models.Micronutrients{VitaminCMg: 53, FiberG: 2.4},
		},
	}
}

// syncCommunityRecipeRatingToCatalog mirrors the single shared recipes table: it recomputes the recipe's
// aggregate rating in the community repository and copies it into the catalog fake so the list endpoint
// observes the same persisted row as the rating recomputation would have written.
func syncCommunityRecipeRatingToCatalog(
	communityRepository *inMemoryNutritionCommunityRepository,
	catalogRepository *inMemoryNutritionCatalogRepository,
	recipeID string,
) {
	updatedRecipe, recomputeError := communityRepository.ComputeAndUpdateRecipeRating(context.Background(), recipeID)
	if recomputeError != nil || updatedRecipe == nil {
		return
	}
	for index := range catalogRepository.recipes {
		if catalogRepository.recipes[index].ID != recipeID {
			continue
		}
		catalogRepository.recipes[index].AverageRating = updatedRecipe.AverageRating
		catalogRepository.recipes[index].ReviewCount = updatedRecipe.ReviewCount
	}
}

func buildCommunityMealPlanEntry(
	entryID string,
	dayDate string,
	mealType string,
	ingredientID string,
	ingredientName string,
	servings float64,
	calories float64,
	protein float64,
	carbs float64,
	fats float64,
	micronutrientsJSON string,
) models.MealPlanEntry {
	return models.MealPlanEntry{
		ID: entryID, DayDate: dayDate, SlotIndex: 0, MealType: mealType,
		ScheduledTime: dayDate + "T08:00:00Z", RecipeID: optionalStringPointer("rec-test"),
		Title: "Meal " + mealType, Cuisine: "TestCuisine", Servings: servings,
		TimeMinutes: 20, DifficultyLevel: "easy", Summary: "Summary",
		DietaryTagsJSON:    "[]",
		AllergensJSON:      "[]",
		ImagePath:          "/images/test.svg",
		IngredientsJSON:    fmt.Sprintf(`[{"id":%q,"name":%q,"quantity":100,"unit":"gram"}]`, ingredientID, ingredientName),
		PreparationJSON:    "[]",
		NutritionJSON:      fmt.Sprintf(`{"calories":%v,"carbs":%v,"protein":%v,"fats":%v}`, calories, carbs, protein, fats),
		MicronutrientsJSON: micronutrientsJSON,
		AlternativesJSON:   "[]",
	}
}

func TestNutritionCommunityEndpointsRejectUnauthenticatedRequestsWith401(testingInstance *testing.T) {
	handler, _, _, _, _, _, _ := createNutritionCommunityHandlerTestHarness(testingInstance)
	testCases := []struct {
		name       string
		method     string
		targetPath string
		handlerFn  http.HandlerFunc
	}{
		{"feedback history", http.MethodGet, "/api/nutrition/feedback-history", handler.HandleGetFeedbackHistory},
		{"list reviews", http.MethodGet, "/api/nutrition/recipes/rec-1/reviews", handler.HandleListRecipeReviews},
		{"create review", http.MethodPost, "/api/nutrition/recipes/rec-1/reviews", handler.HandleCreateRecipeReview},
		{"moderation queue", http.MethodGet, "/api/nutrition/moderation/queue", handler.HandleGetModerationQueue},
		{"moderate entity", http.MethodPost, "/api/nutrition/moderation/review/review-1", handler.HandleModerateEntity},
		{"micronutrients", http.MethodGet, "/api/nutrition/analysis/micronutrients", handler.HandleGetMicronutrientAnalysis},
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

func TestNutritionCommunityValidationRejectsInvalidInputWith400(testingInstance *testing.T) {
	handler, _, baseCatalogRepository, _, _, _, accessToken := createNutritionCommunityHandlerTestHarness(testingInstance)
	seedCommunityCatalogRecipes(baseCatalogRepository)

	// Rating bounds: 0 and 6 must be rejected after a valid recipe lookup.
	for _, rating := range []string{"0", "6"} {
		request := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes/rec-1/reviews", bytes.NewReader([]byte(`{"rating":`+rating+`}`)))
		request.SetPathValue("id", "rec-1")
		request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		recorder := httptest.NewRecorder()
		handler.HandleCreateRecipeReview(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			testingInstance.Errorf("expected 400 for rating %s, got %d (%s)", rating, recorder.Code, recorder.Body.String())
		}
	}

	// Micronutrient days bounds: below 1, above 30, and non-integer.
	for _, days := range []string{"0", "31", "abc"} {
		request := httptest.NewRequest(http.MethodGet, "/api/nutrition/analysis/micronutrients?days="+days, nil)
		request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		recorder := httptest.NewRecorder()
		handler.HandleGetMicronutrientAnalysis(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			testingInstance.Errorf("expected 400 for days %q, got %d (%s)", days, recorder.Code, recorder.Body.String())
		}
	}

	// Moderation invalid action must be rejected with 400.
	for _, body := range []string{
		`{"action":"hold"}`,
		`{"action":" "}`,
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/nutrition/moderation/review/review-1", bytes.NewReader([]byte(body)))
		request.SetPathValue("entityType", "review")
		request.SetPathValue("id", "review-1")
		request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		recorder := httptest.NewRecorder()
		handler.HandleModerateEntity(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			testingInstance.Errorf("expected 400 for moderation body %s, got %d (%s)", body, recorder.Code, recorder.Body.String())
		}
	}
	// Invalid entity type "meal" must be rejected.
	invalidEntityRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/moderation/meal/review-1", bytes.NewReader([]byte(`{"action":"approve"}`)))
	invalidEntityRequest.SetPathValue("entityType", "meal")
	invalidEntityRequest.SetPathValue("id", "review-1")
	invalidEntityRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	invalidEntityRecorder := httptest.NewRecorder()
	handler.HandleModerateEntity(invalidEntityRecorder, invalidEntityRequest)
	if invalidEntityRecorder.Code != http.StatusBadRequest {
		testingInstance.Errorf("expected 400 for invalid entity type, got %d (%s)", invalidEntityRecorder.Code, invalidEntityRecorder.Body.String())
	}
}

func TestFeedbackHistoryReturnsEventsAndCompactPreferenceSummary(testingInstance *testing.T) {
	handler, communityRepository, _, _, _, userID, accessToken := createNutritionCommunityHandlerTestHarness(testingInstance)

	_, _ = communityRepository.RecordNutritionFeedbackEvent(context.Background(), &models.NutritionFeedbackEvent{
		UserID: userID, EventType: models.NutritionFeedbackEventTypeRate,
		EntityID: "Lentil Bolognese", Summary: "5", CreatedAt: time.Now().UTC().Add(-2 * time.Hour),
	})
	_, _ = communityRepository.RecordNutritionFeedbackEvent(context.Background(), &models.NutritionFeedbackEvent{
		UserID: userID, EventType: models.NutritionFeedbackEventTypeSwap,
		EntityID: "Tofu Scramble", CreatedAt: time.Now().UTC().Add(-1 * time.Hour),
	})
	// Another user's event must never leak into this user's history.
	_, _ = communityRepository.RecordNutritionFeedbackEvent(context.Background(), &models.NutritionFeedbackEvent{
		UserID: "99999999-9999-9999-9999-999999999999", EventType: models.NutritionFeedbackEventTypeRegenerate,
		EntityID: "Other User Lunch", CreatedAt: time.Now().UTC(),
	})

	request := httptest.NewRequest(http.MethodGet, "/api/nutrition/feedback-history", nil)
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGetFeedbackHistory(recorder, request)
	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	var response NutritionFeedbackHistoryResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode feedback history response: %v", decodeError)
	}
	if len(response.Events) != 2 {
		testingInstance.Fatalf("expected 2 feedback events for the user, got %d", len(response.Events))
	}
	if response.Events[0].EntityID != "Tofu Scramble" {
		testingInstance.Errorf("expected newest event first, got %+v", response.Events[0])
	}
	if !strings.Contains(response.Summary, "rated 'Lentil Bolognese' 5/5") ||
		!strings.Contains(response.Summary, "swapped out 'Tofu Scramble'") {
		testingInstance.Errorf("unexpected compact preference summary: %q", response.Summary)
	}
	if strings.Contains(response.Summary, "Other User Lunch") {
		testingInstance.Errorf("summary leaked another user's feedback: %q", response.Summary)
	}
}

func TestBuildCompactPreferenceHistorySummaryFormatsRichSwapRegenerateAndTruncatesEntityID(testingInstance *testing.T) {
	longTitle := strings.Repeat("Roasted Mediterranean Chickpea Bowl ", 4)
	truncated := truncateFeedbackEntityIdentifier(longTitle)
	if len([]rune(truncated)) != 64 {
		testingInstance.Fatalf("expected truncated entity ID to be 64 runes, got %d", len([]rune(truncated)))
	}

	summary := BuildCompactPreferenceHistorySummary([]models.NutritionFeedbackEvent{
		{EventType: models.NutritionFeedbackEventTypeSwap, EntityID: "Oatmeal Bowl", Summary: "Chicken Salad"},
		{EventType: models.NutritionFeedbackEventTypeRegenerate, EntityID: "Tomato Soup", Summary: "lunch"},
		{EventType: models.NutritionFeedbackEventTypeSelectAlternative, EntityID: "Lemon Herb Salmon"},
	})
	if !strings.Contains(summary, "swapped 'Oatmeal Bowl' with 'Chicken Salad'") {
		testingInstance.Errorf("expected rich swap phrase, got %q", summary)
	}
	if !strings.Contains(summary, "regenerated lunch ('Tomato Soup')") {
		testingInstance.Errorf("expected rich regenerate phrase, got %q", summary)
	}
	if !strings.Contains(summary, "selected alternative 'Lemon Herb Salmon'") {
		testingInstance.Errorf("expected human-readable alternative phrase, got %q", summary)
	}
}

func TestMicronutrientAnalysisReturnsDeficienciesAndSuggestedFoods(testingInstance *testing.T) {
	handler, _, _, catalogRepository, logRepository, userID, accessToken := createNutritionCommunityHandlerTestHarness(testingInstance)
	seedCommunityCatalogIngredients(catalogRepository)

	// Two days of low iron and vitamin C intake so both register as deficient.
	for index, logDate := range []string{"2026-12-19", "2026-12-20"} {
		_, _ = logRepository.CreateNutritionLogForUser(context.Background(), &models.NutritionLog{
			ID:                 fmt.Sprintf("log-%d", index+1),
			UserID:             userID,
			LogDate:            logDate,
			MealType:           "dinner",
			Title:              "Dinner",
			CaloriesKcal:       400,
			MicronutrientsJSON: `{"iron_mg":2,"vitamin_c_mg":10}`,
			LoggedAt:           time.Now().UTC(),
		})
	}

	request := httptest.NewRequest(http.MethodGet, "/api/nutrition/analysis/micronutrients?days=7", nil)
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGetMicronutrientAnalysis(recorder, request)
	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	var response MicronutrientAnalysisResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode micronutrient response: %v", decodeError)
	}
	if len(response.Nutrients) != len(canonicalMicronutrientMetadata) {
		testingInstance.Fatalf("expected %d nutrient status items, got %d", len(canonicalMicronutrientMetadata), len(response.Nutrients))
	}
	if len(response.Deficiencies) == 0 {
		testingInstance.Errorf("expected at least one deficiency, got %v", response.Deficiencies)
	}
	containsDeficiency := func(key string) bool {
		for _, deficiency := range response.Deficiencies {
			if deficiency == key {
				return true
			}
		}
		return false
	}
	if !containsDeficiency("iron_mg") || !containsDeficiency("vitamin_c_mg") {
		testingInstance.Errorf("expected iron_mg and vitamin_c_mg deficiencies, got %v", response.Deficiencies)
	}

	foundIronGroup := false
	for _, group := range response.SuggestedFoods {
		if group.NutrientKey == "iron_mg" {
			foundIronGroup = true
			if len(group.Foods) == 0 || group.Foods[0].Value <= 0 {
				testingInstance.Errorf("expected non-empty iron_mg suggested foods, got %+v", group.Foods)
			}
		}
	}
	if !foundIronGroup {
		testingInstance.Errorf("expected iron_mg suggested food group, got %+v", response.SuggestedFoods)
	}
}

func TestRecipeReviewsCreateListAndModeration(testingInstance *testing.T) {
	handler, communityRepository, baseCatalogRepository, _, _, userID, accessToken := createNutritionCommunityHandlerTestHarness(testingInstance)
	seedCommunityCatalogRecipes(baseCatalogRepository)

	// Create a rating without a comment => automatically approved.
	createRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/recipes/rec-1/reviews", bytes.NewReader([]byte(`{"rating":4}`)))
	createRequest.SetPathValue("id", "rec-1")
	createRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	createRecorder := httptest.NewRecorder()
	handler.HandleCreateRecipeReview(createRecorder, createRequest)
	if createRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK for rating, got %d (%s)", createRecorder.Code, createRecorder.Body.String())
	}
	var createResponse CreateRecipeReviewResponse
	if decodeError := json.Unmarshal(createRecorder.Body.Bytes(), &createResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode create review response: %v", decodeError)
	}
	if createResponse.Review.Rating != 4 || createResponse.Review.ModerationStatus != models.RecipeReviewModerationStatusApproved {
		testingInstance.Errorf("expected rating 4 with approved status, got %+v", createResponse.Review)
	}
	if createResponse.ReviewCount != 1 || createResponse.AverageRating != 4 {
		testingInstance.Errorf("expected recomputed rating count=1 average=4, got count=%d average=%v", createResponse.ReviewCount, createResponse.AverageRating)
	}

	// A second user's review must be isolated per user and, once recomputed, contributes to the aggregate.
	_, _ = communityRepository.UpsertRecipeReview(context.Background(), &models.RecipeReview{
		RecipeID: "rec-1", UserID: "99999999-9999-9999-9999-999999999999", Rating: 2,
		ModerationStatus: models.RecipeReviewModerationStatusApproved,
	})
	syncCommunityRecipeRatingToCatalog(communityRepository, baseCatalogRepository, "rec-1")

	// List reviews returns the approved reviews and the rating summary.
	listRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/recipes/rec-1/reviews", nil)
	listRequest.SetPathValue("id", "rec-1")
	listRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	listRecorder := httptest.NewRecorder()
	handler.HandleListRecipeReviews(listRecorder, listRequest)
	if listRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK listing reviews, got %d (%s)", listRecorder.Code, listRecorder.Body.String())
	}
	var listResponse RecipeReviewsResponse
	if decodeError := json.Unmarshal(listRecorder.Body.Bytes(), &listResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode list reviews response: %v", decodeError)
	}
	if listResponse.ReviewCount != 2 || listResponse.AverageRating != 3 {
		testingInstance.Errorf("expected combined rating count=2 average=3, got count=%d average=%v", listResponse.ReviewCount, listResponse.AverageRating)
	}
	if !listResponse.IsVerified {
		testingInstance.Errorf("expected seeded recipe verified badge, got %v", listResponse.IsVerified)
	}
	if len(listResponse.Reviews) != 2 {
		testingInstance.Errorf("expected 2 approved reviews, got %d", len(listResponse.Reviews))
	}

	// Moderation queue reflects pending reviews and pending recipes.
	_, _ = communityRepository.UpsertRecipeReview(context.Background(), &models.RecipeReview{
		RecipeID: "rec-1", UserID: userID, Rating: 5, Comment: "Needs moderation",
		ModerationStatus: models.RecipeReviewModerationStatusPending,
	})
	baseCatalogRepository.recipes = append(baseCatalogRepository.recipes, models.Recipe{
		ID: "rec-custom", OwnerUserID: optionalStringPointer(userID), Title: "Custom Pending Recipe",
		ModerationStatus: models.RecipeModerationStatusPending, IsVerified: false,
	})

	queueRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/moderation/queue", nil)
	queueRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	queueRecorder := httptest.NewRecorder()
	handler.HandleGetModerationQueue(queueRecorder, queueRequest)
	if queueRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK for moderation queue, got %d (%s)", queueRecorder.Code, queueRecorder.Body.String())
	}
	var queue repositories.ModerationQueuePayload
	if decodeError := json.Unmarshal(queueRecorder.Body.Bytes(), &queue); decodeError != nil {
		testingInstance.Fatalf("failed to decode moderation queue: %v", decodeError)
	}
	if len(queue.PendingReviews) != 1 || len(queue.PendingRecipes) != 1 {
		testingInstance.Errorf("expected one pending review and one pending recipe, got reviews=%d recipes=%d", len(queue.PendingReviews), len(queue.PendingRecipes))
	}

	// Approve the pending review by ID.
	pendingReviewID := queue.PendingReviews[0].ID
	approveReviewRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/moderation/review/"+pendingReviewID, bytes.NewReader([]byte(`{"action":"approve"}`)))
	approveReviewRequest.SetPathValue("entityType", "review")
	approveReviewRequest.SetPathValue("id", pendingReviewID)
	approveReviewRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	approveReviewRecorder := httptest.NewRecorder()
	handler.HandleModerateEntity(approveReviewRecorder, approveReviewRequest)
	if approveReviewRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK approving review, got %d (%s)", approveReviewRecorder.Code, approveReviewRecorder.Body.String())
	}
	if communityRepository.reviews[pendingReviewID].ModerationStatus != models.RecipeReviewModerationStatusApproved {
		testingInstance.Errorf("expected review approved, got %+v", communityRepository.reviews[pendingReviewID])
	}

	// Verify a pending recipe and approve it.
	verifyRecipeRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/moderation/recipe/rec-custom", bytes.NewReader([]byte(`{"action":"approve","verify":true}`)))
	verifyRecipeRequest.SetPathValue("entityType", "recipe")
	verifyRecipeRequest.SetPathValue("id", "rec-custom")
	verifyRecipeRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	verifyRecipeRecorder := httptest.NewRecorder()
	handler.HandleModerateEntity(verifyRecipeRecorder, verifyRecipeRequest)
	if verifyRecipeRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK approving recipe, got %d (%s)", verifyRecipeRecorder.Code, verifyRecipeRecorder.Body.String())
	}
	updatedRecipeIndex := findCommunityRecipeIndex(baseCatalogRepository, "rec-custom")
	if updatedRecipeIndex < 0 {
		testingInstance.Fatal("expected rec-custom to exist in the shared catalog")
	}
	updatedRecipe := baseCatalogRepository.recipes[updatedRecipeIndex]
	if updatedRecipe.ModerationStatus != models.RecipeModerationStatusApproved || !updatedRecipe.IsVerified {
		testingInstance.Errorf("expected recipe approved and verified, got %+v", updatedRecipe)
	}

	// Missing moderation entity returns 404.
	missingRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/moderation/review/review-missing", bytes.NewReader([]byte(`{"action":"approve"}`)))
	missingRequest.SetPathValue("entityType", "review")
	missingRequest.SetPathValue("id", "review-missing")
	missingRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	missingRecorder := httptest.NewRecorder()
	handler.HandleModerateEntity(missingRecorder, missingRequest)
	if missingRecorder.Code != http.StatusNotFound {
		testingInstance.Errorf("expected 404 for missing moderation entity, got %d (%s)", missingRecorder.Code, missingRecorder.Body.String())
	}
}

func TestHandleModerateEntityApprovingRecipeEmbedsItForRAGRetrieval(testingInstance *testing.T) {
	handler, _, baseCatalogRepository, _, _, userID, accessToken := createNutritionCommunityHandlerTestHarness(testingInstance)
	embeddingClient := &mockNutritionEmbeddingClient{}
	handler.SetNutritionEmbeddingClient(embeddingClient)
	baseCatalogRepository.filterSimilarRecipesForRAG = true

	existingEmbedding := pgvector.NewVector(make([]float32, models.NutritionEmbeddingDimensionCount))
	ownerUserID := userID
	baseCatalogRepository.recipes = []models.Recipe{
		{
			ID: "rec-community-approved", OwnerUserID: &ownerUserID, Title: "Community Approved Bowl",
			Cuisine: "Mediterranean", Meal: "dinner", Servings: 2, Summary: "Fresh bowl",
			DietaryTags: []string{"vegetarian"}, Allergens: []string{},
			Ingredients:      []models.RecipeIngredient{{ID: "ing-1", Name: "quinoa", Quantity: 150}},
			ModerationStatus: models.RecipeModerationStatusPending, IsVerified: false,
		},
		{
			ID: "rec-community-pending", OwnerUserID: &ownerUserID, Title: "Pending Bowl",
			ModerationStatus: models.RecipeModerationStatusPending, Embedding: &existingEmbedding,
		},
		{
			ID: "rec-community-rejected", OwnerUserID: &ownerUserID, Title: "Rejected Bowl",
			ModerationStatus: models.RecipeModerationStatusRejected, Embedding: &existingEmbedding,
		},
	}

	approveRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/moderation/recipe/rec-community-approved",
		bytes.NewReader([]byte(`{"action":"approve","verify":true}`)))
	approveRequest.SetPathValue("entityType", "recipe")
	approveRequest.SetPathValue("id", "rec-community-approved")
	approveRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	approveRecorder := httptest.NewRecorder()
	handler.HandleModerateEntity(approveRecorder, approveRequest)
	if approveRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK approving recipe, got %d (%s)", approveRecorder.Code, approveRecorder.Body.String())
	}

	if len(embeddingClient.requestedTexts) != 1 || len(embeddingClient.requestedTexts[0]) != 1 {
		testingInstance.Fatalf("expected one recipe embedding request, got %v", embeddingClient.requestedTexts)
	}
	approvedIndex := findCommunityRecipeIndex(baseCatalogRepository, "rec-community-approved")
	if approvedIndex < 0 {
		testingInstance.Fatal("expected approved recipe to exist in catalog")
	}
	approvedRecipe := baseCatalogRepository.recipes[approvedIndex]
	if approvedRecipe.Embedding == nil || len(approvedRecipe.Embedding.Slice()) != models.NutritionEmbeddingDimensionCount {
		testingInstance.Fatalf("expected approved recipe to have a 384-dim embedding, got %+v", approvedRecipe.Embedding)
	}
	if embeddingClient.requestedTexts[0][0] != approvedRecipe.BuildEmbeddingText() {
		testingInstance.Errorf("expected embedding text %q, got %q", approvedRecipe.BuildEmbeddingText(), embeddingClient.requestedTexts[0][0])
	}

	similarRecipes, searchError := baseCatalogRepository.SearchSimilarRecipes(
		context.Background(), existingEmbedding, nil, 10,
	)
	if searchError != nil {
		testingInstance.Fatalf("expected SearchSimilarRecipes to succeed, got: %v", searchError)
	}
	if len(similarRecipes) != 1 || similarRecipes[0].ID != "rec-community-approved" {
		testingInstance.Errorf("expected only the approved community recipe in RAG retrieval, got %+v", similarRecipes)
	}
}

func TestHandleModerateEntityApprovalSucceedsWhenRecipeEmbeddingUnavailable(testingInstance *testing.T) {
	handler, _, baseCatalogRepository, _, _, userID, accessToken := createNutritionCommunityHandlerTestHarness(testingInstance)
	handler.SetNutritionEmbeddingClient(&mockNutritionEmbeddingClient{shouldFail: true})

	ownerUserID := userID
	baseCatalogRepository.recipes = []models.Recipe{
		{
			ID: "rec-community-unembedded", OwnerUserID: &ownerUserID, Title: "Unembedded Recipe",
			ModerationStatus: models.RecipeModerationStatusPending, IsVerified: false,
		},
	}

	approveRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/moderation/recipe/rec-community-unembedded",
		bytes.NewReader([]byte(`{"action":"approve"}`)))
	approveRequest.SetPathValue("entityType", "recipe")
	approveRequest.SetPathValue("id", "rec-community-unembedded")
	approveRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	approveRecorder := httptest.NewRecorder()
	handler.HandleModerateEntity(approveRecorder, approveRequest)
	if approveRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK even when embedding fails, got %d (%s)", approveRecorder.Code, approveRecorder.Body.String())
	}

	approvedIndex := findCommunityRecipeIndex(baseCatalogRepository, "rec-community-unembedded")
	if approvedIndex < 0 {
		testingInstance.Fatal("expected approved recipe to exist in catalog")
	}
	if baseCatalogRepository.recipes[approvedIndex].ModerationStatus != models.RecipeModerationStatusApproved {
		testingInstance.Errorf("expected recipe approved despite embedding failure, got %+v", baseCatalogRepository.recipes[approvedIndex])
	}
	if baseCatalogRepository.recipes[approvedIndex].Embedding != nil {
		testingInstance.Errorf("expected no embedding persisted after embedding failure, got %+v", baseCatalogRepository.recipes[approvedIndex].Embedding)
	}
}

func TestComputeMealPlanEnhancedMetricsReturnsDeterministicQualityScores(testingInstance *testing.T) {
	entries := []models.MealPlanEntry{
		buildCommunityMealPlanEntry("entry-1", "2026-12-20", "breakfast", "ing-oats", "oats", 1, 300, 15, 45, 10, `{"fiber_g":4,"calcium_mg":100}`),
		buildCommunityMealPlanEntry("entry-2", "2026-12-20", "dinner", "ing-chicken", "chicken breast", 1, 500, 40, 20, 20, `{"iron_mg":2,"sodium_mg":300}`),
	}
	catalogMap := map[string]models.Ingredient{
		"id:ing-oats":    {ID: "ing-oats", Label: "oats", Category: "grains-bakery"},
		"id:ing-chicken": {ID: "ing-chicken", Label: "chicken breast", Category: "meat-seafood"},
	}

	metrics := computeMealPlanEnhancedMetrics(entries, catalogMap)
	if metrics == nil {
		testingInstance.Fatal("expected enhanced metrics for non-empty meal plan")
	}
	if metrics.NutritionalBalanceScore <= 0 || metrics.NutritionalBalanceScore > 10 {
		testingInstance.Errorf("expected balance score within (0,10], got %v", metrics.NutritionalBalanceScore)
	}
	if metrics.DiversityIndex <= 0 {
		testingInstance.Errorf("expected positive diversity index, got %v", metrics.DiversityIndex)
	}
	if metrics.MicronutrientCoverage.Percentage < 0 {
		testingInstance.Errorf("expected non-negative micronutrient coverage percentage, got %d", metrics.MicronutrientCoverage.Percentage)
	}
	if metrics.WeeklyTrends.ProteinConsistency == "" || metrics.WeeklyTrends.FiberTrend == "" || metrics.WeeklyTrends.SugarTrend == "" {
		testingInstance.Errorf("expected non-empty weekly trends, got %+v", metrics.WeeklyTrends)
	}
	if metrics.SustainabilityMetrics.PlantToAnimalRatio != 1.0 {
		testingInstance.Errorf("expected 1:1 plant to animal ratio, got %v", metrics.SustainabilityMetrics.PlantToAnimalRatio)
	}
}

func TestNutritionAnalysisQ3MicronutrientEndpointNeverFlagsSodiumDeficient(testingInstance *testing.T) {
	handler, _, _, _, logRepository, userID, accessToken := createNutritionCommunityHandlerTestHarness(testingInstance)
	_, createError := logRepository.CreateNutritionLogForUser(context.Background(), &models.NutritionLog{
		ID:                 "log-low-sodium",
		UserID:             userID,
		LogDate:            time.Now().UTC().Format("2006-01-02"),
		MealType:           "dinner",
		Title:              "Low Sodium Dinner",
		CaloriesKcal:       500,
		MicronutrientsJSON: `{"sodium_mg":500}`,
		LoggedAt:           time.Now().UTC(),
	})
	if createError != nil {
		testingInstance.Fatalf("failed to seed low-sodium log: %v", createError)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/nutrition/analysis/micronutrients?days=7", nil)
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGetMicronutrientAnalysis(recorder, request)
	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	var response MicronutrientAnalysisResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode micronutrient response: %v", decodeError)
	}
	sodiumStatus := ""
	for _, nutrient := range response.Nutrients {
		if nutrient.Key == "sodium_mg" {
			sodiumStatus = nutrient.Status
		}
	}
	if sodiumStatus != "optimal" {
		testingInstance.Errorf("expected low sodium status optimal, got %q", sodiumStatus)
	}
	for _, deficiency := range response.Deficiencies {
		if deficiency == "sodium_mg" {
			testingInstance.Errorf("expected sodium never in deficiencies, got %v", response.Deficiencies)
		}
	}
	for _, excess := range response.Excess {
		if excess == "sodium_mg" {
			testingInstance.Errorf("expected low sodium not in excess, got %v", response.Excess)
		}
	}
}
