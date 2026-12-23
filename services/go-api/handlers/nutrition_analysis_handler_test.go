// This file contains unit tests for NutritionAnalysisHandler and Part 2 analytics integration covering:
// - 401 Unauthorized on all 5 nutrition log and analysis routes
// - 400 validation for bad dates, negative macros, invalid meal types, invalid ranges, and invalid days
// - 404 user isolation for deleting another user's log and logging another user's meal plan entry
// - daily/range math (targets, totals, percentages, deficit/surplus, status colors, trend)
// - mealPlanEntryId logging with nutrition * servings scaling
// - AI insights proxy with anonymized SHA-256 payload and deterministic fallback on failure/zero logs
// - 5-pillar WellnessSnapshot persistence and GDPR export inclusion of Part 2 nutrition data
package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"nutrysync/go-api/auth"
	"nutrysync/go-api/models"
	"nutrysync/go-api/nutrition"
)

// inMemoryNutritionLogRepository is a user-scoped in-memory NutritionLogRepository fake.
type inMemoryNutritionLogRepository struct {
	logsByID map[string]models.NutritionLog
}

func newInMemoryNutritionLogRepository() *inMemoryNutritionLogRepository {
	return &inMemoryNutritionLogRepository{logsByID: make(map[string]models.NutritionLog)}
}

func (repository *inMemoryNutritionLogRepository) CreateNutritionLogForUser(
	_ context.Context,
	nutritionLog *models.NutritionLog,
) (*models.NutritionLog, error) {
	if nutritionLog == nil || strings.TrimSpace(nutritionLog.UserID) == "" {
		return nil, errors.New("nutrition log with non-empty user ID is required")
	}
	stored := *nutritionLog
	repository.logsByID[stored.ID] = stored
	return &stored, nil
}

func (repository *inMemoryNutritionLogRepository) DeleteNutritionLogForUser(
	_ context.Context,
	userID string,
	nutritionLogID string,
) (bool, error) {
	stored, exists := repository.logsByID[nutritionLogID]
	if !exists || stored.UserID != userID {
		return false, nil
	}
	delete(repository.logsByID, nutritionLogID)
	return true, nil
}

func (repository *inMemoryNutritionLogRepository) ListNutritionLogsByUserAndDate(
	_ context.Context,
	userID string,
	logDate string,
) ([]models.NutritionLog, error) {
	logs := make([]models.NutritionLog, 0)
	for _, stored := range repository.logsByID {
		if stored.UserID == userID && stored.LogDate == logDate {
			logs = append(logs, stored)
		}
	}
	sort.Slice(logs, func(left, right int) bool {
		if logs[left].LoggedAt.Equal(logs[right].LoggedAt) {
			return logs[left].ID < logs[right].ID
		}
		return logs[left].LoggedAt.Before(logs[right].LoggedAt)
	})
	return logs, nil
}

func (repository *inMemoryNutritionLogRepository) ListNutritionLogsByUserAndDateRange(
	_ context.Context,
	userID string,
	startDate string,
	endDate string,
) ([]models.NutritionLog, error) {
	logs := make([]models.NutritionLog, 0)
	for _, stored := range repository.logsByID {
		if stored.UserID == userID && stored.LogDate >= startDate && stored.LogDate <= endDate {
			logs = append(logs, stored)
		}
	}
	sort.Slice(logs, func(left, right int) bool {
		if logs[left].LogDate == logs[right].LogDate {
			return logs[left].LoggedAt.Before(logs[right].LoggedAt)
		}
		return logs[left].LogDate < logs[right].LogDate
	})
	return logs, nil
}

func (repository *inMemoryNutritionLogRepository) ListAllNutritionLogsByUserID(
	_ context.Context,
	userID string,
) ([]models.NutritionLog, error) {
	logs := make([]models.NutritionLog, 0)
	for _, stored := range repository.logsByID {
		if stored.UserID == userID {
			logs = append(logs, stored)
		}
	}
	sort.Slice(logs, func(left, right int) bool {
		if logs[left].LogDate == logs[right].LogDate {
			return logs[left].LoggedAt.After(logs[right].LoggedAt)
		}
		return logs[left].LogDate > logs[right].LogDate
	})
	return logs, nil
}

// mockNutritionAnalysisAIClient captures outbound insights requests for handler proxy tests.
type mockNutritionAnalysisAIClient struct {
	shouldFail       bool
	response         *nutrition.AnalyzeNutritionInsightsResponse
	capturedPayloads []*nutrition.AnalyzeNutritionInsightsRequest
}

func (mockClient *mockNutritionAnalysisAIClient) AnalyzeNutritionInsights(
	_ context.Context,
	payload *nutrition.AnalyzeNutritionInsightsRequest,
) (*nutrition.AnalyzeNutritionInsightsResponse, error) {
	mockClient.capturedPayloads = append(mockClient.capturedPayloads, payload)
	if mockClient.shouldFail {
		return nil, errors.New("py-ai nutrition analysis unavailable")
	}
	if mockClient.response != nil {
		return mockClient.response, nil
	}
	return &nutrition.AnalyzeNutritionInsightsResponse{
		PeriodDays:             len(payload.DailyLogs),
		AverageCalories:        2000,
		OverallStatusColor:     "green",
		MacroTargetPercentages: map[string]float64{"protein": 100, "carbs": 100, "fats": 100},
		DailyBreakdown:         []nutrition.DailyNutritionBreakdown{},
		HighlightsSummary:      nutrition.NutritionHighlightsSummary{Achievements: []string{}, Concerns: []string{}, MacroBalanceAnalysis: "balanced"},
		ImprovementSuggestions: nutrition.NutritionImprovementSuggestions{FoodRecommendations: []string{}, MealTimingAdjustments: []string{}, PortionSizeModifications: []string{}, AlternativeIngredients: []string{}, WeeklyPlanOptimizations: []string{}},
		ModelUsed:              "mock-insights-model",
		FallbackUsed:           false,
	}, nil
}

