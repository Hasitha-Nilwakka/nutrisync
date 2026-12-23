// This file contains unit tests for NutritionMealPlanHandler covering:
// - 401 Unauthorized on all 11 meal plan routes
// - 404 user isolation for another user's meal plan and missing entries/versions
// - 400 validation for generate, swap, select-alternative, manual entries, and restore
// - daily/weekly generation with custom mealStructure and canonical catalog units
// - same-day and cross-day swap preserving slot metadata and creating a new version
// - select-alternative promotion and manual custom meal via CalculateNutrition
// - single/whole regenerate flows, versions listing, and non-destructive restore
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

	"nutrysync/go-api/auth"
	"nutrysync/go-api/models"
	"nutrysync/go-api/nutrition"
	"nutrysync/go-api/repositories"
)

// inMemoryMealPlanRepository is a faithful in-memory MealPlanRepository fake with user scoping,
// immutable snapshots, and non-destructive restore versioning.
type inMemoryMealPlanRepository struct {
	plansByID        map[string]models.MealPlan
	entriesByPlanID  map[string][]models.MealPlanEntry
	versionsByPlanID map[string][]models.MealPlanVersion
}

func newInMemoryMealPlanRepository() *inMemoryMealPlanRepository {
	return &inMemoryMealPlanRepository{
		plansByID:        make(map[string]models.MealPlan),
		entriesByPlanID:  make(map[string][]models.MealPlanEntry),
		versionsByPlanID: make(map[string][]models.MealPlanVersion),
	}
}

func cloneMealPlanEntries(entries []models.MealPlanEntry) []models.MealPlanEntry {
	cloned := make([]models.MealPlanEntry, len(entries))
	copy(cloned, entries)
	return cloned
}

func buildInMemorySnapshot(entries []models.MealPlanEntry, dailyTotalsJSON, strategySummary, pipelineStepsJSON string) string {
	snapshotBytes, _ := json.Marshal(models.MealPlanVersionSnapshot{
		Entries:           cloneMealPlanEntries(entries),
		DailyTotalsJSON:   dailyTotalsJSON,
		StrategySummary:   strategySummary,
		PipelineStepsJSON: pipelineStepsJSON,
	})
	return string(snapshotBytes)
}

func (repository *inMemoryMealPlanRepository) CreateMealPlanWithInitialVersion(
	_ context.Context,
	mealPlan *models.MealPlan,
	entries []models.MealPlanEntry,
	changeReason string,
) (*models.MealPlan, error) {
	if mealPlan == nil || strings.TrimSpace(mealPlan.UserID) == "" {
		return nil, errors.New("meal plan user ID must not be empty")
	}
	planCopy := *mealPlan
	planCopy.CurrentVersion = 1
	if planCopy.ID == "" {
		planCopy.ID = "plan-" + fmt.Sprintf("%d", len(repository.plansByID)+1)
	}
	if planCopy.Status == "" {
		planCopy.Status = "active"
	}
	now := time.Now().UTC()
	planCopy.CreatedAt = now
	planCopy.UpdatedAt = now
	repository.plansByID[planCopy.ID] = planCopy

	storedEntries := cloneMealPlanEntries(entries)
	for index := range storedEntries {
		storedEntries[index].MealPlanID = planCopy.ID
		storedEntries[index].Version = 1
	}
	repository.entriesByPlanID[planCopy.ID] = storedEntries
	repository.versionsByPlanID[planCopy.ID] = []models.MealPlanVersion{{
		ID:            fmt.Sprintf("version-%d-1", len(repository.versionsByPlanID)+1),
		MealPlanID:    planCopy.ID,
		VersionNumber: 1,
		ChangeReason:  changeReason,
		SnapshotJSON:  buildInMemorySnapshot(storedEntries, planCopy.DailyTotalsJSON, planCopy.AIStrategySummary, planCopy.PipelineStepsJSON),
		CreatedAt:     now,
	}}
	return &planCopy, nil
}

func (repository *inMemoryMealPlanRepository) ReplaceMealPlanEntriesAsNewVersion(
	_ context.Context,
	userID string,
	mealPlanID string,
	newEntries []models.MealPlanEntry,
	newDailyTotalsJSON string,
	newStrategySummary string,
	newPipelineStepsJSON string,
	changeReason string,
) (*models.MealPlan, error) {
	planRecord, exists := repository.plansByID[mealPlanID]
	if !exists || planRecord.UserID != userID {
		return nil, repositories.ErrMealPlanNotFound
	}
	newVersionNumber := planRecord.CurrentVersion + 1
	now := time.Now().UTC()
	planRecord.CurrentVersion = newVersionNumber
	planRecord.DailyTotalsJSON = newDailyTotalsJSON
	planRecord.AIStrategySummary = newStrategySummary
	planRecord.PipelineStepsJSON = newPipelineStepsJSON
	planRecord.UpdatedAt = now
	repository.plansByID[mealPlanID] = planRecord

	storedEntries := cloneMealPlanEntries(newEntries)
	for index := range storedEntries {
		storedEntries[index].MealPlanID = mealPlanID
		storedEntries[index].Version = newVersionNumber
	}
	repository.entriesByPlanID[mealPlanID] = storedEntries
	repository.versionsByPlanID[mealPlanID] = append(repository.versionsByPlanID[mealPlanID], models.MealPlanVersion{
		ID:            fmt.Sprintf("version-%s-%d", mealPlanID, newVersionNumber),
		MealPlanID:    mealPlanID,
		VersionNumber: newVersionNumber,
		ChangeReason:  changeReason,
		SnapshotJSON:  buildInMemorySnapshot(storedEntries, newDailyTotalsJSON, newStrategySummary, newPipelineStepsJSON),
		CreatedAt:     now,
	})
	return &planRecord, nil
}

func (repository *inMemoryMealPlanRepository) RestoreMealPlanVersion(
	_ context.Context,
	userID string,
	mealPlanID string,
	targetVersionNumber int,
) (*models.MealPlan, error) {
	planRecord, exists := repository.plansByID[mealPlanID]
	if !exists || planRecord.UserID != userID {
		return nil, repositories.ErrMealPlanNotFound
	}
	var targetVersion *models.MealPlanVersion
	for index := range repository.versionsByPlanID[mealPlanID] {
		if repository.versionsByPlanID[mealPlanID][index].VersionNumber == targetVersionNumber {
			candidate := repository.versionsByPlanID[mealPlanID][index]
			targetVersion = &candidate
			break
		}
	}
	if targetVersion == nil {
		return nil, repositories.ErrMealPlanVersionNotFound
	}
	var snapshot models.MealPlanVersionSnapshot
	if unmarshalError := json.Unmarshal([]byte(targetVersion.SnapshotJSON), &snapshot); unmarshalError != nil {
		return nil, unmarshalError
	}
	newVersionNumber := planRecord.CurrentVersion + 1
	now := time.Now().UTC()
	storedEntries := cloneMealPlanEntries(snapshot.Entries)
	for index := range storedEntries {
		storedEntries[index].MealPlanID = mealPlanID
		storedEntries[index].Version = newVersionNumber
	}
	repository.entriesByPlanID[mealPlanID] = storedEntries
	planRecord.CurrentVersion = newVersionNumber
	planRecord.DailyTotalsJSON = snapshot.DailyTotalsJSON
	planRecord.AIStrategySummary = snapshot.StrategySummary
	planRecord.PipelineStepsJSON = snapshot.PipelineStepsJSON
	planRecord.UpdatedAt = now
	repository.plansByID[mealPlanID] = planRecord
	repository.versionsByPlanID[mealPlanID] = append(repository.versionsByPlanID[mealPlanID], models.MealPlanVersion{
		ID:            fmt.Sprintf("version-%s-%d", mealPlanID, newVersionNumber),
		MealPlanID:    mealPlanID,
		VersionNumber: newVersionNumber,
		ChangeReason:  fmt.Sprintf("Restored from version %d", targetVersionNumber),
		SnapshotJSON:  buildInMemorySnapshot(storedEntries, snapshot.DailyTotalsJSON, snapshot.StrategySummary, snapshot.PipelineStepsJSON),
		CreatedAt:     now,
	})
	return &planRecord, nil
}

func (repository *inMemoryMealPlanRepository) ListMealPlansByUserID(_ context.Context, userID string) ([]models.MealPlan, error) {
	plans := make([]models.MealPlan, 0)
	for _, planRecord := range repository.plansByID {
		if planRecord.UserID == userID {
			plans = append(plans, planRecord)
		}
	}
	sort.Slice(plans, func(left, right int) bool { return plans[left].ID < plans[right].ID })
	return plans, nil
}

func (repository *inMemoryMealPlanRepository) FindMealPlanWithEntriesByIDForUser(
	_ context.Context,
	mealPlanID string,
	userID string,
) (*models.MealPlan, []models.MealPlanEntry, error) {
	planRecord, exists := repository.plansByID[mealPlanID]
	if !exists || planRecord.UserID != userID {
		return nil, nil, nil
	}
	return &planRecord, cloneMealPlanEntries(repository.entriesByPlanID[mealPlanID]), nil
}

func (repository *inMemoryMealPlanRepository) ListMealPlanVersionsForUser(
	_ context.Context,
	userID string,
	mealPlanID string,
) ([]models.MealPlanVersion, error) {
	planRecord, exists := repository.plansByID[mealPlanID]
	if !exists || planRecord.UserID != userID {
		return []models.MealPlanVersion{}, nil
	}
	versions := make([]models.MealPlanVersion, len(repository.versionsByPlanID[mealPlanID]))
	copy(versions, repository.versionsByPlanID[mealPlanID])
	sort.Slice(versions, func(left, right int) bool { return versions[left].VersionNumber < versions[right].VersionNumber })
	return versions, nil
}

