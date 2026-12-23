// This file contains unit tests for NutritionPreferenceHandler covering:
// - 401 Unauthorized on missing/invalid/expired sessions for GET, PUT, and POST /suggest-defaults
// - 404 Not Found when the user has not completed their Part 1 HealthProfile yet
// - GET /api/nutrition/preferences zero-duplicate-input pre-fill draft (needsConfirmation: true, [] empty slices)
// - PUT /api/nutrition/preferences 400 validation errors (bad timezone, non-ISO-8601 meal time, invalid custom tag, out-of-range calories/macros)
// - PUT /api/nutrition/preferences accepts custom dietary preference and allergy tags alongside canonical slugs
// - PUT /api/nutrition/preferences user-scoped upsert, ConfirmedFromProfileAt preservation, and enc:v1: BeforeSave/AfterSave/AfterFind roundtrip
// - POST /api/nutrition/preferences/suggest-defaults PII stripping and deterministic Go Mifflin-St Jeor fallback when py-ai is offline
package handlers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nutrysync/go-api/auth"
	"nutrysync/go-api/models"
	"nutrysync/go-api/nutrition"
)

// inMemoryNutritionPreferenceRepository simulates GORM persistence including BeforeSave, AfterSave, and AfterFind encryption hooks.
type inMemoryNutritionPreferenceRepository struct {
	rawPersistedByUserID map[string]models.NutritionPreference
}

func newInMemoryNutritionPreferenceRepository() *inMemoryNutritionPreferenceRepository {
	return &inMemoryNutritionPreferenceRepository{
		rawPersistedByUserID: make(map[string]models.NutritionPreference),
	}
}

func (repository *inMemoryNutritionPreferenceRepository) FindNutritionPreferenceByUserID(
	_ context.Context,
	userID string,
) (*models.NutritionPreference, error) {
	storedRow, exists := repository.rawPersistedByUserID[userID]
	if !exists {
		return nil, nil
	}
	loadedCopy := storedRow
	if hookError := loadedCopy.AfterFind(nil); hookError != nil {
		return nil, hookError
	}
	return &loadedCopy, nil
}

func (repository *inMemoryNutritionPreferenceRepository) UpsertNutritionPreferenceForUser(
	_ context.Context,
	preference *models.NutritionPreference,
) (*models.NutritionPreference, error) {
	if existingRow, exists := repository.rawPersistedByUserID[preference.UserID]; exists && existingRow.ConfirmedFromProfileAt != nil {
		preservedConfirmedAt := existingRow.ConfirmedFromProfileAt.UTC()
		preference.ConfirmedFromProfileAt = &preservedConfirmedAt
	} else if preference.ConfirmedFromProfileAt == nil {
		nowUTC := time.Now().UTC()
		preference.ConfirmedFromProfileAt = &nowUTC
	}

	if beforeSaveError := preference.BeforeSave(nil); beforeSaveError != nil {
		return nil, beforeSaveError
	}

	// Store the encrypted copy as PostgreSQL would hold at rest.
	repository.rawPersistedByUserID[preference.UserID] = *preference

	if afterSaveError := preference.AfterSave(nil); afterSaveError != nil {
		return nil, afterSaveError
	}

	return preference, nil
}

type mockNutritionDefaultsClient struct {
	shouldFail       bool
	capturedPayloads []*nutrition.AnonymizedNutritionDefaultsRequest
	mockResponse     *nutrition.NutritionDefaultsResponse
}

func (mockClient *mockNutritionDefaultsClient) SuggestNutritionDefaults(
	_ context.Context,
	payload *nutrition.AnonymizedNutritionDefaultsRequest,
) (*nutrition.NutritionDefaultsResponse, error) {
	mockClient.capturedPayloads = append(mockClient.capturedPayloads, payload)
	if mockClient.shouldFail {
		return nil, errors.New("py-ai service unreachable")
	}
	if mockClient.mockResponse != nil {
		return mockClient.mockResponse, nil
	}
	return &nutrition.NutritionDefaultsResponse{
		CalorieTarget: 2150,
		MacronutrientTargets: nutrition.MacronutrientTargets{
			Protein: 135,
			Carbs:   240,
			Fats:    72,
		},
		MealsPerDay:   3,
		SnacksPerDay:  1,
		MealStructure: []string{"breakfast", "lunch", "snack", "dinner"},
		PreferredMealTimes: map[string]string{
			"breakfast": "2026-01-01T08:00:00+02:00",
			"lunch":     "2026-01-01T12:30:00+02:00",
			"snack":     "2026-01-01T16:00:00+02:00",
			"dinner":    "2026-01-01T19:00:00+02:00",
		},
		CuisinePreferences: []string{"Mediterranean", "Nordic", "Italian"},
		Rationale:          "Calculated using Mifflin-St Jeor for your activity level and primary goal.",
		FallbackUsed:       false,
	}, nil
}