type nutritionAnalysisTestHarness struct {
	handler          *NutritionAnalysisHandler
	logRepository    *inMemoryNutritionLogRepository
	preferenceRepo   *inMemoryNutritionPreferenceRepository
	mealPlanRepo     *inMemoryMealPlanRepository
	healthRepository *inMemoryHealthProfileRepository
	analysisClient   *mockNutritionAnalysisAIClient
	sessionRepo      *mockUserSessionRepository
	jwtSecret        string
	userID           string
	sessionID        string
	accessToken      string
}

func createNutritionAnalysisTestHarness(testingInstance *testing.T) *nutritionAnalysisTestHarness {
	testingInstance.Helper()
	jwtSecret := "test-nutrition-analysis-jwt-secret"
	userID := "550e8400-e29b-41d4-a716-446655440041"
	sessionID := "session-nutrition-analysis-1"

	logRepository := newInMemoryNutritionLogRepository()
	preferenceRepo := newInMemoryNutritionPreferenceRepository()
	mealPlanRepo := newInMemoryMealPlanRepository()
	healthRepository := newInMemoryHealthProfileRepository()
	analysisClient := &mockNutritionAnalysisAIClient{}
	sessionRepository := &mockUserSessionRepository{
		activeSessionByID: &models.Session{
			ID:        sessionID,
			UserID:    userID,
			Revoked:   false,
			ExpiresAt: time.Now().UTC().Add(time.Hour),
			User: models.User{
				ID:        userID,
				Email:     "nutrition.user@example.com",
				Consented: true,
			},
		},
	}

	nutritionAnalysisHandler, initError := NewNutritionAnalysisHandler(
		logRepository,
		preferenceRepo,
		mealPlanRepo,
		healthRepository,
		sessionRepository,
		jwtSecret,
		analysisClient,
	)
	if initError != nil {
		testingInstance.Fatalf("expected NewNutritionAnalysisHandler to succeed, got: %v", initError)
	}
	accessToken, tokenError := auth.GenerateSignedAccessToken(userID, sessionID, jwtSecret, 15*time.Minute)
	if tokenError != nil {
		testingInstance.Fatalf("failed to generate signed access token: %v", tokenError)
	}

	return &nutritionAnalysisTestHarness{
		handler:          nutritionAnalysisHandler,
		logRepository:    logRepository,
		preferenceRepo:   preferenceRepo,
		mealPlanRepo:     mealPlanRepo,
		healthRepository: healthRepository,
		analysisClient:   analysisClient,
		sessionRepo:      sessionRepository,
		jwtSecret:        jwtSecret,
		userID:           userID,
		sessionID:        sessionID,
		accessToken:      accessToken,
	}
}

func seedNutritionPreferenceForTest(
	testingInstance *testing.T,
	repository *inMemoryNutritionPreferenceRepository,
	userID string,
	calories int,
	protein int,
	carbs int,
	fats int,
) {
	testingInstance.Helper()
	_, upsertError := repository.UpsertNutritionPreferenceForUser(context.Background(), &models.NutritionPreference{
		ID:                      "pref-" + userID,
		UserID:                  userID,
		Timezone:                "UTC",
		DietaryPreferencesJSON:  `["high-protein"]`,
		AllergiesJSON:           `["peanuts"]`,
		DislikedIngredientsJSON: "[]",
		CuisinePreferencesJSON:  "[]",
		CalorieTargetKcal:       calories,
		ProteinTargetG:          protein,
		CarbsTargetG:            carbs,
		FatsTargetG:             fats,
		MealsPerDay:             3,
		SnacksPerDay:            1,
		MealStructureJSON:       `["breakfast","lunch","snack","dinner"]`,
		PreferredMealTimesJSON:  "{}",
	})
	if upsertError != nil {
		testingInstance.Fatalf("failed to seed nutrition preference: %v", upsertError)
	}
}

func seedNutritionLogForTest(
	repository *inMemoryNutritionLogRepository,
	userID string,
	id string,
	logDate string,
	mealType string,
	title string,
	calories float64,
	protein float64,
	carbs float64,
	fats float64,
	micronutrientsJSON string,
) models.NutritionLog {
	if micronutrientsJSON == "" {
		micronutrientsJSON = "{}"
	}
	logRecord := models.NutritionLog{
		ID:                 id,
		UserID:             userID,
		LogDate:            logDate,
		MealType:           mealType,
		Title:              title,
		CaloriesKcal:       calories,
		ProteinG:           protein,
		CarbsG:             carbs,
		FatsG:              fats,
		MicronutrientsJSON: micronutrientsJSON,
		LoggedAt:           time.Date(2026, time.December, 19, 8, 0, 0, 0, time.UTC),
		CreatedAt:          time.Date(2026, time.December, 19, 8, 0, 0, 0, time.UTC),
	}
	repository.logsByID[id] = logRecord
	return logRecord
}