func (repository *inMemoryMealPlanRepository) DeleteMealPlanForUser(_ context.Context, userID string, mealPlanID string) (bool, error) {
	planRecord, exists := repository.plansByID[mealPlanID]
	if !exists || planRecord.UserID != userID {
		return false, nil
	}
	delete(repository.plansByID, mealPlanID)
	delete(repository.entriesByPlanID, mealPlanID)
	delete(repository.versionsByPlanID, mealPlanID)
	return true, nil
}

func (repository *inMemoryMealPlanRepository) FindMealPlanEntryByIDForUser(
	_ context.Context,
	userID string,
	mealPlanID string,
	entryID string,
) (*models.MealPlanEntry, error) {
	for storedPlanID, planRecord := range repository.plansByID {
		if planRecord.UserID != userID {
			continue
		}
		if mealPlanID != "" && storedPlanID != mealPlanID {
			continue
		}
		for _, entry := range repository.entriesByPlanID[storedPlanID] {
			if entry.ID == entryID {
				entryCopy := entry
				return &entryCopy, nil
			}
		}
	}
	return nil, nil
}

// mockMealPlanAIClient captures meal plan AI generation/regeneration requests.
type mockMealPlanAIClient struct {
	generateResponse   *nutrition.GenerateMealPlanResponse
	generateError      error
	generateRequests   []*nutrition.GenerateMealPlanRequest
	regenerateResponse *nutrition.GeneratedMealSlot
	regenerateError    error
	regenerateRequests []*nutrition.RegenerateMealRequest
}

func (mockClient *mockMealPlanAIClient) GenerateMealPlan(
	_ context.Context,
	payload *nutrition.GenerateMealPlanRequest,
) (*nutrition.GenerateMealPlanResponse, error) {
	mockClient.generateRequests = append(mockClient.generateRequests, payload)
	if mockClient.generateError != nil {
		return nil, mockClient.generateError
	}
	if mockClient.generateResponse != nil {
		return mockClient.generateResponse, nil
	}
	return &nutrition.GenerateMealPlanResponse{
		Duration: payload.Duration, StartDate: payload.StartDate, EndDate: payload.StartDate,
		StrategySummary: "Default strategy",
		Days: []nutrition.GeneratedMealDay{{
			DayDate: payload.StartDate,
			Meals: []nutrition.GeneratedMealSlot{{
				SlotIndex: 0, MealType: "breakfast", ScheduledTime: payload.StartDate + "T08:00:00Z",
				RecipeID: "rec-oats", Title: "Oatmeal", Servings: 1,
				Nutrition: nutrition.NutritionValues{Calories: 350, Carbs: 45, Protein: 15, Fats: 10},
			}},
		}},
	}, nil
}

func (mockClient *mockMealPlanAIClient) RegenerateMealSlot(
	_ context.Context,
	payload *nutrition.RegenerateMealRequest,
) (*nutrition.GeneratedMealSlot, error) {
	mockClient.regenerateRequests = append(mockClient.regenerateRequests, payload)
	if mockClient.regenerateError != nil {
		return nil, mockClient.regenerateError
	}
	if mockClient.regenerateResponse != nil {
		return mockClient.regenerateResponse, nil
	}
	return &nutrition.GeneratedMealSlot{
		SlotIndex: payload.SlotIndex, MealType: payload.MealType, ScheduledTime: payload.ScheduledTime,
		RecipeID: "rec-regenerated", Title: "Regenerated Meal", Cuisine: "Mediterranean", Servings: 1,
		Time: 20, DifficultyLevel: "easy", Nutrition: nutrition.NutritionValues{Calories: 450, Carbs: 40, Protein: 30, Fats: 15},
	}, nil
}

func createMealPlanHandlerTestHarness(
	testingInstance *testing.T,
) (
	*NutritionMealPlanHandler,
	*inMemoryMealPlanRepository,
	*inMemoryNutritionCatalogRepository,
	*inMemoryHealthProfileRepository,
	*inMemoryNutritionPreferenceRepository,
	*mockRecipeAIClient,
	*mockMealPlanAIClient,
	string,
	string,
) {
	testingInstance.Helper()
	jwtSecret := "test-meal-plan-handler-jwt-secret"
	userID := "550e8400-e29b-41d4-a716-446655440001"
	sessionID := "session-meal-plan-1"

	mealPlanRepository := newInMemoryMealPlanRepository()
	catalogRepository := newInMemoryNutritionCatalogRepository()
	healthRepository := newInMemoryHealthProfileRepository()
	preferenceRepository := newInMemoryNutritionPreferenceRepository()
	recipeAIClient := &mockRecipeAIClient{}
	mealPlanAIClient := &mockMealPlanAIClient{}
	sessionRepository := &mockUserSessionRepository{
		activeSessionByID: &models.Session{
			ID: sessionID, UserID: userID, Revoked: false, ExpiresAt: time.Now().UTC().Add(time.Hour),
		},
	}

	handler, initError := NewNutritionMealPlanHandler(
		mealPlanRepository, catalogRepository, healthRepository, preferenceRepository,
		sessionRepository, jwtSecret, recipeAIClient, mealPlanAIClient,
	)
	if initError != nil {
		testingInstance.Fatalf("expected NewNutritionMealPlanHandler to succeed, got: %v", initError)
	}
	accessToken, tokenError := auth.GenerateSignedAccessToken(userID, sessionID, jwtSecret, 15*time.Minute)
	if tokenError != nil {
		testingInstance.Fatalf("failed to generate signed access token: %v", tokenError)
	}
	return handler, mealPlanRepository, catalogRepository, healthRepository, preferenceRepository, recipeAIClient, mealPlanAIClient, userID, accessToken
}

func seedMealPlanCatalog(repository *inMemoryNutritionCatalogRepository) {
	repository.ingredients = []models.Ingredient{
		{ID: "ing-oat", Label: "oats", Unit: "gram", Quantity: 100, Category: "grains-bakery"},
		{ID: "ing-milk", Label: "milk", Unit: "milliliter", Quantity: 1000, Category: "dairy"},
		{ID: "ing-banana", Label: "banana", Unit: "gram", Quantity: 100, Category: "produce"},
		{ID: "ing-oliveoil", Label: "olive oil", Unit: "milliliter", Quantity: 100, Category: "oils-condiments"},
		{ID: "ing-tofu", Label: "tofu", Unit: "gram", Quantity: 100, Category: "plant-protein"},
		{ID: "ing-chicken", Label: "chicken breast", Unit: "gram", Quantity: 100, Category: "meat-seafood"},
		{ID: "ing-berries", Label: "frozen berries", Unit: "gram", Quantity: 100, Category: "frozen-other"},
		{ID: "ing-salt", Label: "salt", Unit: "gram", Quantity: 100, Category: "pantry-spices"},
	}
	repository.recipes = []models.Recipe{
		{
			ID: "rec-oats", Title: "Oatmeal", Meal: "breakfast", Cuisine: "American", Servings: 1,
			Allergens: []string{}, Nutrition: models.NutritionFacts{Calories: 350, Carbs: 45, Protein: 15, Fats: 10},
			Ingredients: []models.RecipeIngredient{
				{ID: "ing-oat", Name: "oats", Quantity: 80},
				{ID: "ing-milk", Name: "milk", Quantity: 250},
			},
		},
		{
			ID: "rec-bowl", Title: "Tofu Bowl", Meal: "dinner", Cuisine: "Asian", Servings: 1,
			Allergens: []string{}, Nutrition: models.NutritionFacts{Calories: 520, Carbs: 50, Protein: 30, Fats: 18},
			Ingredients: []models.RecipeIngredient{
				{ID: "ing-tofu", Name: "tofu", Quantity: 150},
				{ID: "ing-oliveoil", Name: "olive oil", Quantity: 15},
				{ID: "ing-banana", Name: "banana", Quantity: 120},
			},
		},
	}
}

func seedPlanWithEntries(
	testingInstance *testing.T,
	repository *inMemoryMealPlanRepository,
	userID string,
	planID string,
	entries []models.MealPlanEntry,
) {
	testingInstance.Helper()
	_, createError := repository.CreateMealPlanWithInitialVersion(context.Background(), &models.MealPlan{
		ID: planID, UserID: userID, Title: "Seed Plan", Duration: "daily",
		StartDate: "2026-12-20", EndDate: "2026-12-20", DailyTotalsJSON: computeMealPlanDailyTotalsJSON(entries),
		AIStrategySummary: "Seed strategy", PipelineStepsJSON: "[]",
	}, entries, "Initial")
	if createError != nil {
		testingInstance.Fatalf("failed to seed meal plan: %v", createError)
	}
}

func makeMealPlanTestEntry(entryID, dayDate, mealType, scheduledTime, recipeID, title string, servings float64, calories float64) models.MealPlanEntry {
	return models.MealPlanEntry{
		ID: entryID, DayDate: dayDate, SlotIndex: 0, MealType: mealType, ScheduledTime: scheduledTime,
		RecipeID: optionalStringPointer(recipeID), Title: title, Cuisine: "TestCuisine", Servings: servings,
		TimeMinutes: 20, DifficultyLevel: "easy", Summary: "Summary",
		DietaryTagsJSON: "[]", AllergensJSON: "[]", ImagePath: "/images/test.svg",
		IngredientsJSON:    `[{"id":"ing-tofu","name":"tofu","quantity":100,"unit":"gram"}]`,
		PreparationJSON:    "[]",
		NutritionJSON:      fmt.Sprintf(`{"calories":%v,"carbs":30,"protein":20,"fats":10}`, calories),
		MicronutrientsJSON: "{}", AlternativesJSON: "[]",
	}
}