func createNutritionHandlerTestHarness(
	testingInstance *testing.T,
) (
	*NutritionPreferenceHandler,
	*inMemoryNutritionPreferenceRepository,
	*inMemoryHealthProfileRepository,
	*mockNutritionDefaultsClient,
	string,
	string,
) {
	testingInstance.Helper()

	jwtSecret := "test-nutrition-preferences-jwt-secret"
	userID := "550e8400-e29b-41d4-a716-446655440001"
	sessionID := "session-nutrition-1"

	nutritionRepository := newInMemoryNutritionPreferenceRepository()
	healthRepository := newInMemoryHealthProfileRepository()
	defaultsClient := &mockNutritionDefaultsClient{}
	sessionRepository := &mockUserSessionRepository{
		activeSessionByID: &models.Session{
			ID:        sessionID,
			UserID:    userID,
			Revoked:   false,
			ExpiresAt: time.Now().UTC().Add(time.Hour),
			User: models.User{
				ID:        userID,
				Email:     "private.user@example.com",
				Consented: true,
			},
		},
	}

	handler, initError := NewNutritionPreferenceHandler(
		nutritionRepository,
		healthRepository,
		sessionRepository,
		jwtSecret,
		defaultsClient,
	)
	if initError != nil {
		testingInstance.Fatalf("expected NewNutritionPreferenceHandler to succeed, got: %v", initError)
	}

	accessToken, tokenError := auth.GenerateSignedAccessToken(userID, sessionID, jwtSecret, 15*time.Minute)
	if tokenError != nil {
		testingInstance.Fatalf("failed to generate signed access token: %v", tokenError)
	}

	return handler, nutritionRepository, healthRepository, defaultsClient, userID, accessToken
}

func TestNutritionPreferenceEndpointsRejectUnauthenticatedRequestsWith401(testingInstance *testing.T) {
	handler, _, _, _, _, _ := createNutritionHandlerTestHarness(testingInstance)

	testCases := []struct {
		name       string
		method     string
		targetPath string
		handlerFn  http.HandlerFunc
	}{
		{
			name:       "GET preferences without cookie",
			method:     http.MethodGet,
			targetPath: "/api/nutrition/preferences",
			handlerFn:  handler.HandleGetNutritionPreferences,
		},
		{
			name:       "PUT preferences without cookie",
			method:     http.MethodPut,
			targetPath: "/api/nutrition/preferences",
			handlerFn:  handler.HandleSaveNutritionPreferences,
		},
		{
			name:       "POST suggest-defaults without cookie",
			method:     http.MethodPost,
			targetPath: "/api/nutrition/preferences/suggest-defaults",
			handlerFn:  handler.HandleSuggestNutritionDefaults,
		},
	}

	for _, testCase := range testCases {
		testingInstance.Run(testCase.name, func(subTest *testing.T) {
			request := httptest.NewRequest(testCase.method, testCase.targetPath, nil)
			recorder := httptest.NewRecorder()

			testCase.handlerFn(recorder, request)

			if recorder.Code != http.StatusUnauthorized {
				subTest.Fatalf("expected 401 Unauthorized, got %d (%s)", recorder.Code, recorder.Body.String())
			}

			var errorPayload NutritionErrorResponsePayload
			if decodeError := json.Unmarshal(recorder.Body.Bytes(), &errorPayload); decodeError != nil {
				subTest.Fatalf("failed to decode JSON error response: %v", decodeError)
			}
			if errorPayload.Error != "Authentication required" {
				subTest.Errorf("expected error %q, got %q", "Authentication required", errorPayload.Error)
			}
		})
	}
}

func TestNutritionPreferenceEndpointsReturn404WhenHealthProfileIsMissing(testingInstance *testing.T) {
	handler, _, _, _, _, accessToken := createNutritionHandlerTestHarness(testingInstance)

	// 1. GET /api/nutrition/preferences without HealthProfile
	getRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/preferences", nil)
	getRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	getRecorder := httptest.NewRecorder()
	handler.HandleGetNutritionPreferences(getRecorder, getRequest)

	if getRecorder.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 Not Found on GET without HealthProfile, got %d (%s)", getRecorder.Code, getRecorder.Body.String())
	}
	if !strings.Contains(getRecorder.Body.String(), "Complete your health profile first") {
		testingInstance.Errorf("expected missing health profile message, got %s", getRecorder.Body.String())
	}

	// 2. POST /api/nutrition/preferences/suggest-defaults without HealthProfile
	postRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/preferences/suggest-defaults", bytes.NewReader([]byte(`{"timezone":"UTC"}`)))
	postRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	postRecorder := httptest.NewRecorder()
	handler.HandleSuggestNutritionDefaults(postRecorder, postRequest)

	if postRecorder.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 Not Found on POST suggest-defaults without HealthProfile, got %d (%s)", postRecorder.Code, postRecorder.Body.String())
	}
}