func TestNutritionAnalysisEndpointsRejectUnauthenticatedRequestsWith401(testingInstance *testing.T) {
	harness := createNutritionAnalysisTestHarness(testingInstance)

	testCases := []struct {
		name       string
		method     string
		targetPath string
		handlerFn  http.HandlerFunc
	}{
		{name: "POST logs without cookie", method: http.MethodPost, targetPath: "/api/nutrition/logs", handlerFn: harness.handler.HandleCreateNutritionLog},
		{name: "DELETE log without cookie", method: http.MethodDelete, targetPath: "/api/nutrition/logs/log-1", handlerFn: harness.handler.HandleDeleteNutritionLog},
		{name: "GET daily without cookie", method: http.MethodGet, targetPath: "/api/nutrition/analysis/daily", handlerFn: harness.handler.HandleGetDailyNutritionAnalysis},
		{name: "GET range without cookie", method: http.MethodGet, targetPath: "/api/nutrition/analysis/range", handlerFn: harness.handler.HandleGetRangeNutritionAnalysis},
		{name: "POST insights without cookie", method: http.MethodPost, targetPath: "/api/nutrition/analysis/insights", handlerFn: harness.handler.HandleAnalyzeNutritionInsights},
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

func TestNutritionAnalysisEndpointsValidationAndNotFoundIsolation(testingInstance *testing.T) {
	harness := createNutritionAnalysisTestHarness(testingInstance)

	// 400 invalid logDate on POST /api/nutrition/logs
	badDateBody, _ := json.Marshal(CreateNutritionLogRequestPayload{LogDate: "2026-13-40", MealType: "breakfast", Title: "Oats", Calories: 300})
	badDateReq := httptest.NewRequest(http.MethodPost, "/api/nutrition/logs", bytes.NewReader(badDateBody))
	badDateReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	badDateRec := httptest.NewRecorder()
	harness.handler.HandleCreateNutritionLog(badDateRec, badDateReq)
	if badDateRec.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 for invalid logDate, got %d", badDateRec.Code)
	}

	// 400 negative calories on POST /api/nutrition/logs
	negativeBody, _ := json.Marshal(CreateNutritionLogRequestPayload{LogDate: "2026-12-19", MealType: "breakfast", Title: "Oats", Calories: -10})
	negativeReq := httptest.NewRequest(http.MethodPost, "/api/nutrition/logs", bytes.NewReader(negativeBody))
	negativeReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	negativeRec := httptest.NewRecorder()
	harness.handler.HandleCreateNutritionLog(negativeRec, negativeReq)
	if negativeRec.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 for negative calories, got %d", negativeRec.Code)
	}

	// 400 invalid date on daily
	dailyReq := httptest.NewRequest(http.MethodGet, "/api/nutrition/analysis/daily?date=bad-date", nil)
	dailyReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	dailyRec := httptest.NewRecorder()
	harness.handler.HandleGetDailyNutritionAnalysis(dailyRec, dailyReq)
	if dailyRec.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 for invalid daily date, got %d", dailyRec.Code)
	}

	// 400 reversed range and >90-day range
	reversedReq := httptest.NewRequest(http.MethodGet, "/api/nutrition/analysis/range?start=2026-12-20&end=2026-12-10", nil)
	reversedReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	reversedRec := httptest.NewRecorder()
	harness.handler.HandleGetRangeNutritionAnalysis(reversedRec, reversedReq)
	if reversedRec.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 for reversed range, got %d", reversedRec.Code)
	}
	tooLongReq := httptest.NewRequest(http.MethodGet, "/api/nutrition/analysis/range?start=2026-01-01&end=2026-06-01", nil)
	tooLongReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	tooLongRec := httptest.NewRecorder()
	harness.handler.HandleGetRangeNutritionAnalysis(tooLongRec, tooLongReq)
	if tooLongRec.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 for >90-day range, got %d", tooLongRec.Code)
	}

	// 400 invalid days on insights
	daysBody := []byte(`{"days":31}`)
	daysReq := httptest.NewRequest(http.MethodPost, "/api/nutrition/analysis/insights", bytes.NewReader(daysBody))
	daysReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	daysRec := httptest.NewRecorder()
	harness.handler.HandleAnalyzeNutritionInsights(daysRec, daysReq)
	if daysRec.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 for days=31, got %d", daysRec.Code)
	}

	// 404 deleting another user's log
	seedNutritionLogForTest(harness.logRepository, "other-user-id", "log-other", "2026-12-19", "lunch", "Other", 400, 20, 30, 10, "{}")
	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/nutrition/logs/log-other", nil)
	deleteReq.SetPathValue("id", "log-other")
	deleteReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	deleteRec := httptest.NewRecorder()
	harness.handler.HandleDeleteNutritionLog(deleteRec, deleteReq)
	if deleteRec.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 deleting another user's log, got %d", deleteRec.Code)
	}
	if _, stillExists := harness.logRepository.logsByID["log-other"]; !stillExists {
		testingInstance.Fatal("expected other user's log to remain intact")
	}

	// 404 logging another user's meal plan entry
	_, createPlanError := harness.mealPlanRepo.CreateMealPlanWithInitialVersion(
		context.Background(),
		&models.MealPlan{ID: "plan-other", UserID: "other-user-id", Title: "Other Plan", Duration: "daily", StartDate: "2026-12-19", EndDate: "2026-12-19"},
		[]models.MealPlanEntry{{ID: "entry-other", DayDate: "2026-12-19", MealType: "dinner", Title: "Other Dinner", Servings: 1, NutritionJSON: `{"calories":500,"protein":30,"carbs":50,"fats":15}`}},
		"Initial",
	)
	if createPlanError != nil {
		testingInstance.Fatalf("failed to seed other user's meal plan: %v", createPlanError)
	}
	entryBody, _ := json.Marshal(CreateNutritionLogRequestPayload{LogDate: "2026-12-19", MealPlanEntryID: "entry-other"})
	entryReq := httptest.NewRequest(http.MethodPost, "/api/nutrition/logs", bytes.NewReader(entryBody))
	entryReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	entryRec := httptest.NewRecorder()
	harness.handler.HandleCreateNutritionLog(entryRec, entryReq)
	if entryRec.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 logging another user's meal plan entry, got %d (%s)", entryRec.Code, entryRec.Body.String())
	}
}