func TestNutritionMealPlanEndpointsRejectUnauthenticatedRequestsWith401(testingInstance *testing.T) {
	handler, _, _, _, _, _, _, _, _ := createMealPlanHandlerTestHarness(testingInstance)
	testCases := []struct {
		name       string
		method     string
		targetPath string
		handlerFn  http.HandlerFunc
	}{
		{"list meal plans", http.MethodGet, "/api/nutrition/meal-plans", handler.HandleListMealPlans},
		{"generate meal plan", http.MethodPost, "/api/nutrition/meal-plans/generate", handler.HandleGenerateMealPlan},
		{"get meal plan", http.MethodGet, "/api/nutrition/meal-plans/plan-1", handler.HandleGetMealPlanByID},
		{"delete meal plan", http.MethodDelete, "/api/nutrition/meal-plans/plan-1", handler.HandleDeleteMealPlan},
		{"regenerate meal plan", http.MethodPost, "/api/nutrition/meal-plans/plan-1/regenerate", handler.HandleRegenerateMealPlan},
		{"regenerate meal entry", http.MethodPost, "/api/nutrition/meal-plans/plan-1/entries/entry-a/regenerate", handler.HandleRegenerateMealPlanEntry},
		{"select alternative", http.MethodPost, "/api/nutrition/meal-plans/plan-1/entries/entry-a/select-alternative", handler.HandleSelectMealPlanAlternative},
		{"swap entries", http.MethodPost, "/api/nutrition/meal-plans/plan-1/entries/swap", handler.HandleSwapMealPlanEntries},
		{"add manual entry", http.MethodPost, "/api/nutrition/meal-plans/plan-1/entries", handler.HandleAddManualMealPlanEntry},
		{"list versions", http.MethodGet, "/api/nutrition/meal-plans/plan-1/versions", handler.HandleListMealPlanVersions},
		{"restore version", http.MethodPost, "/api/nutrition/meal-plans/plan-1/versions/1/restore", handler.HandleRestoreMealPlanVersion},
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

func TestNutritionMealPlanEndpointsReturn404ForOtherUserIsolation(testingInstance *testing.T) {
	handler, repository, _, _, _, _, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	otherUserID := "99999999-9999-9999-9999-999999999999"
	seedPlanWithEntries(testingInstance, repository, otherUserID, "other-plan", []models.MealPlanEntry{
		makeMealPlanTestEntry("other-entry", "2026-12-20", "lunch", "2026-12-20T12:30:00Z", "rec-bowl", "Other Bowl", 1, 500),
	})

	requestCases := []struct {
		name      string
		method    string
		body      string
		pathVals  map[string]string
		handlerFn http.HandlerFunc
	}{
		{"get", http.MethodGet, "", map[string]string{"id": "other-plan"}, handler.HandleGetMealPlanByID},
		{"delete", http.MethodDelete, "", map[string]string{"id": "other-plan"}, handler.HandleDeleteMealPlan},
		{"versions", http.MethodGet, "", map[string]string{"id": "other-plan"}, handler.HandleListMealPlanVersions},
		{"restore", http.MethodPost, "", map[string]string{"id": "other-plan", "version": "1"}, handler.HandleRestoreMealPlanVersion},
		{"swap", http.MethodPost, `{"entryIdA":"other-entry","entryIdB":"other-entry-2"}`, map[string]string{"id": "other-plan"}, handler.HandleSwapMealPlanEntries},
	}
	for _, requestCase := range requestCases {
		testingInstance.Run(requestCase.name, func(subTest *testing.T) {
			request := httptest.NewRequest(requestCase.method, "/test", bytes.NewReader([]byte(requestCase.body)))
			request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
			for key, value := range requestCase.pathVals {
				request.SetPathValue(key, value)
			}
			recorder := httptest.NewRecorder()
			requestCase.handlerFn(recorder, request)
			if recorder.Code != http.StatusNotFound {
				subTest.Fatalf("expected 404 for other user's resource, got %d (%s)", recorder.Code, recorder.Body.String())
			}
		})
	}
	_ = userID
}

func TestGenerateDailyAndWeeklyMealPlansSupportsCustomStructureAndCanonicalUnits(testingInstance *testing.T) {
	handler, repository, catalogRepository, _, _, _, mealPlanAIClient, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	seedMealPlanCatalog(catalogRepository)
	todayUTC := time.Now().UTC()
	todayDate := todayUTC.Format("2006-01-02")
	tomorrowDate := todayUTC.AddDate(0, 0, 1).Format("2006-01-02")
	weeklyEndDate := todayUTC.AddDate(0, 0, 6).Format("2006-01-02")
	milkID := "ing-milk"
	mealPlanAIClient.generateResponse = &nutrition.GenerateMealPlanResponse{
		Duration: "weekly", StartDate: todayDate, EndDate: weeklyEndDate, StrategySummary: "Balanced strategy",
		PipelineSteps: []nutrition.PipelineStepTrace{{StepNumber: 1, StepName: "strategy", ModelUsed: "test"}},
		Days: []nutrition.GeneratedMealDay{{
			DayDate: todayDate,
			Meals: []nutrition.GeneratedMealSlot{{
				SlotIndex: 0, MealType: "breakfast", ScheduledTime: todayDate + "T08:00:00Z",
				RecipeID: "rec-oats", Title: "Oatmeal", Cuisine: "American", Servings: 1.5, Time: 10,
				DifficultyLevel: "easy", Summary: "Warm oats", DietaryTags: []string{"vegetarian"},
				Allergens: []string{}, Img: "/images/oats.svg",
				Ingredients:    []nutrition.GeneratedRecipeIngredient{{ID: &milkID, Name: "milk", Quantity: 250, Unit: "gram"}},
				Nutrition:      nutrition.NutritionValues{Calories: 350, Carbs: 45, Protein: 15, Fats: 10},
				Micronutrients: map[string]float64{"calcium_mg": 200},
				Alternatives: []nutrition.GeneratedMealAlternative{{
					RecipeID: "rec-bowl", Title: "Tofu Bowl", Servings: 1,
					Nutrition: nutrition.NutritionValues{Calories: 520, Carbs: 50, Protein: 30, Fats: 18},
				}},
			}},
		}},
	}

	body := fmt.Sprintf(
		`{"title":"My Weekly Plan","duration":"weekly","startDate":%q,"mealsPerDay":3,"snacksPerDay":2,"mealStructure":["breakfast","snack","lunch","snack","dinner"]}`,
		todayDate,
	)
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/generate", bytes.NewReader([]byte(body)))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGenerateMealPlan(recorder, request)
	if recorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	var detailResponse MealPlanDetailResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &detailResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode meal plan response: %v", decodeError)
	}
	if detailResponse.ID == "" || detailResponse.UserID != userID || detailResponse.Duration != "weekly" || detailResponse.CurrentVersion != 1 {
		testingInstance.Errorf("unexpected generated plan header: %+v", detailResponse.MealPlan)
	}
	if detailResponse.Title != "My Weekly Plan" || detailResponse.EndDate != weeklyEndDate {
		testingInstance.Errorf("unexpected title/endDate: %+v", detailResponse.MealPlan)
	}
	if len(detailResponse.Entries) != 1 {
		testingInstance.Fatalf("expected 1 generated entry, got %d", len(detailResponse.Entries))
	}
	if !strings.Contains(detailResponse.Entries[0].IngredientsJSON, `"unit":"milliliter"`) {
		testingInstance.Errorf("expected milk unit resolved from catalog to milliliter, got %s", detailResponse.Entries[0].IngredientsJSON)
	}
	if !strings.Contains(detailResponse.DailyTotalsJSON, `"calories":525`) {
		testingInstance.Errorf("expected daily total 350*1.5=525, got %s", detailResponse.DailyTotalsJSON)
	}
	if len(mealPlanAIClient.generateRequests) != 1 {
		testingInstance.Fatalf("expected one GenerateMealPlan call, got %d", len(mealPlanAIClient.generateRequests))
	}
	captured := mealPlanAIClient.generateRequests[0]
	if strings.Join(captured.UserPreferences.MealStructure, ",") != "breakfast,snack,lunch,snack,dinner" {
		testingInstance.Errorf("expected custom mealStructure forwarded, got %v", captured.UserPreferences.MealStructure)
	}
	if captured.UserPreferences.MealsPerDay != 3 || captured.UserPreferences.SnacksPerDay != 2 || captured.UserPreferences.CalorieTarget < 1000 {
		testingInstance.Errorf("expected per-plan meal structure overrides without mutating saved prefs, got %+v", captured.UserPreferences)
	}
	if len(captured.AnonymousID) != 64 || strings.Contains(captured.AnonymousID, userID) || strings.Contains(captured.AnonymousID, "@") {
		testingInstance.Errorf("expected SHA-256 anonymous_id, got %q", captured.AnonymousID)
	}
	if len(captured.RetrievedRecipes) == 0 || captured.RetrievedRecipes[0].Ingredients[1].Unit != "milliliter" {
		testingInstance.Errorf("expected retrieved milk unit resolved to milliliter, got %+v", captured.RetrievedRecipes)
	}

	// Daily plan computes daily endDate equal to startDate.
	mealPlanAIClient.generateResponse.Duration = "daily"
	mealPlanAIClient.generateResponse.EndDate = ""
	dailyBody := fmt.Sprintf(`{"duration":"daily","startDate":%q}`, tomorrowDate)
	dailyRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/generate", bytes.NewReader([]byte(dailyBody)))
	dailyRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	dailyRecorder := httptest.NewRecorder()
	handler.HandleGenerateMealPlan(dailyRecorder, dailyRequest)
	if dailyRecorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 for daily plan, got %d (%s)", dailyRecorder.Code, dailyRecorder.Body.String())
	}
	var dailyResponse MealPlanDetailResponse
	if decodeError := json.Unmarshal(dailyRecorder.Body.Bytes(), &dailyResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode daily plan: %v", decodeError)
	}
	if dailyResponse.Duration != "daily" || dailyResponse.StartDate != tomorrowDate || dailyResponse.EndDate != tomorrowDate {
		testingInstance.Errorf("unexpected daily plan dates: %+v", dailyResponse.MealPlan)
	}
	if len(repository.plansByID) != 2 {
		testingInstance.Errorf("expected two persisted plans, got %d", len(repository.plansByID))
	}
}