func TestGetNutritionPreferencesPrefillsFromHealthProfileWhenUnsaved(testingInstance *testing.T) {
	handler, _, healthRepository, _, userID, accessToken := createNutritionHandlerTestHarness(testingInstance)

	healthRepository.profilesByUserID[userID] = &models.HealthProfile{
		ID:                      "profile-1",
		UserID:                  userID,
		Age:                     30,
		Gender:                  "male",
		HeightCm:                180.0,
		CurrentWeightKg:         78.0,
		TargetWeightKg:          74.0,
		ActivityLevel:           "moderately_active",
		PrimaryGoal:             "weight_loss",
		DietaryPreferencesJSON:  `["vegetarian", "high_protein"]`,
		DietaryRestrictionsJSON: `["gluten_free", "nut_allergy"]`,
		AllowAIProcessing:       true,
	}

	request := httptest.NewRequest(http.MethodGet, "/api/nutrition/preferences", nil)
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()

	handler.HandleGetNutritionPreferences(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK for pre-filled draft, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	rawBody := recorder.Body.String()
	if strings.Contains(rawBody, `"dislikedIngredients":null`) || strings.Contains(rawBody, `"cuisinePreferences":null`) {
		testingInstance.Fatalf("expected empty slices to serialize as [], got %s", rawBody)
	}

	var response NutritionPreferencesResponsePayload
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode pre-filled preferences response: %v", decodeError)
	}

	if !response.NeedsConfirmation {
		testingInstance.Error("expected needsConfirmation=true for unsaved pre-filled draft")
	}
	if response.ConfirmedFromProfileAt != nil || response.UpdatedAt != nil {
		testingInstance.Errorf("expected confirmedFromProfileAt and updatedAt to be nil, got %v / %v", response.ConfirmedFromProfileAt, response.UpdatedAt)
	}
	if response.Timezone != "UTC" {
		testingInstance.Errorf("expected default timezone UTC, got %q", response.Timezone)
	}
	if response.MealsPerDay != 3 || response.SnacksPerDay != 1 {
		testingInstance.Errorf("expected 3 meals and 1 snack, got %d meals / %d snacks", response.MealsPerDay, response.SnacksPerDay)
	}
	if response.CalorieTarget < 1000 || response.CalorieTarget > 6000 {
		testingInstance.Errorf("expected baseline calorieTarget within 1000..6000, got %d", response.CalorieTarget)
	}
	if response.ProfileSummary.PrimaryGoal != "weight_loss" || response.ProfileSummary.BMI <= 0 {
		testingInstance.Errorf("unexpected profileSummary: %+v", response.ProfileSummary)
	}

	dietSet := make(map[string]bool)
	for _, slug := range response.DietaryPreferences {
		dietSet[slug] = true
	}
	for _, expectedDiet := range []string{"vegetarian", "high-protein", "gluten-free"} {
		if !dietSet[expectedDiet] {
			testingInstance.Errorf("expected pre-filled dietaryPreferences to include %q, got %v", expectedDiet, response.DietaryPreferences)
		}
	}

	allergySet := make(map[string]bool)
	for _, slug := range response.Allergies {
		allergySet[slug] = true
	}
	for _, expectedAllergy := range []string{"peanuts", "tree-nuts"} {
		if !allergySet[expectedAllergy] {
			testingInstance.Errorf("expected pre-filled allergies to include %q, got %v", expectedAllergy, response.Allergies)
		}
	}

	for slotKey, mealTimestamp := range response.PreferredMealTimes {
		if _, parseError := time.Parse(time.RFC3339, mealTimestamp); parseError != nil {
			testingInstance.Errorf("expected ISO 8601 meal timestamp for %s, got %q", slotKey, mealTimestamp)
		}
	}
}