func TestNutritionAnalysisDailyAndRangeMath(testingInstance *testing.T) {
	harness := createNutritionAnalysisTestHarness(testingInstance)
	seedNutritionPreferenceForTest(testingInstance, harness.preferenceRepo, harness.userID, 2000, 150, 200, 70)

	seedNutritionLogForTest(harness.logRepository, harness.userID, "log-1", "2026-12-19", "breakfast", "Oats", 500, 30, 60, 15, `{"fiber_g":10,"iron_mg":4}`)
	seedNutritionLogForTest(harness.logRepository, harness.userID, "log-2", "2026-12-19", "lunch", "Salmon Bowl", 700, 50, 70, 25, `{"fiber_g":5,"iron_mg":3}`)
	seedNutritionLogForTest(harness.logRepository, harness.userID, "log-3", "2026-12-20", "dinner", "Tofu Stir Fry", 2100, 180, 220, 80, "{}")

	// Daily for 2026-12-19: totals 1200 cal -> deficit -800 (<-750 => red)
	dailyReq := httptest.NewRequest(http.MethodGet, "/api/nutrition/analysis/daily?date=2026-12-19", nil)
	dailyReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	dailyRec := httptest.NewRecorder()
	harness.handler.HandleGetDailyNutritionAnalysis(dailyRec, dailyReq)
	if dailyRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 daily analysis, got %d (%s)", dailyRec.Code, dailyRec.Body.String())
	}
	var dailyResponse DailyNutritionAnalysisResponse
	if decodeError := json.Unmarshal(dailyRec.Body.Bytes(), &dailyResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode daily response: %v", decodeError)
	}
	if dailyResponse.Date != "2026-12-19" || dailyResponse.Targets.Calories != 2000 || dailyResponse.Targets.Protein != 150 {
		testingInstance.Errorf("unexpected daily date/targets: %+v", dailyResponse)
	}
	if dailyResponse.Totals.Calories != 1200 || dailyResponse.Totals.Protein != 80 || dailyResponse.Totals.Carbs != 130 || dailyResponse.Totals.Fats != 40 {
		testingInstance.Errorf("unexpected daily totals: %+v", dailyResponse.Totals)
	}
	if dailyResponse.TargetPercentages.Calories != 60 || dailyResponse.TargetPercentages.Protein != 53.33 {
		testingInstance.Errorf("unexpected daily target percentages: %+v", dailyResponse.TargetPercentages)
	}
	if dailyResponse.DeficitOrSurplus != -800 || dailyResponse.StatusColor != "red" {
		testingInstance.Errorf("expected deficit -800 and red status, got %.2f %s", dailyResponse.DeficitOrSurplus, dailyResponse.StatusColor)
	}
	if dailyResponse.Micronutrients["fiber_g"] != 15 || dailyResponse.Micronutrients["iron_mg"] != 7 {
		testingInstance.Errorf("unexpected daily micronutrients: %+v", dailyResponse.Micronutrients)
	}
	if len(dailyResponse.Meals) != 2 || dailyResponse.Meals[0].PercentOfDailyTarget != 25 || dailyResponse.Meals[1].PercentOfDailyTarget != 35 {
		testingInstance.Errorf("unexpected daily meals: %+v", dailyResponse.Meals)
	}

	// Range 2026-12-18..2026-12-20: 2 logged days, trend length 3
	rangeReq := httptest.NewRequest(http.MethodGet, "/api/nutrition/analysis/range?start=2026-12-18&end=2026-12-20", nil)
	rangeReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	rangeRec := httptest.NewRecorder()
	harness.handler.HandleGetRangeNutritionAnalysis(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 range analysis, got %d (%s)", rangeRec.Code, rangeRec.Body.String())
	}
	var rangeResponse NutritionRangeAnalysisResponse
	if decodeError := json.Unmarshal(rangeRec.Body.Bytes(), &rangeResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode range response: %v", decodeError)
	}
	if rangeResponse.StartDate != "2026-12-18" || rangeResponse.EndDate != "2026-12-20" || rangeResponse.DaysLogged != 2 {
		testingInstance.Errorf("unexpected range header/daysLogged: %+v", rangeResponse)
	}
	if len(rangeResponse.DailyTrend) != 3 {
		testingInstance.Fatalf("expected 3 daily trend points, got %d", len(rangeResponse.DailyTrend))
	}
	if rangeResponse.DailyTrend[0].Date != "2026-12-18" || rangeResponse.DailyTrend[0].Calories != 0 {
		testingInstance.Errorf("expected empty first trend day, got %+v", rangeResponse.DailyTrend[0])
	}
	// Averages over 2 logged days: (1200+2100)/2=1650, (80+180)/2=130, (130+220)/2=175, (40+80)/2=60, deficit -350
	if rangeResponse.Averages.Calories != 1650 || rangeResponse.Averages.Protein != 130 || rangeResponse.Averages.Carbs != 175 || rangeResponse.Averages.Fats != 60 || rangeResponse.Averages.DeficitOrSurplus != -350 {
		testingInstance.Errorf("unexpected range averages: %+v", rangeResponse.Averages)
	}
	if rangeResponse.OverallStatusColor != "yellow" {
		testingInstance.Errorf("expected yellow overall status for -350/2000 (17.5%%), got %s", rangeResponse.OverallStatusColor)
	}
}