func TestGenerateMealPlanRejectsInvalidPayloadWith400(testingInstance *testing.T) {
	handler, _, _, _, _, _, _, _, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	todayDate := time.Now().UTC().Format("2006-01-02")
	invalidBodies := []string{
		fmt.Sprintf(`{"duration":"monthly","startDate":%q}`, todayDate),
		`{"duration":"daily","startDate":"20-12-2026"}`,
		fmt.Sprintf(`{"duration":"daily","startDate":%q,"mealStructure":["breakfast","brunch"]}`, todayDate),
		fmt.Sprintf(`{"duration":"daily","startDate":%q,"mealsPerDay":0}`, todayDate),
	}
	for _, body := range invalidBodies {
		request := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/generate", bytes.NewReader([]byte(body)))
		request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		recorder := httptest.NewRecorder()
		handler.HandleGenerateMealPlan(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			testingInstance.Errorf("expected 400 for body %s, got %d (%s)", body, recorder.Code, recorder.Body.String())
		}
	}
}

func TestGenerateMealPlanRejectsPastStartDateWith400(testingInstance *testing.T) {
	handler, repository, catalogRepository, _, _, _, mealPlanAIClient, _, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	seedMealPlanCatalog(catalogRepository)
	pastDate := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	body := fmt.Sprintf(`{"duration":"daily","startDate":%q}`, pastDate)
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/generate", bytes.NewReader([]byte(body)))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGenerateMealPlan(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 for past startDate, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "startDate cannot be in the past") {
		testingInstance.Errorf("expected past startDate message, got %s", recorder.Body.String())
	}
	if len(repository.plansByID) != 0 || len(mealPlanAIClient.generateRequests) != 0 {
		testingInstance.Errorf("expected no plan persistence or AI call for past startDate")
	}
}

func TestGenerateMealPlanHonorsSavedTimezoneForStartDateValidation(testingInstance *testing.T) {
	handler, _, catalogRepository, _, preferenceRepository, _, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	seedMealPlanCatalog(catalogRepository)
	savedTimezone := "Pacific/Kiritimati"
	if _, upsertError := preferenceRepository.UpsertNutritionPreferenceForUser(context.Background(), &models.NutritionPreference{
		UserID:                  userID,
		Timezone:                savedTimezone,
		DietaryPreferencesJSON:  "[]",
		AllergiesJSON:           "[]",
		DislikedIngredientsJSON: "[]",
		CuisinePreferencesJSON:  "[]",
		MealStructureJSON:       "[]",
		PreferredMealTimesJSON:  "{}",
	}); upsertError != nil {
		testingInstance.Fatalf("failed to seed nutrition preference: %v", upsertError)
	}
	location, locationError := time.LoadLocation(savedTimezone)
	if locationError != nil {
		testingInstance.Fatalf("failed to load test timezone: %v", locationError)
	}
	localPastDate := time.Now().In(location).AddDate(0, 0, -1).Format("2006-01-02")
	body := fmt.Sprintf(`{"duration":"daily","startDate":%q}`, localPastDate)
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/generate", bytes.NewReader([]byte(body)))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGenerateMealPlan(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 for past local startDate, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "startDate cannot be in the past") {
		testingInstance.Errorf("expected past startDate message, got %s", recorder.Body.String())
	}
}

func TestResolveMealPlanLocalDateStringUsesLocationAndFallsBackToUTC(testingInstance *testing.T) {
	referenceTime := time.Date(2026, 12, 20, 23, 30, 0, 0, time.UTC)
	aheadLocation, locationError := time.LoadLocation("Pacific/Kiritimati")
	if locationError != nil {
		testingInstance.Fatalf("failed to load ahead timezone: %v", locationError)
	}
	if resolvedDate := resolveMealPlanLocalDateString(aheadLocation, referenceTime); resolvedDate != "2026-12-21" {
		testingInstance.Errorf("expected ahead timezone local date 2026-12-21, got %q", resolvedDate)
	}
	if resolvedDate := resolveMealPlanLocalDateString(nil, referenceTime); resolvedDate != "2026-12-20" {
		testingInstance.Errorf("expected nil location to fall back to UTC date 2026-12-20, got %q", resolvedDate)
	}
}

func TestSwapMealPlanEntriesWithinSameDayPreservesSlotsAndCreatesNewVersion(testingInstance *testing.T) {
	handler, repository, _, _, _, _, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	entryA := makeMealPlanTestEntry("entry-a", "2026-12-20", "lunch", "2026-12-20T12:30:00Z", "rec-a", "Lunch Salad", 1, 300)
	entryA.SlotIndex = 0
	entryB := makeMealPlanTestEntry("entry-b", "2026-12-20", "dinner", "2026-12-20T19:00:00Z", "rec-b", "Dinner Bowl", 2, 500)
	entryB.SlotIndex = 1
	seedPlanWithEntries(testingInstance, repository, userID, "plan-same-day", []models.MealPlanEntry{entryA, entryB})

	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-same-day/entries/swap", bytes.NewReader([]byte(`{"entryIdA":"entry-a","entryIdB":"entry-b"}`)))
	request.SetPathValue("id", "plan-same-day")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleSwapMealPlanEntries(recorder, request)
	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	var response MealPlanDetailResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode swap response: %v", decodeError)
	}
	if response.CurrentVersion != 2 {
		testingInstance.Errorf("expected version 2 after swap, got %d", response.CurrentVersion)
	}
	entryByID := make(map[string]models.MealPlanEntry)
	for _, entry := range response.Entries {
		entryByID[entry.ID] = entry
	}
	swappedA := entryByID["entry-a"]
	swappedB := entryByID["entry-b"]
	if swappedA.Title != "Dinner Bowl" || swappedB.Title != "Lunch Salad" {
		testingInstance.Errorf("expected swapped titles, got A=%q B=%q", swappedA.Title, swappedB.Title)
	}
	if swappedA.MealType != "lunch" || swappedA.ScheduledTime != "2026-12-20T12:30:00Z" || swappedA.SlotIndex != 0 || swappedA.DayDate != "2026-12-20" {
		testingInstance.Errorf("expected slot A preserved, got %+v", swappedA)
	}
	if swappedB.MealType != "dinner" || swappedB.ScheduledTime != "2026-12-20T19:00:00Z" || swappedB.SlotIndex != 1 {
		testingInstance.Errorf("expected slot B preserved, got %+v", swappedB)
	}
	if swappedA.Servings != 2 || swappedB.Servings != 1 {
		testingInstance.Errorf("expected content servings swapped, got A=%v B=%v", swappedA.Servings, swappedB.Servings)
	}
	versions := repository.versionsByPlanID["plan-same-day"]
	if len(versions) != 2 || versions[1].ChangeReason != "Swapped meals" {
		testingInstance.Errorf("expected new version with reason Swapped meals, got %+v", versions)
	}
	var totals map[string]models.NutritionFacts
	_ = json.Unmarshal([]byte(response.DailyTotalsJSON), &totals)
	if totals["2026-12-20"].Calories != 1300 {
		testingInstance.Errorf("expected same-day total 500*2+300=1300, got %+v", totals)
	}
}

func TestSwapMealPlanEntriesAcrossDifferentDaysPreservesSlotTimesAndRecomputesTotals(testingInstance *testing.T) {
	handler, repository, _, _, _, _, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	mondayEntry := makeMealPlanTestEntry("entry-mon", "2026-12-21", "dinner", "2026-12-21T19:00:00Z", "rec-mon", "Monday Dinner", 1, 400)
	mondayEntry.SlotIndex = 2
	tuesdayEntry := makeMealPlanTestEntry("entry-tue", "2026-12-22", "dinner", "2026-12-22T19:30:00Z", "rec-tue", "Tuesday Dinner", 1, 600)
	tuesdayEntry.SlotIndex = 2
	seedPlanWithEntries(testingInstance, repository, userID, "plan-cross-day", []models.MealPlanEntry{mondayEntry, tuesdayEntry})

	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-cross-day/entries/swap", bytes.NewReader([]byte(`{"entryIdA":"entry-mon","entryIdB":"entry-tue"}`)))
	request.SetPathValue("id", "plan-cross-day")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleSwapMealPlanEntries(recorder, request)
	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	var response MealPlanDetailResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode cross-day swap: %v", decodeError)
	}
	entryByID := make(map[string]models.MealPlanEntry)
	for _, entry := range response.Entries {
		entryByID[entry.ID] = entry
	}
	mon := entryByID["entry-mon"]
	tue := entryByID["entry-tue"]
	if mon.Title != "Tuesday Dinner" || tue.Title != "Monday Dinner" {
		testingInstance.Errorf("expected cross-day content swap, got mon=%q tue=%q", mon.Title, tue.Title)
	}
	if mon.DayDate != "2026-12-21" || mon.ScheduledTime != "2026-12-21T19:00:00Z" || mon.MealType != "dinner" || mon.SlotIndex != 2 {
		testingInstance.Errorf("expected Monday slot metadata preserved, got %+v", mon)
	}
	if tue.DayDate != "2026-12-22" || tue.ScheduledTime != "2026-12-22T19:30:00Z" || tue.MealType != "dinner" || tue.SlotIndex != 2 {
		testingInstance.Errorf("expected Tuesday slot metadata preserved, got %+v", tue)
	}
	var totals map[string]models.NutritionFacts
	_ = json.Unmarshal([]byte(response.DailyTotalsJSON), &totals)
	if totals["2026-12-21"].Calories != 600 || totals["2026-12-22"].Calories != 400 {
		testingInstance.Errorf("expected recomputed daily totals Monday=600 Tuesday=400, got %+v", totals)
	}
	if response.CurrentVersion != 2 {
		testingInstance.Errorf("expected new version 2, got %d", response.CurrentVersion)
	}
}