func TestPutNutritionPreferencesRejectsInvalidPayloadsWith400(testingInstance *testing.T) {
	handler, _, healthRepository, _, userID, accessToken := createNutritionHandlerTestHarness(testingInstance)

	healthRepository.profilesByUserID[userID] = &models.HealthProfile{
		ID:                "profile-1",
		UserID:            userID,
		Age:               28,
		Gender:            "female",
		HeightCm:          166.0,
		CurrentWeightKg:   62.0,
		TargetWeightKg:    60.0,
		ActivityLevel:     "moderate",
		PrimaryGoal:       "general_fitness",
		AllowAIProcessing: true,
	}

	buildValidPayload := func() SaveNutritionPreferencesRequestPayload {
		return SaveNutritionPreferencesRequestPayload{
			Timezone:            "Europe/Helsinki",
			DietaryPreferences:  []string{"vegetarian", "gluten-free"},
			Allergies:           []string{"peanuts"},
			DislikedIngredients: []string{"mushrooms"},
			CuisinePreferences:  []string{"Italian", "Mediterranean"},
			CalorieTarget:       2000,
			MacronutrientTargets: nutrition.MacronutrientTargets{
				Protein: 110,
				Carbs:   225,
				Fats:    67,
			},
			MealsPerDay:   3,
			SnacksPerDay:  1,
			MealStructure: []string{"breakfast", "lunch", "snack", "dinner"},
			PreferredMealTimes: map[string]string{
				"breakfast": "2026-01-01T08:00:00Z",
				"lunch":     "2026-01-01T12:30:00Z",
				"snack":     "2026-01-01T16:00:00Z",
				"dinner":    "2026-01-01T19:00:00Z",
			},
		}
	}

	invalidCases := []struct {
		name   string
		mutate func(*SaveNutritionPreferencesRequestPayload)
	}{
		{
			name: "invalid IANA timezone",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.Timezone = "Invalid/Timezone_Name"
			},
		},
		{
			name: "Local timezone identifier rejected",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.Timezone = "Local"
			},
		},
		{
			name: "non-ISO-8601 meal time",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.PreferredMealTimes["breakfast"] = "08:00"
			},
		},
		{
			name: "invalid special characters in dietary preference tag",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.DietaryPreferences = []string{"bad<script>!"}
			},
		},
		{
			name: "invalid special characters in allergy tag",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.Allergies = []string{"bad<script>!"}
			},
		},
		{
			name: "blank allergy tag",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.Allergies = []string{"   "}
			},
		},
		{
			name: "custom allergy tag exceeds 64 characters",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.Allergies = []string{strings.Repeat("a", 65)}
			},
		},
		{
			name: "more than 30 allergy tags",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				overLimitAllergies := make([]string, 31)
				for index := range overLimitAllergies {
					overLimitAllergies[index] = "custom-allergen-" + string(rune('a'+index%26))
				}
				payload.Allergies = overLimitAllergies
			},
		},
		{
			name: "calorieTarget below minimum 1000",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.CalorieTarget = 850
			},
		},
		{
			name: "calorieTarget above maximum 6000",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.CalorieTarget = 6500
			},
		},
		{
			name: "protein target out of range",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.MacronutrientTargets.Protein = 10
			},
		},
		{
			name: "carbs target out of range",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.MacronutrientTargets.Carbs = 850
			},
		},
		{
			name: "fats target out of range",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.MacronutrientTargets.Fats = 350
			},
		},
		{
			name: "mealsPerDay out of range",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.MealsPerDay = 0
			},
		},
		{
			name: "snacksPerDay out of range",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.SnacksPerDay = 5
			},
		},
		{
			name: "empty mealStructure",
			mutate: func(payload *SaveNutritionPreferencesRequestPayload) {
				payload.MealStructure = []string{}
			},
		},
	}

	for _, testCase := range invalidCases {
		testingInstance.Run(testCase.name, func(subTest *testing.T) {
			payload := buildValidPayload()
			testCase.mutate(&payload)

			encodedBody, _ := json.Marshal(payload)
			request := httptest.NewRequest(http.MethodPut, "/api/nutrition/preferences", bytes.NewReader(encodedBody))
			request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
			recorder := httptest.NewRecorder()

			handler.HandleSaveNutritionPreferences(recorder, request)

			if recorder.Code != http.StatusBadRequest {
				subTest.Fatalf("expected 400 Bad Request for %s, got %d (%s)", testCase.name, recorder.Code, recorder.Body.String())
			}

			var errResponse NutritionErrorResponsePayload
			if decodeError := json.Unmarshal(recorder.Body.Bytes(), &errResponse); decodeError != nil || strings.TrimSpace(errResponse.Error) == "" {
				subTest.Fatalf("expected non-empty JSON error field, got %s", recorder.Body.String())
			}
		})
	}
}

func TestPutNutritionPreferencesAcceptsCustomDietaryPreferenceAndAllergyTags(testingInstance *testing.T) {
	handler, _, healthRepository, _, userID, accessToken := createNutritionHandlerTestHarness(testingInstance)

	healthRepository.profilesByUserID[userID] = &models.HealthProfile{
		ID:                "profile-custom-tags-1",
		UserID:            userID,
		Age:               29,
		Gender:            "female",
		HeightCm:          168.0,
		CurrentWeightKg:   64.0,
		TargetWeightKg:    62.0,
		ActivityLevel:     "moderately_active",
		PrimaryGoal:       "maintain_weight",
		AllowAIProcessing: true,
	}

	payload := SaveNutritionPreferencesRequestPayload{
		Timezone:            "UTC",
		DietaryPreferences:  []string{"vegetarian", "  Low Sugar  "},
		Allergies:           []string{"peanuts", "Tomato"},
		DislikedIngredients: []string{"mushrooms"},
		CuisinePreferences:  []string{"Italian"},
		CalorieTarget:       2000,
		MacronutrientTargets: nutrition.MacronutrientTargets{
			Protein: 110,
			Carbs:   225,
			Fats:    67,
		},
		MealsPerDay:   3,
		SnacksPerDay:  1,
		MealStructure: []string{"breakfast", "lunch", "snack", "dinner"},
		PreferredMealTimes: map[string]string{
			"breakfast": "2026-01-01T08:00:00Z",
			"lunch":     "2026-01-01T12:30:00Z",
			"snack":     "2026-01-01T16:00:00Z",
			"dinner":    "2026-01-01T19:00:00Z",
		},
	}

	encodedBody, _ := json.Marshal(payload)
	request := httptest.NewRequest(http.MethodPut, "/api/nutrition/preferences", bytes.NewReader(encodedBody))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()

	handler.HandleSaveNutritionPreferences(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK for custom tags, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	var response NutritionPreferencesResponsePayload
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode response: %v", decodeError)
	}

	hasAllergy := false
	for _, allergy := range response.Allergies {
		if allergy == "tomato" {
			hasAllergy = true
		}
	}
	if !hasAllergy {
		testingInstance.Errorf("expected normalized custom allergy %q, got %v", "tomato", response.Allergies)
	}
	hasDietaryPreference := false
	for _, preference := range response.DietaryPreferences {
		if preference == "low sugar" {
			hasDietaryPreference = true
		}
	}
	if !hasDietaryPreference {
		testingInstance.Errorf("expected normalized custom dietary preference %q, got %v", "low sugar", response.DietaryPreferences)
	}
}