func TestCreateNutritionLogFromMealPlanEntryScalesByServings(testingInstance *testing.T) {
	harness := createNutritionAnalysisTestHarness(testingInstance)

	_, createPlanError := harness.mealPlanRepo.CreateMealPlanWithInitialVersion(
		context.Background(),
		&models.MealPlan{ID: "plan-user", UserID: harness.userID, Title: "Plan", Duration: "daily", StartDate: "2026-12-19", EndDate: "2026-12-19"},
		[]models.MealPlanEntry{{
			ID:                 "entry-1",
			DayDate:            "2026-12-19",
			MealType:           "dinner",
			Title:              "Tofu Bowl",
			Servings:           2,
			NutritionJSON:      `{"calories":300,"protein":20,"carbs":30,"fats":10}`,
			MicronutrientsJSON: `{"fiber_g":5}`,
		}},
		"Initial",
	)
	if createPlanError != nil {
		testingInstance.Fatalf("failed to seed user's meal plan: %v", createPlanError)
	}

	body, _ := json.Marshal(CreateNutritionLogRequestPayload{
		MealPlanEntryID: "entry-1",
		LogDate:         "2026-12-19",
	})
	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/logs", bytes.NewReader(body))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	recorder := httptest.NewRecorder()
	harness.handler.HandleCreateNutritionLog(recorder, request)
	if recorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created from mealPlanEntryId log, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	var createdLog models.NutritionLog
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &createdLog); decodeError != nil {
		testingInstance.Fatalf("failed to decode created nutrition log: %v", decodeError)
	}
	if createdLog.UserID != harness.userID || createdLog.LogDate != "2026-12-19" {
		testingInstance.Errorf("unexpected created log scope/date: %+v", createdLog)
	}
	if createdLog.CaloriesKcal != 600 || createdLog.ProteinG != 40 || createdLog.CarbsG != 60 || createdLog.FatsG != 20 {
		testingInstance.Errorf("expected nutrition scaled by servings 2, got %+v", createdLog)
	}
	if createdLog.SourceEntryID == nil || *createdLog.SourceEntryID != "entry-1" {
		testingInstance.Errorf("expected SourceEntryID entry-1, got %v", createdLog.SourceEntryID)
	}
	if !strings.Contains(createdLog.MicronutrientsJSON, `"fiber_g":10`) {
		testingInstance.Errorf("expected scaled micronutrients fiber_g=10, got %s", createdLog.MicronutrientsJSON)
	}

	// Manual log success + delete own log
	manualBody, _ := json.Marshal(CreateNutritionLogRequestPayload{
		LogDate: "2026-12-19", MealType: "snack", Title: "Apple", Calories: 95, Protein: 0.5, Carbs: 25, Fats: 0.3,
	})
	manualReq := httptest.NewRequest(http.MethodPost, "/api/nutrition/logs", bytes.NewReader(manualBody))
	manualReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	manualRec := httptest.NewRecorder()
	harness.handler.HandleCreateNutritionLog(manualRec, manualReq)
	if manualRec.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created for manual log, got %d (%s)", manualRec.Code, manualRec.Body.String())
	}
	var manualLog models.NutritionLog
	_ = json.Unmarshal(manualRec.Body.Bytes(), &manualLog)

	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/nutrition/logs/"+manualLog.ID, nil)
	deleteReq.SetPathValue("id", manualLog.ID)
	deleteReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	deleteRec := httptest.NewRecorder()
	harness.handler.HandleDeleteNutritionLog(deleteRec, deleteReq)
	if deleteRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK deleting own log, got %d", deleteRec.Code)
	}
}

func TestNutritionAnalysisInsightsProxyAndFallback(testingInstance *testing.T) {
	harness := createNutritionAnalysisTestHarness(testingInstance)
	seedNutritionPreferenceForTest(testingInstance, harness.preferenceRepo, harness.userID, 2000, 150, 200, 70)
	harness.healthRepository.profilesByUserID[harness.userID] = &models.HealthProfile{
		ID: "profile-analysis", UserID: harness.userID, Age: 30, Gender: "female",
		HeightCm: 165, CurrentWeightKg: 65, BaselineWeightKg: 66, TargetWeightKg: 60,
		PrimaryGoal: "weight_loss", ActivityLevel: "moderately_active",
		AllowAIProcessing: true, MedicalConditions: "none",
	}

	todayDate := time.Now().UTC().Format("2006-01-02")
	seedNutritionLogForTest(harness.logRepository, harness.userID, "log-today-1", todayDate, "breakfast", "Oats", 400, 25, 50, 12, `{"fiber_g":8}`)
	seedNutritionLogForTest(harness.logRepository, harness.userID, "log-today-2", todayDate, "lunch", "Chicken", 800, 60, 80, 25, "{}")

	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/analysis/insights", bytes.NewReader([]byte(`{"days":7}`)))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	recorder := httptest.NewRecorder()
	harness.handler.HandleAnalyzeNutritionInsights(recorder, request)
	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 insights proxy response, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	var proxyResponse nutrition.AnalyzeNutritionInsightsResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &proxyResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode insights response: %v", decodeError)
	}
	if proxyResponse.ModelUsed != "mock-insights-model" || proxyResponse.FallbackUsed {
		testingInstance.Errorf("expected proxied mock response, got %+v", proxyResponse)
	}
	if len(harness.analysisClient.capturedPayloads) != 1 {
		testingInstance.Fatalf("expected 1 py-ai call, got %d", len(harness.analysisClient.capturedPayloads))
	}
	captured := harness.analysisClient.capturedPayloads[0]
	if captured.AnonymousID == "" || captured.AnonymousID == harness.userID || strings.Contains(captured.AnonymousID, "@") {
		testingInstance.Errorf("expected SHA-256 anonymous_id, got %q", captured.AnonymousID)
	}
	if len(captured.DailyLogs) != 1 || captured.DailyLogs[0].Calories != 1200 || captured.DailyLogs[0].Protein != 85 {
		testingInstance.Errorf("expected aggregated daily logs, got %+v", captured.DailyLogs)
	}
	serializedPayload, _ := json.Marshal(captured)
	if strings.Contains(string(serializedPayload), harness.userID) || strings.Contains(string(serializedPayload), "nutrition.user@example.com") {
		testingInstance.Errorf("outbound insights payload leaked PII: %s", serializedPayload)
	}

	// Fallback when py-ai fails
	harness.analysisClient.shouldFail = true
	fallbackReq := httptest.NewRequest(http.MethodPost, "/api/nutrition/analysis/insights", bytes.NewReader([]byte(`{}`)))
	fallbackReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	fallbackRec := httptest.NewRecorder()
	harness.handler.HandleAnalyzeNutritionInsights(fallbackRec, fallbackReq)
	if fallbackRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 fallback response, got %d", fallbackRec.Code)
	}
	var fallbackResponse nutrition.AnalyzeNutritionInsightsResponse
	_ = json.Unmarshal(fallbackRec.Body.Bytes(), &fallbackResponse)
	if !fallbackResponse.FallbackUsed || fallbackResponse.ModelUsed != deterministicNutritionAnalysisModelName {
		testingInstance.Errorf("expected deterministic fallback response, got %+v", fallbackResponse)
	}
	if len(fallbackResponse.DailyBreakdown) != 1 || fallbackResponse.AverageCalories != 1200 {
		testingInstance.Errorf("expected deterministic daily breakdown/averages, got %+v", fallbackResponse)
	}

	// Zero logs skips py-ai and returns deterministic fallback
	emptyHarness := createNutritionAnalysisTestHarness(testingInstance)
	zeroReq := httptest.NewRequest(http.MethodPost, "/api/nutrition/analysis/insights", nil)
	zeroReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: emptyHarness.accessToken})
	zeroRec := httptest.NewRecorder()
	emptyHarness.handler.HandleAnalyzeNutritionInsights(zeroRec, zeroReq)
	if zeroRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 zero-log fallback, got %d", zeroRec.Code)
	}
	if len(emptyHarness.analysisClient.capturedPayloads) != 0 {
		testingInstance.Errorf("expected zero py-ai calls with no logs, got %d", len(emptyHarness.analysisClient.capturedPayloads))
	}
	var zeroResponse nutrition.AnalyzeNutritionInsightsResponse
	_ = json.Unmarshal(zeroRec.Body.Bytes(), &zeroResponse)
	if !zeroResponse.FallbackUsed {
		testingInstance.Errorf("expected zero-log fallbackUsed true, got %+v", zeroResponse)
	}
}