func TestSelectMealPlanAlternativePromotesAlternativeAndArchivesPreviousMeal(testingInstance *testing.T) {
	handler, repository, catalogRepository, _, _, _, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	seedMealPlanCatalog(catalogRepository)
	entry := makeMealPlanTestEntry("entry-alt", "2026-12-20", "dinner", "2026-12-20T19:00:00Z", "rec-old", "Original Meal", 1, 300)
	entry.AlternativesJSON = `[{"recipeId":"rec-bowl","title":"Tofu Bowl","servings":1,"nutrition":{"calories":520,"carbs":50,"protein":30,"fats":18},"allergens":[],"img":"/images/alt.svg"}]`
	seedPlanWithEntries(testingInstance, repository, userID, "plan-alt", []models.MealPlanEntry{entry})

	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-alt/entries/entry-alt/select-alternative", bytes.NewReader([]byte(`{"alternativeRecipeId":"rec-bowl"}`)))
	request.SetPathValue("id", "plan-alt")
	request.SetPathValue("entryId", "entry-alt")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleSelectMealPlanAlternative(recorder, request)
	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	var response MealPlanDetailResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode select-alternative response: %v", decodeError)
	}
	if len(response.Entries) != 1 {
		testingInstance.Fatalf("expected one entry, got %d", len(response.Entries))
	}
	updated := response.Entries[0]
	if updated.Title != "Tofu Bowl" || updated.RecipeID == nil || *updated.RecipeID != "rec-bowl" {
		testingInstance.Errorf("expected alternative promoted to active meal, got %+v", updated)
	}
	if !strings.Contains(updated.AlternativesJSON, "Original Meal") {
		testingInstance.Errorf("expected previous meal moved into alternatives, got %s", updated.AlternativesJSON)
	}
	if !strings.Contains(updated.IngredientsJSON, `"unit":"milliliter"`) {
		testingInstance.Errorf("expected catalog-resolved olive oil milliliter unit, got %s", updated.IngredientsJSON)
	}
	if response.CurrentVersion != 2 {
		testingInstance.Errorf("expected version 2, got %d", response.CurrentVersion)
	}

	// Missing alternative returns 404.
	missingRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-alt/entries/entry-alt/select-alternative", bytes.NewReader([]byte(`{"alternativeRecipeId":"rec-nope"}`)))
	missingRequest.SetPathValue("id", "plan-alt")
	missingRequest.SetPathValue("entryId", "entry-alt")
	missingRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	missingRecorder := httptest.NewRecorder()
	handler.HandleSelectMealPlanAlternative(missingRecorder, missingRequest)
	if missingRecorder.Code != http.StatusNotFound {
		testingInstance.Errorf("expected 404 for missing alternative, got %d (%s)", missingRecorder.Code, missingRecorder.Body.String())
	}

	// Blank alternativeRecipeId returns 400.
	blankRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-alt/entries/entry-alt/select-alternative", bytes.NewReader([]byte(`{"alternativeRecipeId":" "}`)))
	blankRequest.SetPathValue("id", "plan-alt")
	blankRequest.SetPathValue("entryId", "entry-alt")
	blankRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	blankRecorder := httptest.NewRecorder()
	handler.HandleSelectMealPlanAlternative(blankRecorder, blankRequest)
	if blankRecorder.Code != http.StatusBadRequest {
		testingInstance.Errorf("expected 400 for blank alternativeRecipeId, got %d (%s)", blankRecorder.Code, blankRecorder.Body.String())
	}
}

func TestAddManualMealPlanEntryUsesCalculateNutritionAndValidatesCanonicalUnitsAndDates(testingInstance *testing.T) {
	handler, repository, catalogRepository, _, _, recipeAIClient, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	seedMealPlanCatalog(catalogRepository)
	recipeAIClient.calculateResponse = &nutrition.CalculateNutritionResponse{
		Servings:                 1,
		PerServing:               nutrition.NutritionValues{Calories: 320, Carbs: 45, Protein: 25, Fats: 6},
		Total:                    nutrition.NutritionValues{Calories: 320, Carbs: 45, Protein: 25, Fats: 6},
		PerServingMicronutrients: map[string]float64{"calcium_mg": 300},
		Allergens:                []string{"milk-dairy"},
	}
	seedPlanWithEntries(testingInstance, repository, userID, "plan-manual", []models.MealPlanEntry{
		makeMealPlanTestEntry("entry-existing", "2026-12-20", "lunch", "2026-12-20T12:30:00Z", "rec-bowl", "Existing", 1, 400),
	})

	validBody := `{"dayDate":"2026-12-20","mealType":"snack","scheduledTime":"2026-12-20T16:00:00+02:00","title":"Protein Banana Shake","servings":1,"ingredients":[{"name":"banana","quantity":120,"unit":"gram"},{"name":"milk","quantity":250,"unit":"milliliter"}]}`
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-manual/entries", bytes.NewReader([]byte(validBody)))
	request.SetPathValue("id", "plan-manual")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleAddManualMealPlanEntry(recorder, request)
	if recorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	if len(recipeAIClient.calculateRequests) != 1 {
		testingInstance.Fatalf("expected one CalculateNutrition call, got %d", len(recipeAIClient.calculateRequests))
	}
	capturedCalculate := recipeAIClient.calculateRequests[0]
	if capturedCalculate.Servings != 1 || len(capturedCalculate.Ingredients) != 2 {
		testingInstance.Errorf("expected calculate request with 2 ingredients for 1 serving, got %+v", capturedCalculate)
	}
	if capturedCalculate.Ingredients[0].Unit != "gram" || capturedCalculate.Ingredients[1].Unit != "milliliter" {
		testingInstance.Errorf("expected canonical units forwarded, got %+v", capturedCalculate.Ingredients)
	}
	var response MealPlanDetailResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode manual entry response: %v", decodeError)
	}
	if response.CurrentVersion != 2 || len(response.Entries) != 2 {
		testingInstance.Fatalf("expected version 2 with 2 entries, got version=%d entries=%d", response.CurrentVersion, len(response.Entries))
	}
	var manualEntry *models.MealPlanEntry
	for index := range response.Entries {
		if response.Entries[index].Title == "Protein Banana Shake" {
			manualEntry = &response.Entries[index]
		}
	}
	if manualEntry == nil {
		testingInstance.Fatal("expected manual entry to be present")
	}
	if !manualEntry.IsManual || manualEntry.MealType != "snack" || manualEntry.SlotIndex != 1 {
		testingInstance.Errorf("expected manual entry with next slot index, got %+v", manualEntry)
	}
	if !strings.Contains(manualEntry.NutritionJSON, `"calories":320`) || !strings.Contains(manualEntry.AllergensJSON, "milk-dairy") {
		testingInstance.Errorf("expected authoritative nutrition/allergens saved, got nutrition=%s allergens=%s", manualEntry.NutritionJSON, manualEntry.AllergensJSON)
	}
	if !strings.Contains(manualEntry.IngredientsJSON, `"id":"ing-milk"`) || !strings.Contains(manualEntry.IngredientsJSON, `"unit":"milliliter"`) {
		testingInstance.Errorf("expected enriched catalog ID and canonical units, got %s", manualEntry.IngredientsJSON)
	}

	invalidBodies := []string{
		`{"dayDate":"2026-13-40","mealType":"snack","scheduledTime":"2026-12-20T16:00:00+02:00","title":"Shake","servings":1,"ingredients":[{"name":"milk","quantity":250,"unit":"milliliter"}]}`,
		`{"dayDate":"2026-12-20","mealType":"snack","scheduledTime":"not-a-time","title":"Shake","servings":1,"ingredients":[{"name":"milk","quantity":250,"unit":"milliliter"}]}`,
		`{"dayDate":"2026-12-20","mealType":"snack","scheduledTime":"2026-12-20T16:00:00+02:00","title":"Shake","servings":1,"ingredients":[{"name":"milk","quantity":250,"unit":"cup"}]}`,
	}
	for _, invalidBody := range invalidBodies {
		invalidRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-manual/entries", bytes.NewReader([]byte(invalidBody)))
		invalidRequest.SetPathValue("id", "plan-manual")
		invalidRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		invalidRecorder := httptest.NewRecorder()
		handler.HandleAddManualMealPlanEntry(invalidRecorder, invalidRequest)
		if invalidRecorder.Code != http.StatusBadRequest {
			testingInstance.Errorf("expected 400 for body %s, got %d (%s)", invalidBody, invalidRecorder.Code, invalidRecorder.Body.String())
		}
	}
	if len(recipeAIClient.calculateRequests) != 1 {
		testingInstance.Errorf("expected no extra CalculateNutrition calls for invalid payloads, got %d", len(recipeAIClient.calculateRequests))
	}
}