func TestPutNutritionPreferencesEncryptsAtRestScopesToAuthenticatedUserAndPreservesConfirmationTimestamp(
	testingInstance *testing.T,
) {
	testingInstance.Setenv("DATA_ENCRYPTION_KEY_FILE", "")
	testingInstance.Setenv("DATA_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))

	handler, nutritionRepository, healthRepository, _, userID, accessToken := createNutritionHandlerTestHarness(testingInstance)

	healthRepository.profilesByUserID[userID] = &models.HealthProfile{
		ID:                "profile-enc-1",
		UserID:            userID,
		Age:               31,
		Gender:            "female",
		HeightCm:          170.0,
		CurrentWeightKg:   65.0,
		TargetWeightKg:    63.0,
		ActivityLevel:     "moderately_active",
		PrimaryGoal:       "maintain_weight",
		AllowAIProcessing: true,
	}

	// Attempt to inject a spoofed "userId" in the client JSON body — handler must ignore it and scope strictly to authenticated userID.
	rawRequestBody := `{
		"userId": "spoofed-other-user-id",
		"timezone": "Europe/Helsinki",
		"dietaryPreferences": ["vegetarian", "gluten-free"],
		"allergies": ["peanuts"],
		"dislikedIngredients": ["mushrooms"],
		"cuisinePreferences": ["Italian", "Mediterranean"],
		"calorieTarget": 2000,
		"macronutrientTargets": {"protein": 110, "carbs": 225, "fats": 67},
		"mealsPerDay": 3,
		"snacksPerDay": 1,
		"mealStructure": ["breakfast", "lunch", "snack", "dinner"],
		"preferredMealTimes": {
			"breakfast": "2026-01-01T08:00:00+02:00",
			"lunch": "2026-01-01T12:30:00+02:00",
			"snack": "2026-01-01T16:00:00+02:00",
			"dinner": "2026-01-01T19:00:00+02:00"
		}
	}`

	putRequest := httptest.NewRequest(http.MethodPut, "/api/nutrition/preferences", strings.NewReader(rawRequestBody))
	putRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	putRecorder := httptest.NewRecorder()

	handler.HandleSaveNutritionPreferences(putRecorder, putRequest)

	if putRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK on valid PUT, got %d (%s)", putRecorder.Code, putRecorder.Body.String())
	}

	if _, spoofedExists := nutritionRepository.rawPersistedByUserID["spoofed-other-user-id"]; spoofedExists {
		testingInstance.Fatal("spoofed client userId must never be persisted")
	}

	persistedCiphertextRow, userExists := nutritionRepository.rawPersistedByUserID[userID]
	if !userExists {
		testingInstance.Fatal("expected preference row stored under authenticated userID")
	}

	if !strings.HasPrefix(persistedCiphertextRow.DietaryPreferencesJSON, "enc:v1:") ||
		!strings.HasPrefix(persistedCiphertextRow.AllergiesJSON, "enc:v1:") ||
		!strings.HasPrefix(persistedCiphertextRow.DislikedIngredientsJSON, "enc:v1:") {
		testingInstance.Fatalf("expected sensitive JSON columns to be enc:v1: encrypted at rest: %+v", persistedCiphertextRow)
	}

	var putResponse NutritionPreferencesResponsePayload
	if decodeError := json.Unmarshal(putRecorder.Body.Bytes(), &putResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode PUT response: %v", decodeError)
	}

	if putResponse.NeedsConfirmation {
		testingInstance.Error("expected needsConfirmation=false after PUT confirmation")
	}
	if putResponse.ConfirmedFromProfileAt == nil || putResponse.UpdatedAt == nil {
		testingInstance.Fatal("expected non-nil ISO 8601 confirmedFromProfileAt and updatedAt timestamps")
	}
	firstConfirmedAt := *putResponse.ConfirmedFromProfileAt

	// Verify GET decrypts via AfterFind and returns exact saved values.
	getRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/preferences", nil)
	getRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	getRecorder := httptest.NewRecorder()

	handler.HandleGetNutritionPreferences(getRecorder, getRequest)
	if getRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK on subsequent GET, got %d", getRecorder.Code)
	}

	var getResponse NutritionPreferencesResponsePayload
	if decodeError := json.Unmarshal(getRecorder.Body.Bytes(), &getResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode GET response: %v", decodeError)
	}
	if getResponse.NeedsConfirmation || len(getResponse.DietaryPreferences) != 2 || getResponse.Allergies[0] != "peanuts" {
		testingInstance.Fatalf("unexpected decrypted GET response: %+v", getResponse)
	}

	// Second PUT update must preserve the original ConfirmedFromProfileAt timestamp.
	secondBody := strings.Replace(rawRequestBody, `"calorieTarget": 2000`, `"calorieTarget": 2200`, 1)
	secondPutReq := httptest.NewRequest(http.MethodPut, "/api/nutrition/preferences", strings.NewReader(secondBody))
	secondPutReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	secondPutRec := httptest.NewRecorder()
	handler.HandleSaveNutritionPreferences(secondPutRec, secondPutReq)

	if secondPutRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK on second PUT, got %d", secondPutRec.Code)
	}
	var secondPutResp NutritionPreferencesResponsePayload
	_ = json.Unmarshal(secondPutRec.Body.Bytes(), &secondPutResp)
	if secondPutResp.ConfirmedFromProfileAt == nil || *secondPutResp.ConfirmedFromProfileAt != firstConfirmedAt {
		testingInstance.Errorf(
			"expected ConfirmedFromProfileAt %q to be preserved on update, got %v",
			firstConfirmedAt,
			secondPutResp.ConfirmedFromProfileAt,
		)
	}
}