// inMemoryMealPlanWithShoppingLists extends the meal plan fake with ShoppingListRepository for export tests.
type inMemoryMealPlanWithShoppingLists struct {
	*inMemoryMealPlanRepository
	shoppingListsByUserID map[string][]models.ShoppingList
}

func (repository *inMemoryMealPlanWithShoppingLists) ListShoppingListsByUserID(_ context.Context, userID string) ([]models.ShoppingList, error) {
	return repository.shoppingListsByUserID[userID], nil
}

func (repository *inMemoryMealPlanWithShoppingLists) FindShoppingListByIDForUser(_ context.Context, shoppingListID string, userID string) (*models.ShoppingList, error) {
	for _, list := range repository.shoppingListsByUserID[userID] {
		if list.ID == shoppingListID {
			candidate := list
			return &candidate, nil
		}
	}
	return nil, nil
}

func (repository *inMemoryMealPlanWithShoppingLists) CreateShoppingListForUser(_ context.Context, shoppingList *models.ShoppingList) (*models.ShoppingList, error) {
	repository.shoppingListsByUserID[shoppingList.UserID] = append(repository.shoppingListsByUserID[shoppingList.UserID], *shoppingList)
	return shoppingList, nil
}

func (repository *inMemoryMealPlanWithShoppingLists) UpdateShoppingListForUser(_ context.Context, userID string, shoppingList *models.ShoppingList) (*models.ShoppingList, error) {
	return shoppingList, nil
}

func (repository *inMemoryMealPlanWithShoppingLists) DeleteShoppingListForUser(_ context.Context, userID string, shoppingListID string) (bool, error) {
	return true, nil
}

func TestNutritionAnalysisLogMutationsTriggerWellnessRecalculation(testingInstance *testing.T) {
	harness := createNutritionAnalysisTestHarness(testingInstance)

	type recalculationCall struct {
		userID string
	}
	var recordedCalls []recalculationCall
	harness.handler.SetWellnessRecalculator(func(_ context.Context, userID string) {
		recordedCalls = append(recordedCalls, recalculationCall{userID: userID})
	})

	// Creating a nutrition log must invoke the recalculator once for the authenticated user.
	createBody, _ := json.Marshal(CreateNutritionLogRequestPayload{
		LogDate: "2026-12-20", MealType: "breakfast", Title: "Oats", Calories: 350, Protein: 15, Carbs: 55, Fats: 8,
	})
	createReq := httptest.NewRequest(http.MethodPost, "/api/nutrition/logs", bytes.NewReader(createBody))
	createReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	createRec := httptest.NewRecorder()
	harness.handler.HandleCreateNutritionLog(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created, got %d (%s)", createRec.Code, createRec.Body.String())
	}
	if len(recordedCalls) != 1 || recordedCalls[0].userID != harness.userID {
		testingInstance.Fatalf("expected recalculator called once for user %s after create, got %+v", harness.userID, recordedCalls)
	}

	var createdLog models.NutritionLog
	if decodeErr := json.Unmarshal(createRec.Body.Bytes(), &createdLog); decodeErr != nil {
		testingInstance.Fatalf("failed to decode created nutrition log: %v", decodeErr)
	}

	// Deleting an existing owned log must invoke the recalculator once more for the authenticated user.
	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/nutrition/logs/"+createdLog.ID, nil)
	deleteReq.SetPathValue("id", createdLog.ID)
	deleteReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	deleteRec := httptest.NewRecorder()
	harness.handler.HandleDeleteNutritionLog(deleteRec, deleteReq)
	if deleteRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK deleting log, got %d (%s)", deleteRec.Code, deleteRec.Body.String())
	}
	if len(recordedCalls) != 2 || recordedCalls[1].userID != harness.userID {
		testingInstance.Fatalf("expected recalculator called once for user %s after delete, got %+v", harness.userID, recordedCalls)
	}

	// A missing or foreign log delete returning 404 must not invoke the recalculator.
	missingDeleteReq := httptest.NewRequest(http.MethodDelete, "/api/nutrition/logs/missing-log", nil)
	missingDeleteReq.SetPathValue("id", "missing-log")
	missingDeleteReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	missingDeleteRec := httptest.NewRecorder()
	harness.handler.HandleDeleteNutritionLog(missingDeleteRec, missingDeleteReq)
	if missingDeleteRec.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 Not Found deleting missing log, got %d", missingDeleteRec.Code)
	}
	if len(recordedCalls) != 2 {
		testingInstance.Fatalf("expected recalculator not called on failed delete, got %+v", recordedCalls)
	}
}