func TestAddManualMealPlanEntrySearchesCatalogForUnmatchedIngredientName(testingInstance *testing.T) {
	handler, repository, catalogRepository, _, _, recipeAIClient, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	seedMealPlanCatalog(catalogRepository)
	recipeAIClient.calculateResponse = &nutrition.CalculateNutritionResponse{
		Servings:   1,
		PerServing: nutrition.NutritionValues{Calories: 250, Carbs: 0, Protein: 46, Fats: 5},
		Total:      nutrition.NutritionValues{Calories: 250, Carbs: 0, Protein: 46, Fats: 5},
		Allergens:  []string{},
	}
	seedPlanWithEntries(testingInstance, repository, userID, "plan-manual-search", []models.MealPlanEntry{
		makeMealPlanTestEntry("entry-existing", "2026-12-20", "lunch", "2026-12-20T12:30:00Z", "rec-bowl", "Existing", 1, 400),
	})
	body := `{"dayDate":"2026-12-20","mealType":"dinner","scheduledTime":"2026-12-20T19:00:00Z","title":"Grilled Chicken","servings":1,"ingredients":[{"name":"chicken","quantity":150,"unit":"gram"}]}`
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-manual-search/entries", bytes.NewReader([]byte(body)))
	request.SetPathValue("id", "plan-manual-search")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleAddManualMealPlanEntry(recorder, request)
	if recorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created resolving chicken via catalog search, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	if len(recipeAIClient.calculateRequests) != 1 {
		testingInstance.Fatalf("expected one CalculateNutrition call, got %d", len(recipeAIClient.calculateRequests))
	}
	capturedCalculate := recipeAIClient.calculateRequests[0]
	if len(capturedCalculate.IngredientCatalog) != 1 ||
		capturedCalculate.IngredientCatalog[0].ID != "ing-chicken" ||
		capturedCalculate.IngredientCatalog[0].Label != "chicken breast" {
		testingInstance.Errorf("expected chicken breast catalog entry, got %+v", capturedCalculate.IngredientCatalog)
	}
	if len(capturedCalculate.Ingredients) != 1 ||
		capturedCalculate.Ingredients[0].Name != "chicken breast" ||
		capturedCalculate.Ingredients[0].ID == nil ||
		*capturedCalculate.Ingredients[0].ID != "ing-chicken" {
		testingInstance.Errorf("expected ingredient mapped to chicken breast catalog row, got %+v", capturedCalculate.Ingredients)
	}
	var response MealPlanDetailResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode manual entry response: %v", decodeError)
	}
	var manualEntry *models.MealPlanEntry
	for index := range response.Entries {
		if response.Entries[index].Title == "Grilled Chicken" {
			manualEntry = &response.Entries[index]
		}
	}
	if manualEntry == nil {
		testingInstance.Fatal("expected manual entry to be present")
	}
	if !strings.Contains(manualEntry.IngredientsJSON, `"id":"ing-chicken"`) || !strings.Contains(manualEntry.IngredientsJSON, `"name":"chicken breast"`) {
		testingInstance.Errorf("expected saved ingredient mapped to chicken breast, got %s", manualEntry.IngredientsJSON)
	}
}

func TestAddManualMealPlanEntryAlignsUnitToMatchedLiquidCatalogIngredient(testingInstance *testing.T) {
	handler, repository, catalogRepository, _, _, recipeAIClient, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	seedMealPlanCatalog(catalogRepository)
	recipeAIClient.calculateResponse = &nutrition.CalculateNutritionResponse{
		Servings:   1,
		PerServing: nutrition.NutritionValues{Calories: 150, Carbs: 12, Protein: 8, Fats: 8},
		Total:      nutrition.NutritionValues{Calories: 150, Carbs: 12, Protein: 8, Fats: 8},
		Allergens:  []string{"milk-dairy"},
	}
	seedPlanWithEntries(testingInstance, repository, userID, "plan-manual-liquid", []models.MealPlanEntry{
		makeMealPlanTestEntry("entry-existing", "2026-12-20", "lunch", "2026-12-20T12:30:00Z", "rec-bowl", "Existing", 1, 400),
	})
	body := `{"dayDate":"2026-12-20","mealType":"snack","scheduledTime":"2026-12-20T16:00:00Z","title":"Glass of Milk","servings":1,"ingredients":[{"name":"milk","quantity":250,"unit":"gram"}]}`
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-manual-liquid/entries", bytes.NewReader([]byte(body)))
	request.SetPathValue("id", "plan-manual-liquid")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleAddManualMealPlanEntry(recorder, request)
	if recorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created when aligned to catalog liquid unit, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	if len(recipeAIClient.calculateRequests) != 1 {
		testingInstance.Fatalf("expected one CalculateNutrition call, got %d", len(recipeAIClient.calculateRequests))
	}
	capturedCalculate := recipeAIClient.calculateRequests[0]
	if len(capturedCalculate.Ingredients) != 1 || capturedCalculate.Ingredients[0].Unit != "milliliter" {
		testingInstance.Errorf("expected CalculateNutrition ingredient unit corrected to milliliter, got %+v", capturedCalculate.Ingredients)
	}
	var response MealPlanDetailResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode manual entry response: %v", decodeError)
	}
	var manualEntry *models.MealPlanEntry
	for index := range response.Entries {
		if response.Entries[index].Title == "Glass of Milk" {
			manualEntry = &response.Entries[index]
		}
	}
	if manualEntry == nil {
		testingInstance.Fatal("expected manual entry to be present")
	}
	if !strings.Contains(manualEntry.IngredientsJSON, `"id":"ing-milk"`) || !strings.Contains(manualEntry.IngredientsJSON, `"unit":"milliliter"`) {
		testingInstance.Errorf("expected saved ingredient unit corrected to milliliter, got %s", manualEntry.IngredientsJSON)
	}
}

func TestAddManualMealPlanEntryReturns400WhenNoCatalogIngredientsMatch(testingInstance *testing.T) {
	handler, repository, catalogRepository, _, _, recipeAIClient, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	seedMealPlanCatalog(catalogRepository)
	seedPlanWithEntries(testingInstance, repository, userID, "plan-manual-miss", []models.MealPlanEntry{
		makeMealPlanTestEntry("entry-existing", "2026-12-20", "lunch", "2026-12-20T12:30:00Z", "rec-bowl", "Existing", 1, 400),
	})
	body := `{"dayDate":"2026-12-20","mealType":"dinner","scheduledTime":"2026-12-20T19:00:00Z","title":"Mystery Meal","servings":1,"ingredients":[{"name":"unobtainium powder","quantity":10,"unit":"gram"}]}`
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-manual-miss/entries", bytes.NewReader([]byte(body)))
	request.SetPathValue("id", "plan-manual-miss")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleAddManualMealPlanEntry(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 when no catalog ingredients match, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "Could not match those ingredients in the nutrition catalog. Try selecting ingredients from the catalog suggestions.") {
		testingInstance.Errorf("expected clear unmatched catalog message, got %s", recorder.Body.String())
	}
	if len(recipeAIClient.calculateRequests) != 0 {
		testingInstance.Errorf("expected no CalculateNutrition call when catalog is empty, got %d", len(recipeAIClient.calculateRequests))
	}
	if planRecord := repository.plansByID["plan-manual-miss"]; planRecord.CurrentVersion != 1 {
		testingInstance.Errorf("expected plan version to remain 1, got %d", planRecord.CurrentVersion)
	}
}

func TestMealPlanDetailResolvesOrSkipsBlankAlternativeTitles(testingInstance *testing.T) {
	handler, repository, catalogRepository, _, _, _, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	seedMealPlanCatalog(catalogRepository)
	entry := makeMealPlanTestEntry("entry-alt-titles", "2026-12-20", "dinner", "2026-12-20T19:00:00Z", "rec-old", "Original Meal", 1, 300)
	entry.AlternativesJSON = `[{"recipeId":"rec-bowl","title":"   "},{"recipeId":"rec-missing","title":""},{"recipeId":"rec-oats","title":"Existing Alt"}]`
	seedPlanWithEntries(testingInstance, repository, userID, "plan-alt-titles", []models.MealPlanEntry{entry})
	request := httptest.NewRequest(http.MethodGet, "/api/nutrition/meal-plans/plan-alt-titles", nil)
	request.SetPathValue("id", "plan-alt-titles")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGetMealPlanByID(recorder, request)
	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	var response MealPlanDetailResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode detail response: %v", decodeError)
	}
	if len(response.Entries) != 1 {
		testingInstance.Fatalf("expected one entry, got %d", len(response.Entries))
	}
	alternatives := parseMealPlanAlternativesJSON(response.Entries[0].AlternativesJSON)
	if len(alternatives) != 2 {
		testingInstance.Fatalf("expected unresolved blank alternative skipped leaving 2, got %+v", alternatives)
	}
	if alternatives[0].RecipeID != "rec-bowl" || alternatives[0].Title != "Tofu Bowl" {
		testingInstance.Errorf("expected blank title resolved to Tofu Bowl, got %+v", alternatives[0])
	}
	if alternatives[1].RecipeID != "rec-oats" || alternatives[1].Title != "Existing Alt" {
		testingInstance.Errorf("expected existing alternative preserved, got %+v", alternatives[1])
	}
}