func TestPostSuggestNutritionDefaultsStripsPIIAndFallsBackWhenPyAIIsOffline(testingInstance *testing.T) {
	handler, _, healthRepository, defaultsClient, userID, accessToken := createNutritionHandlerTestHarness(testingInstance)

	healthRepository.profilesByUserID[userID] = &models.HealthProfile{
		ID:                      "profile-suggest-1",
		UserID:                  userID,
		Age:                     30,
		Gender:                  "male",
		HeightCm:                178.0,
		CurrentWeightKg:         76.0,
		TargetWeightKg:          72.0,
		ActivityLevel:           "moderately_active",
		PrimaryGoal:             "lose_weight",
		DietaryPreferencesJSON:  `["vegetarian"]`,
		DietaryRestrictionsJSON: `["peanuts"]`,
		MedicalConditions:       "Confidential note private.user@example.com",
		AllowAIProcessing:       true,
	}

	// 1. Invalid timezone in optional body -> 400 Bad Request
	badTimezoneReq := httptest.NewRequest(
		http.MethodPost,
		"/api/nutrition/preferences/suggest-defaults",
		strings.NewReader(`{"timezone":"Not/A_Zone"}`),
	)
	badTimezoneReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	badTimezoneRec := httptest.NewRecorder()
	handler.HandleSuggestNutritionDefaults(badTimezoneRec, badTimezoneReq)
	if badTimezoneRec.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 Bad Request for invalid timezone, got %d", badTimezoneRec.Code)
	}

	// 2. Online py-ai -> 200 OK with PII-stripped outbound payload
	onlineReq := httptest.NewRequest(
		http.MethodPost,
		"/api/nutrition/preferences/suggest-defaults",
		strings.NewReader(`{"timezone":"Europe/Helsinki"}`),
	)
	onlineReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	onlineRec := httptest.NewRecorder()
	handler.HandleSuggestNutritionDefaults(onlineRec, onlineReq)

	if onlineRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK from suggest-defaults, got %d (%s)", onlineRec.Code, onlineRec.Body.String())
	}
	if len(defaultsClient.capturedPayloads) != 1 {
		testingInstance.Fatalf("expected 1 outbound call to py-ai, got %d", len(defaultsClient.capturedPayloads))
	}

	capturedBytes, _ := json.Marshal(defaultsClient.capturedPayloads[0])
	capturedJSON := string(capturedBytes)
	if strings.Contains(capturedJSON, userID) || strings.Contains(capturedJSON, "private.user@example.com") {
		testingInstance.Fatalf("outbound py-ai payload leaked PII: %s", capturedJSON)
	}

	var onlineResponse nutrition.NutritionDefaultsResponse
	if decodeError := json.Unmarshal(onlineRec.Body.Bytes(), &onlineResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode suggest-defaults response: %v", decodeError)
	}
	if onlineResponse.FallbackUsed || onlineResponse.CalorieTarget != 2150 {
		testingInstance.Errorf("unexpected online suggest-defaults response: %+v", onlineResponse)
	}

	// 3. Offline py-ai -> 200 OK deterministic Go Mifflin-St Jeor fallback with fallbackUsed=true
	defaultsClient.shouldFail = true
	offlineReq := httptest.NewRequest(http.MethodPost, "/api/nutrition/preferences/suggest-defaults", nil)
	offlineReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	offlineRec := httptest.NewRecorder()
	handler.HandleSuggestNutritionDefaults(offlineRec, offlineReq)

	if offlineRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK deterministic fallback when py-ai is offline, got %d (%s)", offlineRec.Code, offlineRec.Body.String())
	}

	var fallbackResponse nutrition.NutritionDefaultsResponse
	if decodeError := json.Unmarshal(offlineRec.Body.Bytes(), &fallbackResponse); decodeError != nil {
		testingInstance.Fatalf("failed to decode fallback suggest-defaults response: %v", decodeError)
	}
	if !fallbackResponse.FallbackUsed {
		testingInstance.Error("expected fallbackUsed=true when py-ai is unreachable")
	}
	if fallbackResponse.CalorieTarget < 1000 || fallbackResponse.CalorieTarget > 6000 {
		testingInstance.Errorf("expected deterministic fallback calorieTarget in 1000..6000, got %d", fallbackResponse.CalorieTarget)
	}
}