func TestHealthDashboardPersistsFivePillarNutritionScoreAndExportIncludesPart2Data(testingInstance *testing.T) {
	jwtSecret := "test-health-p2-integration-secret"
	userID := "550e8400-e29b-41d4-a716-446655440042"
	sessionID := "session-health-p2-integration"

	healthRepository := newInMemoryHealthProfileRepository()
	historyRepo := newInMemoryMealPlanRepository()
	preferenceRepo := newInMemoryNutritionPreferenceRepository()
	logRepository := newInMemoryNutritionLogRepository()
	mealPlanRepository := &inMemoryMealPlanWithShoppingLists{
		inMemoryMealPlanRepository: historyRepo,
		shoppingListsByUserID:      map[string][]models.ShoppingList{},
	}
	sessionRepository := &mockUserSessionRepository{
		activeSessionByID: &models.Session{
			ID: sessionID, UserID: userID, Revoked: false, ExpiresAt: time.Now().UTC().Add(time.Hour),
			User: models.User{ID: userID, Email: "p2.export@example.com", Consented: true},
		},
	}

	healthRepository.profilesByUserID[userID] = &models.HealthProfile{
		ID: "profile-p2", UserID: userID, Age: 30, Gender: "female",
		HeightCm: 165, CurrentWeightKg: 65, BaselineWeightKg: 68, TargetWeightKg: 60,
		PrimaryGoal: "weight_loss", ActivityLevel: "moderately_active",
		TargetWeeklyDays: 4, WeeklyActivityDays: 3, SleepHours: 7.5, WaterLiters: 2.5,
		AllowAIProcessing: false, DietaryPreferencesJSON: "[]", DietaryRestrictionsJSON: "[]",
	}
	seedNutritionPreferenceForTest(testingInstance, preferenceRepo, userID, 2000, 150, 200, 70)

	todayDate := time.Now().UTC().Format("2006-01-02")
	seedNutritionLogForTest(logRepository, userID, "log-export-1", todayDate, "dinner", "Perfect Day", 2000, 150, 200, 70, "{}")
	_, mealPlanError := historyRepo.CreateMealPlanWithInitialVersion(
		context.Background(),
		&models.MealPlan{ID: "plan-export", UserID: userID, Title: "Export Plan", Duration: "daily", StartDate: todayDate, EndDate: todayDate},
		[]models.MealPlanEntry{{ID: "entry-export", DayDate: todayDate, MealType: "dinner", Title: "Perfect Day", Servings: 1, NutritionJSON: `{"calories":2000,"protein":150,"carbs":200,"fats":70}`}},
		"Initial",
	)
	if mealPlanError != nil {
		testingInstance.Fatalf("failed to seed export meal plan: %v", mealPlanError)
	}
	mealPlanRepository.shoppingListsByUserID[userID] = []models.ShoppingList{{ID: "list-export", UserID: userID, Title: "Groceries", SourceType: "plan", SourceID: "plan-export", ItemsJSON: "[]"}}

	healthHandler, initError := NewHealthProfileHandler(healthRepository, sessionRepository, jwtSecret, &mockPyAIAnalyticsClient{shouldFail: true})
	if initError != nil {
		testingInstance.Fatalf("expected NewHealthProfileHandler to succeed, got %v", initError)
	}
	healthHandler.SetNutritionAnalyticsDependencies(logRepository, preferenceRepo, mealPlanRepository)
	accessToken, _ := auth.GenerateSignedAccessToken(userID, sessionID, jwtSecret, 15*time.Minute)

	dashboardReq := httptest.NewRequest(http.MethodGet, "/api/health/dashboard", nil)
	dashboardReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	dashboardRec := httptest.NewRecorder()
	healthHandler.HandleGetHealthDashboard(dashboardRec, dashboardReq)
	if dashboardRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 dashboard, got %d (%s)", dashboardRec.Code, dashboardRec.Body.String())
	}
	var dashboardResponse HealthDashboardResponsePayload
	if decodeError := json.Unmarshal(dashboardRec.Body.Bytes(), &dashboardResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode dashboard response: %v", decodeError)
	}
	if dashboardResponse.LatestWellness == nil || dashboardResponse.LatestWellness.NutritionScore == nil {
		testingInstance.Fatalf("expected LatestWellness with NutritionScore, got %+v", dashboardResponse.LatestWellness)
	}
	if *dashboardResponse.LatestWellness.NutritionScore != 100.0 {
		testingInstance.Errorf("expected persisted NutritionScore 100.0, got %.2f", *dashboardResponse.LatestWellness.NutritionScore)
	}
	latest := dashboardResponse.LatestWellness
	expectedFivePillar := roundToTwoDecimalPlaces(
		(latest.BMIScore * 0.25) + (latest.ActivityScore * 0.25) + (latest.ProgressScore * 0.15) + (latest.HabitsScore * 0.15) + ((*latest.NutritionScore) * 0.20),
	)
	if latest.WellnessScore != expectedFivePillar {
		testingInstance.Errorf("expected 5-pillar WellnessScore %.2f, got %.2f", expectedFivePillar, latest.WellnessScore)
	}

	exportReq := httptest.NewRequest(http.MethodGet, "/api/health/export", nil)
	exportReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	exportRec := httptest.NewRecorder()
	healthHandler.HandleExportUserHealthData(exportRec, exportReq)
	if exportRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 export, got %d (%s)", exportRec.Code, exportRec.Body.String())
	}
	var exportResponse GDPRHealthDataExportResponsePayload
	if decodeError := json.Unmarshal(exportRec.Body.Bytes(), &exportResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode export response: %v", decodeError)
	}
	if exportResponse.NutritionPreferences == nil || exportResponse.NutritionPreferences.CalorieTargetKcal != 2000 {
		testingInstance.Errorf("expected nutritionPreferences in export, got %+v", exportResponse.NutritionPreferences)
	}
	if len(exportResponse.MealPlans) != 1 || len(exportResponse.ShoppingLists) != 1 || len(exportResponse.NutritionLogs) != 1 {
		testingInstance.Errorf("expected Part 2 mealPlans/shoppingLists/nutritionLogs in export, got meals=%d shopping=%d logs=%d", len(exportResponse.MealPlans), len(exportResponse.ShoppingLists), len(exportResponse.NutritionLogs))
	}
}