func TestSelectMealPlanAlternativeResolvesBlankAlternativeTitleFromCatalog(testingInstance *testing.T) {
	handler, repository, catalogRepository, _, _, _, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	seedMealPlanCatalog(catalogRepository)
	entry := makeMealPlanTestEntry("entry-alt-blank", "2026-12-20", "dinner", "2026-12-20T19:00:00Z", "rec-old", "Original Meal", 1, 300)
	entry.AlternativesJSON = `[{"recipeId":"rec-bowl","title":"","servings":1}]`
	seedPlanWithEntries(testingInstance, repository, userID, "plan-alt-blank", []models.MealPlanEntry{entry})
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-alt-blank/entries/entry-alt-blank/select-alternative", bytes.NewReader([]byte(`{"alternativeRecipeId":"rec-bowl"}`)))
	request.SetPathValue("id", "plan-alt-blank")
	request.SetPathValue("entryId", "entry-alt-blank")
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleSelectMealPlanAlternative(recorder, request)
	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	var response MealPlanDetailResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode select alternative response: %v", decodeError)
	}
	if len(response.Entries) != 1 || response.Entries[0].Title != "Tofu Bowl" {
		testingInstance.Errorf("expected blank-title alternative promoted with catalog title, got %+v", response.Entries)
	}
	remainingAlternatives := parseMealPlanAlternativesJSON(response.Entries[0].AlternativesJSON)
	for _, alternative := range remainingAlternatives {
		if strings.TrimSpace(alternative.Title) == "" {
			testingInstance.Errorf("expected no blank alternative titles in response, got %+v", remainingAlternatives)
		}
	}
}

func TestRestoreMealPlanVersionIsNonDestructiveAndCreatesCurrentVersionPlusOne(testingInstance *testing.T) {
	handler, repository, _, _, _, _, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	versionOneEntry := makeMealPlanTestEntry("entry-v1", "2026-12-20", "breakfast", "2026-12-20T08:00:00Z", "rec-oats", "Version One", 1, 300)
	seedPlanWithEntries(testingInstance, repository, userID, "plan-restore", []models.MealPlanEntry{versionOneEntry})

	// Create version 2 with different content.
	versionTwoEntry := makeMealPlanTestEntry("entry-v2", "2026-12-20", "dinner", "2026-12-20T19:00:00Z", "rec-bowl", "Version Two", 1, 600)
	if _, replaceError := repository.ReplaceMealPlanEntriesAsNewVersion(
		context.Background(), userID, "plan-restore", []models.MealPlanEntry{versionTwoEntry},
		computeMealPlanDailyTotalsJSON([]models.MealPlanEntry{versionTwoEntry}), "Strategy v2", "[]", "Updated to v2",
	); replaceError != nil {
		testingInstance.Fatalf("failed to create version 2: %v", replaceError)
	}

	restoreRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-restore/versions/1/restore", nil)
	restoreRequest.SetPathValue("id", "plan-restore")
	restoreRequest.SetPathValue("version", "1")
	restoreRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	restoreRecorder := httptest.NewRecorder()
	handler.HandleRestoreMealPlanVersion(restoreRecorder, restoreRequest)
	if restoreRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d (%s)", restoreRecorder.Code, restoreRecorder.Body.String())
	}
	var restoredResponse MealPlanDetailResponse
	if decodeError := json.Unmarshal(restoreRecorder.Body.Bytes(), &restoredResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode restore response: %v", decodeError)
	}
	if restoredResponse.CurrentVersion != 3 {
		testingInstance.Errorf("expected non-destructive restore to create version 3, got %d", restoredResponse.CurrentVersion)
	}
	if len(restoredResponse.Entries) != 1 || restoredResponse.Entries[0].Title != "Version One" {
		testingInstance.Errorf("expected version 1 entries restored, got %+v", restoredResponse.Entries)
	}
	if restoredResponse.AIStrategySummary != "Seed strategy" {
		testingInstance.Errorf("expected version 1 strategy restored, got %q", restoredResponse.AIStrategySummary)
	}

	// Version history remains intact and ordered with the restore entry appended.
	versionsRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/meal-plans/plan-restore/versions", nil)
	versionsRequest.SetPathValue("id", "plan-restore")
	versionsRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	versionsRecorder := httptest.NewRecorder()
	handler.HandleListMealPlanVersions(versionsRecorder, versionsRequest)
	if versionsRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK listing versions, got %d (%s)", versionsRecorder.Code, versionsRecorder.Body.String())
	}
	var versions []MealPlanVersionSummaryResponse
	if decodeError := json.Unmarshal(versionsRecorder.Body.Bytes(), &versions); decodeError != nil {
		testingInstance.Fatalf("failed to decode versions response: %v", decodeError)
	}
	if len(versions) != 3 {
		testingInstance.Fatalf("expected 3 versions including restored snapshot, got %+v", versions)
	}
	if versions[0].VersionNumber != 1 || versions[1].VersionNumber != 2 || versions[2].VersionNumber != 3 {
		testingInstance.Errorf("expected ordered versions 1,2,3, got %+v", versions)
	}
	if versions[2].ChangeReason != "Restored from version 1" || versions[2].CreatedAt.IsZero() {
		testingInstance.Errorf("expected restore change reason and createdAt, got %+v", versions[2])
	}
	// Original version 2 snapshot is untouched.
	versionTwo := repository.versionsByPlanID["plan-restore"][1]
	if !strings.Contains(versionTwo.SnapshotJSON, "Version Two") {
		testingInstance.Errorf("expected version 2 snapshot preserved, got %s", versionTwo.SnapshotJSON)
	}

	// Invalid version parameter is rejected with 400; missing version returns 404.
	invalidVersionRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-restore/versions/abc/restore", nil)
	invalidVersionRequest.SetPathValue("id", "plan-restore")
	invalidVersionRequest.SetPathValue("version", "abc")
	invalidVersionRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	invalidVersionRecorder := httptest.NewRecorder()
	handler.HandleRestoreMealPlanVersion(invalidVersionRecorder, invalidVersionRequest)
	if invalidVersionRecorder.Code != http.StatusBadRequest {
		testingInstance.Errorf("expected 400 for invalid version, got %d", invalidVersionRecorder.Code)
	}
	missingVersionRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-restore/versions/99/restore", nil)
	missingVersionRequest.SetPathValue("id", "plan-restore")
	missingVersionRequest.SetPathValue("version", "99")
	missingVersionRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	missingVersionRecorder := httptest.NewRecorder()
	handler.HandleRestoreMealPlanVersion(missingVersionRecorder, missingVersionRequest)
	if missingVersionRecorder.Code != http.StatusNotFound {
		testingInstance.Errorf("expected 404 for missing version, got %d", missingVersionRecorder.Code)
	}
}

func TestRegenerateSingleEntryAndWholePlanPreserveSlotsAndCreateVersions(testingInstance *testing.T) {
	handler, repository, catalogRepository, _, _, _, mealPlanAIClient, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	seedMealPlanCatalog(catalogRepository)
	entryOne := makeMealPlanTestEntry("entry-one", "2026-12-20", "breakfast", "2026-12-20T08:00:00Z", "rec-oats", "Oatmeal", 1, 350)
	entryTwo := makeMealPlanTestEntry("entry-two", "2026-12-20", "dinner", "2026-12-20T19:00:00Z", "rec-bowl", "Tofu Bowl", 1, 520)
	seedPlanWithEntries(testingInstance, repository, userID, "plan-regen", []models.MealPlanEntry{entryOne, entryTwo})

	mealPlanAIClient.regenerateResponse = &nutrition.GeneratedMealSlot{
		RecipeID: "rec-regenerated", Title: "Regenerated Single", Cuisine: "Italian", Servings: 1.5,
		Time: 25, DifficultyLevel: "medium", Nutrition: nutrition.NutritionValues{Calories: 410, Carbs: 35, Protein: 28, Fats: 16},
	}
	singleRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-regen/entries/entry-one/regenerate", nil)
	singleRequest.SetPathValue("id", "plan-regen")
	singleRequest.SetPathValue("entryId", "entry-one")
	singleRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	singleRecorder := httptest.NewRecorder()
	handler.HandleRegenerateMealPlanEntry(singleRecorder, singleRequest)
	if singleRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK for entry regenerate, got %d (%s)", singleRecorder.Code, singleRecorder.Body.String())
	}
	var singleResponse MealPlanDetailResponse
	if decodeError := json.Unmarshal(singleRecorder.Body.Bytes(), &singleResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode regenerate entry response: %v", decodeError)
	}
	if singleResponse.CurrentVersion != 2 || len(mealPlanAIClient.regenerateRequests) != 1 {
		testingInstance.Fatalf("expected version 2 and one regenerate call, got version=%d calls=%d", singleResponse.CurrentVersion, len(mealPlanAIClient.regenerateRequests))
	}
	firstRequest := mealPlanAIClient.regenerateRequests[0]
	if len(firstRequest.ExcludedRecipeIDs) == 0 || firstRequest.ExcludedRecipeIDs[0] != "rec-oats" {
		testingInstance.Errorf("expected previous recipe excluded, got %v", firstRequest.ExcludedRecipeIDs)
	}
	for _, entry := range singleResponse.Entries {
		if entry.ID == "entry-one" {
			if entry.Title != "Regenerated Single" || entry.DayDate != "2026-12-20" || entry.MealType != "breakfast" || entry.ScheduledTime != "2026-12-20T08:00:00Z" {
				testingInstance.Errorf("expected regenerated content with preserved slot metadata, got %+v", entry)
			}
		}
	}

	// Whole-plan regenerate calls RegenerateMealSlot once per entry and creates another version.
	wholeRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/meal-plans/plan-regen/regenerate", nil)
	wholeRequest.SetPathValue("id", "plan-regen")
	wholeRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	wholeRecorder := httptest.NewRecorder()
	handler.HandleRegenerateMealPlan(wholeRecorder, wholeRequest)
	if wholeRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK for whole regenerate, got %d (%s)", wholeRecorder.Code, wholeRecorder.Body.String())
	}
	var wholeResponse MealPlanDetailResponse
	if decodeError := json.Unmarshal(wholeRecorder.Body.Bytes(), &wholeResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode whole regenerate response: %v", decodeError)
	}
	if wholeResponse.CurrentVersion != 3 || len(mealPlanAIClient.regenerateRequests) != 3 {
		testingInstance.Errorf("expected version 3 and 3 total regenerate calls, got version=%d calls=%d", wholeResponse.CurrentVersion, len(mealPlanAIClient.regenerateRequests))
	}
}