func TestPutNutritionPreferencesRejectsNonIntegerNumericFieldsWith400(testingInstance *testing.T) {
	handler, _, healthRepository, _, userID, accessToken := createNutritionHandlerTestHarness(testingInstance)
	healthRepository.profilesByUserID[userID] = &models.HealthProfile{
		ID:              "profile-integer-1",
		UserID:          userID,
		Age:             30,
		Gender:          "female",
		HeightCm:        165.0,
		CurrentWeightKg: 60.0,
		ActivityLevel:   "moderately_active",
		PrimaryGoal:     "maintain_weight",
	}

	validBody := `{"timezone":"UTC","dietaryPreferences":[],"allergies":[],"dislikedIngredients":[],"cuisinePreferences":[],` +
		`"calorieTarget":2000,"macronutrientTargets":{"protein":110,"carbs":225,"fats":67},` +
		`"mealsPerDay":3,"snacksPerDay":1,"mealStructure":["breakfast"],"preferredMealTimes":{"breakfast":"2026-01-01T08:00:00Z"}}`

	nonIntegerCases := map[string]string{
		"fractional calorieTarget": strings.Replace(validBody, `"calorieTarget":2000`, `"calorieTarget":2000.5`, 1),
		"fractional mealsPerDay":   strings.Replace(validBody, `"mealsPerDay":3`, `"mealsPerDay":2.5`, 1),
		"fractional snacksPerDay":  strings.Replace(validBody, `"snacksPerDay":1`, `"snacksPerDay":1.5`, 1),
		"string calorieTarget":     strings.Replace(validBody, `"calorieTarget":2000`, `"calorieTarget":"2000"`, 1),
	}

	for caseName, requestBody := range nonIntegerCases {
		testingInstance.Run(caseName, func(subTest *testing.T) {
			request := httptest.NewRequest(http.MethodPut, "/api/nutrition/preferences", strings.NewReader(requestBody))
			request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
			recorder := httptest.NewRecorder()

			handler.HandleSaveNutritionPreferences(recorder, request)

			if recorder.Code != http.StatusBadRequest {
				subTest.Fatalf("expected 400 for %s, got %d (%s)", caseName, recorder.Code, recorder.Body.String())
			}
		})
	}

	validRequest := httptest.NewRequest(http.MethodPut, "/api/nutrition/preferences", strings.NewReader(validBody))
	validRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	validRecorder := httptest.NewRecorder()
	handler.HandleSaveNutritionPreferences(validRecorder, validRequest)
	if validRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 for valid integer payload, got %d (%s)", validRecorder.Code, validRecorder.Body.String())
	}
	if !strings.Contains(validRecorder.Body.String(), `"dietaryPreferences":[]`) {
		testingInstance.Errorf("expected empty dietaryPreferences to serialize as [], got %s", validRecorder.Body.String())
	}
}

// sliceContainsExactValue reports whether candidateValues contains expectedValue.
func sliceContainsExactValue(candidateValues []string, expectedValue string) bool {
	for _, candidate := range candidateValues {
		if candidate == expectedValue {
			return true
		}
	}
	return false
}