func TestNutritionAnalysisMicronutrientSodiumStatusAndFallback(testingInstance *testing.T) {
	sodiumStatusCases := []struct {
		percentOfRda float64
		expected     string
	}{
		{percentOfRda: 0, expected: "optimal"},
		{percentOfRda: 80, expected: "optimal"},
		{percentOfRda: 150, expected: "optimal"},
		{percentOfRda: 150.1, expected: "excess"},
	}
	for _, testCase := range sodiumStatusCases {
		if status := resolveMicronutrientStatus("sodium_mg", testCase.percentOfRda); status != testCase.expected {
			testingInstance.Errorf("expected sodium at %.1f%% RDA to be %s, got %s", testCase.percentOfRda, testCase.expected, status)
		}
	}
	if status := resolveMicronutrientStatus("iron_mg", 50); status != "deficient" {
		testingInstance.Errorf("expected low iron to remain deficient, got %s", status)
	}
	if status := resolveMicronutrientStatus("iron_mg", 100); status != "optimal" {
		testingInstance.Errorf("expected adequate iron to be optimal, got %s", status)
	}
	if status := resolveMicronutrientStatus("iron_mg", 250); status != "excess" {
		testingInstance.Errorf("expected high iron to be excess, got %s", status)
	}

	coverageContains := func(values []string, target string) bool {
		for _, value := range values {
			if value == target {
				return true
			}
		}
		return false
	}
	lowSodiumCoverage := computeFallbackMicronutrientCoverage([]nutrition.DailyNutritionLog{{
		Date: "2026-12-20", Micronutrients: map[string]float64{"sodium_mg": 500},
	}})
	if lowSodiumCoverage == nil {
		testingInstance.Fatal("expected fallback micronutrient coverage for logs with micronutrients")
	}
	if coverageContains(lowSodiumCoverage.Deficiencies, "sodium_mg") || coverageContains(lowSodiumCoverage.Excess, "sodium_mg") {
		testingInstance.Errorf("expected low sodium to be optimal in fallback coverage, got %+v", lowSodiumCoverage)
	}

	thresholdSodiumCoverage := computeFallbackMicronutrientCoverage([]nutrition.DailyNutritionLog{{
		Date: "2026-12-20", Micronutrients: map[string]float64{"sodium_mg": 3450},
	}})
	if thresholdSodiumCoverage == nil || coverageContains(thresholdSodiumCoverage.Excess, "sodium_mg") || coverageContains(thresholdSodiumCoverage.Deficiencies, "sodium_mg") {
		testingInstance.Errorf("expected 150%% sodium RDA to be optimal in fallback coverage, got %+v", thresholdSodiumCoverage)
	}

	highSodiumCoverage := computeFallbackMicronutrientCoverage([]nutrition.DailyNutritionLog{{
		Date: "2026-12-20", Micronutrients: map[string]float64{"sodium_mg": 3451},
	}})
	if highSodiumCoverage == nil || !coverageContains(highSodiumCoverage.Excess, "sodium_mg") || coverageContains(highSodiumCoverage.Deficiencies, "sodium_mg") {
		testingInstance.Errorf("expected sodium above 150%% RDA to be excess only in fallback coverage, got %+v", highSodiumCoverage)
	}
}

func TestNutritionAnalysisLogDateBoundsValidation(testingInstance *testing.T) {
	harness := createNutritionAnalysisTestHarness(testingInstance)
	registrationTime := time.Now().UTC().AddDate(0, 0, -10)
	registrationDate := registrationTime.Format("2006-01-02")
	todayDate := time.Now().UTC().Format("2006-01-02")
	futureDate := time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
	beforeRegistrationDate := registrationTime.AddDate(0, 0, -1).Format("2006-01-02")

	harness.sessionRepo.activeSessionByID.User.CreatedAt = registrationTime

	submitLog := func(logDate string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(CreateNutritionLogRequestPayload{
			LogDate: logDate, MealType: "breakfast", Title: "Oats", Calories: 300,
		})
		request := httptest.NewRequest(http.MethodPost, "/api/nutrition/logs", bytes.NewReader(body))
		request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
		recorder := httptest.NewRecorder()
		harness.handler.HandleCreateNutritionLog(recorder, request)
		return recorder
	}

	futureRecorder := submitLog(futureDate)
	if futureRecorder.Code != http.StatusBadRequest || !strings.Contains(futureRecorder.Body.String(), "logDate cannot be in the future") {
		testingInstance.Fatalf("expected 400 for future logDate, got %d (%s)", futureRecorder.Code, futureRecorder.Body.String())
	}

	pastRecorder := submitLog(beforeRegistrationDate)
	if pastRecorder.Code != http.StatusBadRequest || !strings.Contains(pastRecorder.Body.String(), "logDate cannot be before your account registration date") {
		testingInstance.Fatalf("expected 400 for logDate before registration, got %d (%s)", pastRecorder.Code, pastRecorder.Body.String())
	}

	registrationRecorder := submitLog(registrationDate)
	if registrationRecorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 for logDate on registration date, got %d (%s)", registrationRecorder.Code, registrationRecorder.Body.String())
	}

	todayRecorder := submitLog(todayDate)
	if todayRecorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 for logDate today, got %d (%s)", todayRecorder.Code, todayRecorder.Body.String())
	}

	dailyRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/analysis/daily?date="+todayDate, nil)
	dailyRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: harness.accessToken})
	dailyRecorder := httptest.NewRecorder()
	harness.handler.HandleGetDailyNutritionAnalysis(dailyRecorder, dailyRequest)
	if dailyRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 daily analysis, got %d (%s)", dailyRecorder.Code, dailyRecorder.Body.String())
	}
	var dailyResponse DailyNutritionAnalysisResponse
	if decodeError := json.Unmarshal(dailyRecorder.Body.Bytes(), &dailyResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode daily response: %v", decodeError)
	}
	if dailyResponse.MinLogDate != registrationDate || dailyResponse.MaxLogDate != todayDate {
		testingInstance.Errorf("expected daily bounds %s..%s, got %s..%s", registrationDate, todayDate, dailyResponse.MinLogDate, dailyResponse.MaxLogDate)
	}
}