func TestListMealPlansAndDeleteRespectUserScope(testingInstance *testing.T) {
	handler, repository, _, _, _, _, _, userID, accessToken := createMealPlanHandlerTestHarness(testingInstance)
	seedPlanWithEntries(testingInstance, repository, userID, "plan-list", []models.MealPlanEntry{
		makeMealPlanTestEntry("entry-list", "2026-12-20", "lunch", "2026-12-20T12:30:00Z", "rec-bowl", "Bowl", 1, 500),
	})
	seedPlanWithEntries(testingInstance, repository, "someone-else", "plan-other", nil)

	listRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/meal-plans", nil)
	listRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	listRecorder := httptest.NewRecorder()
	handler.HandleListMealPlans(listRecorder, listRequest)
	if listRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK, got %d", listRecorder.Code)
	}
	var plans []models.MealPlan
	if decodeError := json.Unmarshal(listRecorder.Body.Bytes(), &plans); decodeError != nil {
		testingInstance.Fatalf("failed to decode plans: %v", decodeError)
	}
	if len(plans) != 1 || plans[0].ID != "plan-list" {
		testingInstance.Errorf("expected only authenticated user's plan, got %+v", plans)
	}

	deleteRequest := httptest.NewRequest(http.MethodDelete, "/api/nutrition/meal-plans/plan-list", nil)
	deleteRequest.SetPathValue("id", "plan-list")
	deleteRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	deleteRecorder := httptest.NewRecorder()
	handler.HandleDeleteMealPlan(deleteRecorder, deleteRequest)
	if deleteRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 deleting own plan, got %d (%s)", deleteRecorder.Code, deleteRecorder.Body.String())
	}
	afterDeleteRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/meal-plans/plan-list", nil)
	afterDeleteRequest.SetPathValue("id", "plan-list")
	afterDeleteRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	afterDeleteRecorder := httptest.NewRecorder()
	handler.HandleGetMealPlanByID(afterDeleteRecorder, afterDeleteRequest)
	if afterDeleteRecorder.Code != http.StatusNotFound {
		testingInstance.Errorf("expected deleted plan to be 404, got %d", afterDeleteRecorder.Code)
	}
}

func TestNutritionMealPlanNutritionalBalanceScoreAggregatesMacrosPerDay(testingInstance *testing.T) {
	balancedEntries := []models.MealPlanEntry{
		buildCommunityMealPlanEntry("entry-b", "2026-12-20", "breakfast", "ing-oats", "oats", 1, 300, 5, 40, 5, "{}"),
		buildCommunityMealPlanEntry("entry-d", "2026-12-20", "dinner", "ing-tofu", "tofu", 1, 500, 20, 5, 25, "{}"),
	}
	if score := computeMealPlanNutritionalBalanceScore(balancedEntries); score != 10.0 {
		testingInstance.Errorf("expected balanced daily aggregate macro split to score 10, got %v", score)
	}

	multiDayEntries := append(append([]models.MealPlanEntry{}, balancedEntries...),
		buildCommunityMealPlanEntry("entry-l2", "2026-12-21", "lunch", "ing-chicken", "chicken", 1, 600, 100, 0, 0, "{}"),
	)
	if score := computeMealPlanNutritionalBalanceScore(multiDayEntries); score != 5.0 {
		testingInstance.Errorf("expected average of balanced day (10) and skewed day (0) to be 5, got %v", score)
	}
}

func TestNutritionMealPlanMicronutrientCoverageTreatsSodiumAsExcessOnly(testingInstance *testing.T) {
	containsKey := func(values []string, target string) bool {
		for _, value := range values {
			if value == target {
				return true
			}
		}
		return false
	}

	lowSodiumCoverage := computeMealPlanMicronutrientCoverage([]models.MealPlanEntry{
		buildCommunityMealPlanEntry("entry-low-sodium", "2026-12-20", "dinner", "ing-tofu", "tofu", 1, 500, 30, 50, 15, `{"sodium_mg":500}`),
	})
	if containsKey(lowSodiumCoverage.Deficiencies, "sodium_mg") {
		testingInstance.Errorf("expected low sodium not to be deficient, got %+v", lowSodiumCoverage)
	}
	if containsKey(lowSodiumCoverage.Excess, "sodium_mg") {
		testingInstance.Errorf("expected low sodium not to be excess, got %+v", lowSodiumCoverage)
	}

	thresholdSodiumCoverage := computeMealPlanMicronutrientCoverage([]models.MealPlanEntry{
		buildCommunityMealPlanEntry("entry-threshold-sodium", "2026-12-20", "dinner", "ing-tofu", "tofu", 1, 500, 30, 50, 15, `{"sodium_mg":3450}`),
	})
	if containsKey(thresholdSodiumCoverage.Excess, "sodium_mg") || containsKey(thresholdSodiumCoverage.Deficiencies, "sodium_mg") {
		testingInstance.Errorf("expected 150%% sodium RDA to be optimal, got %+v", thresholdSodiumCoverage)
	}

	highSodiumCoverage := computeMealPlanMicronutrientCoverage([]models.MealPlanEntry{
		buildCommunityMealPlanEntry("entry-high-sodium", "2026-12-20", "dinner", "ing-tofu", "tofu", 1, 500, 30, 50, 15, `{"sodium_mg":3451}`),
	})
	if !containsKey(highSodiumCoverage.Excess, "sodium_mg") {
		testingInstance.Errorf("expected sodium above 150%% RDA to be excess, got %+v", highSodiumCoverage)
	}
	if containsKey(highSodiumCoverage.Deficiencies, "sodium_mg") {
		testingInstance.Errorf("expected sodium never to be deficient, got %+v", highSodiumCoverage)
	}
}

func TestNutritionMealPlanCandidateRecipesAreBalancedDeduplicatedAndAllergenSafe(testingInstance *testing.T) {
	handler, _, catalogRepository, _, _, _, _, userID, _ := createMealPlanHandlerTestHarness(testingInstance)
	mealTypes := []string{"breakfast", "lunch", "dinner", "snack"}
	for _, mealType := range mealTypes {
		for index := 0; index < 12; index++ {
			catalogRepository.recipes = append(catalogRepository.recipes, models.Recipe{
				ID:    fmt.Sprintf("rec-%s-%02d", mealType, index),
				Title: fmt.Sprintf("%s recipe %d", mealType, index),
				Meal:  mealType,
			})
		}
		catalogRepository.recipes = append(catalogRepository.recipes, models.Recipe{
			ID:        "rec-peanuts-" + mealType,
			Title:     "Peanuts Treat " + mealType,
			Meal:      mealType,
			Allergens: []string{"peanuts"},
		})
	}

	request := httptest.NewRequest(http.MethodGet, "/api/nutrition/meal-plans/generate", nil)
	candidateRecipes, retrievalError := handler.retrieveMealPlanCandidateRecipes(
		request, userID, "", []string{"peanuts"},
	)
	if retrievalError != nil {
		testingInstance.Fatalf("expected candidate recipe retrieval to succeed, got %v", retrievalError)
	}
	if len(candidateRecipes) != maximumMealPlanRetrievedRecipes {
		testingInstance.Fatalf("expected %d candidate recipes, got %d", maximumMealPlanRetrievedRecipes, len(candidateRecipes))
	}
	recipesByMealType := map[string]int{}
	seenRecipeIDs := map[string]struct{}{}
	for _, recipe := range candidateRecipes {
		if recipe.ID == "rec-peanuts-"+recipe.Meal {
			testingInstance.Errorf("expected allergen recipe to be excluded, got %s", recipe.ID)
		}
		for _, allergen := range recipe.Allergens {
			if strings.EqualFold(allergen, "peanuts") {
				testingInstance.Errorf("expected no peanut-containing candidate, got %+v", recipe)
			}
		}
		if _, seen := seenRecipeIDs[recipe.ID]; seen {
			testingInstance.Errorf("expected deduplicated candidates, got duplicate %s", recipe.ID)
		}
		seenRecipeIDs[recipe.ID] = struct{}{}
		recipesByMealType[strings.ToLower(strings.TrimSpace(recipe.Meal))]++
	}
	for _, mealType := range mealTypes {
		if recipesByMealType[mealType] != 10 {
			testingInstance.Errorf("expected 10 balanced %s candidates, got %d", mealType, recipesByMealType[mealType])
		}
	}
}