// TestNutritionPreferencePutSyncsOverlappingSelectionsToHealthProfile verifies saving Part 2 preferences
// maps overlapping dietary preferences/allergies back onto Part 1 HealthProfile without creating a duplicate weight entry.
func TestNutritionPreferencePutSyncsOverlappingSelectionsToHealthProfile(testingInstance *testing.T) {
	testingInstance.Setenv("DATA_ENCRYPTION_KEY_FILE", "")
	testingInstance.Setenv("DATA_ENCRYPTION_KEY", "")
	handler, _, healthRepository, _, userID, accessToken := createNutritionHandlerTestHarness(testingInstance)

	healthRepository.profilesByUserID[userID] = &models.HealthProfile{
		ID:                      "profile-sync-1",
		UserID:                  userID,
		Age:                     30,
		Gender:                  "female",
		HeightCm:                168.0,
		CurrentWeightKg:         64.0,
		TargetWeightKg:          62.0,
		ActivityLevel:           "moderately_active",
		PrimaryGoal:             "maintain_weight",
		DietaryPreferencesJSON:  `["intermittent_fasting","vegetarian"]`,
		DietaryRestrictionsJSON: `["low_sodium","low_sugar","nut_allergy"]`,
		AllowAIProcessing:       true,
	}
	healthRepository.weightsByUserID[userID] = []models.WeightEntry{
		{ID: "weight-existing", UserID: userID, WeightKg: 64, RawValue: 64, RawUnit: "kg"},
	}

	payload := SaveNutritionPreferencesRequestPayload{
		Timezone:            "UTC",
		DietaryPreferences:  []string{"omnivore", "high-protein", "gluten-free", "flexitarian", "tomato"},
		Allergies:           []string{"tree-nuts", "soy", "peanuts", "tomato"},
		DislikedIngredients: []string{"mushrooms"},
		CuisinePreferences:  []string{"Italian"},
		CalorieTarget:       2100,
		MacronutrientTargets: nutrition.MacronutrientTargets{
			Protein: 130,
			Carbs:   220,
			Fats:    70,
		},
		MealsPerDay:   3,
		SnacksPerDay:  1,
		MealStructure: []string{"breakfast", "lunch", "snack", "dinner"},
		PreferredMealTimes: map[string]string{
			"breakfast": "2026-01-01T08:00:00Z",
			"lunch":     "2026-01-01T12:30:00Z",
			"snack":     "2026-01-01T16:00:00Z",
			"dinner":    "2026-01-01T19:00:00Z",
		},
	}

	encodedBody, _ := json.Marshal(payload)
	request := httptest.NewRequest(http.MethodPut, "/api/nutrition/preferences", bytes.NewReader(encodedBody))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleSaveNutritionPreferences(recorder, request)

	if recorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK saving nutrition preferences, got %d (%s)", recorder.Code, recorder.Body.String())
	}

	savedProfile := healthRepository.profilesByUserID[userID]
	profileDiets := unmarshalStringSliceJSON(savedProfile.DietaryPreferencesJSON)
	for _, expectedDiet := range []string{"intermittent_fasting", "balanced", "high_protein"} {
		if !sliceContainsExactValue(profileDiets, expectedDiet) {
			testingInstance.Errorf("expected synced health profile dietary preferences to include %q, got %v", expectedDiet, profileDiets)
		}
	}
	for _, excludedDiet := range []string{"vegetarian", "flexitarian", "tomato"} {
		if sliceContainsExactValue(profileDiets, excludedDiet) {
			testingInstance.Errorf("expected health profile dietary preferences to exclude %q, got %v", excludedDiet, profileDiets)
		}
	}

	profileRestrictions := unmarshalStringSliceJSON(savedProfile.DietaryRestrictionsJSON)
	for _, expectedRestriction := range []string{"low_sodium", "low_sugar", "gluten_free", "nut_allergy", "soy_free"} {
		if !sliceContainsExactValue(profileRestrictions, expectedRestriction) {
			testingInstance.Errorf("expected synced health profile restrictions to include %q, got %v", expectedRestriction, profileRestrictions)
		}
	}
	for _, excludedRestriction := range []string{"peanuts", "tomato"} {
		if sliceContainsExactValue(profileRestrictions, excludedRestriction) {
			testingInstance.Errorf("expected health profile restrictions to exclude %q, got %v", excludedRestriction, profileRestrictions)
		}
	}

	if len(healthRepository.weightsByUserID[userID]) != 1 {
		testingInstance.Errorf("expected existing weight entries to remain unchanged (1), got %d", len(healthRepository.weightsByUserID[userID]))
	}
}

func TestIsNutritionDefaultsResponseWithinValidationBoundsRejectsMalformedPyAIOutput(testingInstance *testing.T) {
	validResponse := nutrition.NutritionDefaultsResponse{
		CalorieTarget:        2100,
		MacronutrientTargets: nutrition.MacronutrientTargets{Protein: 120, Carbs: 230, Fats: 70},
		MealsPerDay:          3,
		SnacksPerDay:         1,
		MealStructure:        []string{"breakfast", "lunch", "snack", "dinner"},
		PreferredMealTimes:   map[string]string{"breakfast": "2026-01-01T08:00:00Z"},
	}
	if !isNutritionDefaultsResponseWithinValidationBounds(&validResponse) {
		testingInstance.Fatal("expected valid py-ai response to pass validation")
	}

	outOfRangeCalories := validResponse
	outOfRangeCalories.CalorieTarget = 9000
	nonISOMealTime := validResponse
	nonISOMealTime.PreferredMealTimes = map[string]string{"breakfast": "8am"}
	emptyStructure := validResponse
	emptyStructure.MealStructure = []string{}

	for caseName, candidate := range map[string]*nutrition.NutritionDefaultsResponse{
		"nil response":          nil,
		"out-of-range calories": &outOfRangeCalories,
		"non-ISO meal time":     &nonISOMealTime,
		"empty meal structure":  &emptyStructure,
	} {
		if isNutritionDefaultsResponseWithinValidationBounds(candidate) {
			testingInstance.Errorf("expected %s to fail validation", caseName)
		}
	}
}
