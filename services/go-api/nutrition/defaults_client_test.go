// This file contains unit tests for Part 1 HealthProfile dietary/allergy normalization,
// PII stripping in AnonymizedNutritionDefaultsRequest, deterministic Mifflin-St Jeor calculations,
// and the HTTPPyAINutritionDefaultsClient HTTP transport.
package nutrition

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"nutrysync/go-api/models"
)

func TestNormalizeHealthProfileDietaryAndAllergySlugsMapsPart1ValuesToCanonicalTaxonomies(testingInstance *testing.T) {
	diets, allergies := NormalizeHealthProfileDietaryAndAllergySlugs(
		`["high_protein", "mediterranean", "intermittent_fasting"]`,
		`["gluten_free", "nut_allergy", "shellfish_allergy", "lactose-intolerant", "low_sodium"]`,
	)

	expectedDiets := map[string]bool{
		"high-protein":  true,
		"mediterranean": true,
		"gluten-free":   true,
		"dairy-free":    true,
	}
	if len(diets) != len(expectedDiets) {
		testingInstance.Fatalf("expected %d normalized diets, got %v", len(expectedDiets), diets)
	}
	for _, diet := range diets {
		if !models.IsCanonicalDietaryPreferenceSlug(diet) || !expectedDiets[diet] {
			testingInstance.Errorf("unexpected diet slug %q in %v", diet, diets)
		}
	}

	expectedAllergies := map[string]bool{
		"peanuts":    true,
		"tree-nuts":  true,
		"shellfish":  true,
		"milk-dairy": true,
	}
	if len(allergies) != len(expectedAllergies) {
		testingInstance.Fatalf("expected %d normalized allergies, got %v", len(expectedAllergies), allergies)
	}
	for _, allergy := range allergies {
		if !models.IsCanonicalAllergySlug(allergy) || !expectedAllergies[allergy] {
			testingInstance.Errorf("unexpected allergy slug %q in %v", allergy, allergies)
		}
	}

	emptyDiets, emptyAllergies := NormalizeHealthProfileDietaryAndAllergySlugs("[]", "[]")
	if emptyDiets == nil || emptyAllergies == nil || len(emptyDiets) != 0 || len(emptyAllergies) != 0 {
		testingInstance.Fatalf("expected non-nil empty slices for empty JSON inputs, got %v / %v", emptyDiets, emptyAllergies)
	}
}

func TestNutritionPreferenceMappingToHealthProfileSlugsPreservesPart1OnlyOptions(testingInstance *testing.T) {
	part1Diets, part1Restrictions := MapNutritionPreferencesToHealthProfileSlugs(
		[]string{"omnivore", "high-protein", "low-carb", "vegetarian", "keto", "gluten-free", "flexitarian", "tomato"},
		[]string{"wheat-gluten", "milk-dairy", "tree-nuts", "shellfish", "soy", "eggs", "peanuts", "tomato"},
		[]string{"intermittent_fasting", "high_protein"},
		[]string{"low_sodium", "low_sugar", "nut_allergy"},
	)

	expectedDiets := []string{"intermittent_fasting", "balanced", "high_protein", "low_carb", "vegetarian", "keto"}
	if !reflect.DeepEqual(part1Diets, expectedDiets) {
		testingInstance.Errorf("expected mapped Part 1 diets %v, got %v", expectedDiets, part1Diets)
	}

	expectedRestrictions := []string{"low_sodium", "low_sugar", "gluten_free", "dairy_free", "nut_allergy", "shellfish_allergy", "soy_free", "egg_free"}
	if !reflect.DeepEqual(part1Restrictions, expectedRestrictions) {
		testingInstance.Errorf("expected mapped Part 1 restrictions %v, got %v", expectedRestrictions, part1Restrictions)
	}
}

func TestHealthProfileMergeIntoNutritionPreferencesPreservesPart2OnlyAndCustomSlugs(testingInstance *testing.T) {
	mergedDiets, mergedAllergies := MergeHealthProfileIntoNutritionPreferences(
		`["vegetarian","high_protein","intermittent_fasting"]`,
		`["gluten_free","nut_allergy","low_sodium"]`,
		[]string{"omnivore", "flexitarian", "low-fat", "whole30", "tomato"},
		[]string{
			"peanuts", "tree-nuts", "wheat-gluten", "milk-dairy", "eggs", "soy", "shellfish",
			"fish", "sesame", "mustard", "sulfites", "celery", "tomato",
		},
	)

	expectedDiets := []string{"flexitarian", "low-fat", "whole30", "tomato", "vegetarian", "high-protein", "gluten-free"}
	if !reflect.DeepEqual(mergedDiets, expectedDiets) {
		testingInstance.Errorf("expected merged Part 2 diets %v, got %v", expectedDiets, mergedDiets)
	}

	expectedAllergies := []string{"peanuts", "fish", "sesame", "mustard", "sulfites", "celery", "tomato", "tree-nuts"}
	if !reflect.DeepEqual(mergedAllergies, expectedAllergies) {
		testingInstance.Errorf("expected merged Part 2 allergies %v, got %v", expectedAllergies, mergedAllergies)
	}
}

func TestBuildAnonymizedNutritionDefaultsRequestStripsAllPII(testingInstance *testing.T) {
	rawUserID := "550e8400-e29b-41d4-a716-446655440000"
	profile := &models.HealthProfile{
		UserID: rawUserID,
		User: models.User{
			ID:    rawUserID,
			Email: "sensitive.patient@example.com",
		},
		Age:               30,
		Gender:            "male",
		HeightCm:          178.0,
		CurrentWeightKg:   76.0,
		TargetWeightKg:    72.0,
		ActivityLevel:     "moderately_active",
		PrimaryGoal:       "lose_weight",
		MedicalConditions: "Patient Jane Doe email sensitive.patient@example.com",
		AllowAIProcessing: false,
	}

	requestPayload, buildError := BuildAnonymizedNutritionDefaultsRequest(
		profile,
		[]string{"vegetarian"},
		[]string{"peanuts"},
		"Europe/Helsinki",
	)
	if buildError != nil {
		testingInstance.Fatalf("expected BuildAnonymizedNutritionDefaultsRequest to succeed, got: %v", buildError)
	}

	if len(requestPayload.AnonymousID) != 64 || requestPayload.AnonymousID == rawUserID {
		testingInstance.Fatalf("expected 64-char SHA-256 anonymous_id, got %q", requestPayload.AnonymousID)
	}
	if requestPayload.AllowLLMRationale {
		testingInstance.Fatal("expected allow_llm_rationale to mirror AllowAIProcessing=false")
	}

	serializedBytes, marshalError := json.Marshal(requestPayload)
	if marshalError != nil {
		testingInstance.Fatalf("failed to marshal anonymized request: %v", marshalError)
	}
	serializedJSON := string(serializedBytes)

	for _, forbiddenPII := range []string{
		rawUserID,
		"sensitive.patient@example.com",
		"Jane Doe",
	} {
		if strings.Contains(serializedJSON, forbiddenPII) {
			testingInstance.Fatalf("anonymized payload leaked PII %q in %s", forbiddenPII, serializedJSON)
		}
	}
}

func TestCalculateDeterministicNutritionDefaultsRespectsGoalsAndTimezones(testingInstance *testing.T) {
	baseProfile := &models.HealthProfile{
		Age:             30,
		Gender:          "male",
		HeightCm:        178.0,
		CurrentWeightKg: 76.0,
		TargetWeightKg:  76.0,
		ActivityLevel:   "moderately_active",
		PrimaryGoal:     "maintain_weight",
	}

	maintainDefaults := CalculateDeterministicNutritionDefaults(baseProfile, []string{"omnivore"}, "Europe/Helsinki", true)

	weightLossProfile := *baseProfile
	weightLossProfile.PrimaryGoal = "lose_weight"
	weightLossProfile.TargetWeightKg = 70.0
	lossDefaults := CalculateDeterministicNutritionDefaults(&weightLossProfile, []string{"omnivore"}, "Europe/Helsinki", true)

	muscleGainProfile := *baseProfile
	muscleGainProfile.PrimaryGoal = "muscle_gain"
	muscleGainProfile.TargetWeightKg = 82.0
	gainDefaults := CalculateDeterministicNutritionDefaults(&muscleGainProfile, []string{"high-protein"}, "UTC", true)

	if !(lossDefaults.CalorieTarget < maintainDefaults.CalorieTarget && maintainDefaults.CalorieTarget < gainDefaults.CalorieTarget) {
		testingInstance.Fatalf(
			"expected lose_weight (%d) < maintain_weight (%d) < muscle_gain (%d)",
			lossDefaults.CalorieTarget,
			maintainDefaults.CalorieTarget,
			gainDefaults.CalorieTarget,
		)
	}

	for slotKey, timestampValue := range maintainDefaults.PreferredMealTimes {
		if _, parseError := time.Parse(time.RFC3339, timestampValue); parseError != nil {
			testingInstance.Errorf("expected RFC3339 timestamp for %s, got %q (%v)", slotKey, timestampValue, parseError)
		}
		if !strings.HasSuffix(timestampValue, "+02:00") {
			testingInstance.Errorf("expected Europe/Helsinki January offset +02:00 for %s, got %q", slotKey, timestampValue)
		}
	}

	if !strings.HasSuffix(gainDefaults.PreferredMealTimes["breakfast"], "Z") {
		testingInstance.Errorf("expected UTC suffix Z for breakfast, got %q", gainDefaults.PreferredMealTimes["breakfast"])
	}
}

// inProcessRoundTripperFunction adapts a function into an http.RoundTripper so tests never open network sockets.
type inProcessRoundTripperFunction func(request *http.Request) (*http.Response, error)

// RoundTrip executes the wrapped function for the outbound request.
func (roundTripperFunction inProcessRoundTripperFunction) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTripperFunction(request)
}

// buildInProcessHTTPClientForHandler returns an *http.Client that serves every request in-process via handler.
func buildInProcessHTTPClientForHandler(handler http.Handler) *http.Client {
	return &http.Client{
		Transport: inProcessRoundTripperFunction(func(request *http.Request) (*http.Response, error) {
			responseRecorder := httptest.NewRecorder()
			handler.ServeHTTP(responseRecorder, request)
			return responseRecorder.Result(), nil
		}),
	}
}

func TestHTTPPyAINutritionDefaultsClientSendsSnakeCasePayloadAndHandlesErrors(testingInstance *testing.T) {
	var capturedPath string
	var capturedBody string

	successHandler := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		capturedPath = request.URL.Path
		bodyBytes, _ := io.ReadAll(request.Body)
		capturedBody = string(bodyBytes)

		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte(`{
			"calorieTarget": 2150,
			"macronutrientTargets": {"protein": 135, "carbs": 240, "fats": 72},
			"mealsPerDay": 3,
			"snacksPerDay": 1,
			"mealStructure": ["breakfast", "lunch", "snack", "dinner"],
			"preferredMealTimes": {"breakfast": "2026-01-01T08:00:00Z"},
			"cuisinePreferences": ["Mediterranean"],
			"rationale": "Mocked py-ai rationale",
			"fallbackUsed": false
		}`))
	})

	client := NewHTTPPyAINutritionDefaultsClient("http://py-ai.test", buildInProcessHTTPClientForHandler(successHandler))
	response, callError := client.SuggestNutritionDefaults(context.Background(), &AnonymizedNutritionDefaultsRequest{
		AnonymousID:        "abc123hash",
		Age:                29,
		Gender:             "female",
		HeightCm:           168.0,
		CurrentWeightKg:    64.0,
		TargetWeightKg:     62.0,
		ActivityLevel:      "moderately_active",
		PrimaryGoal:        "lose_weight",
		DietaryPreferences: []string{"vegetarian"},
		Allergies:          []string{"peanuts"},
		Timezone:           "UTC",
		AllowLLMRationale:  true,
	})
	if callError != nil {
		testingInstance.Fatalf("expected SuggestNutritionDefaults to succeed, got: %v", callError)
	}

	if capturedPath != "/api/v1/nutrition/preferences/suggest-defaults" {
		testingInstance.Errorf("expected path /api/v1/nutrition/preferences/suggest-defaults, got %q", capturedPath)
	}
	if !strings.Contains(capturedBody, `"anonymous_id":"abc123hash"`) || !strings.Contains(capturedBody, `"allow_llm_rationale":true`) {
		testingInstance.Errorf("expected snake_case fields in request body, got %s", capturedBody)
	}
	if response.CalorieTarget != 2150 || response.FallbackUsed {
		testingInstance.Errorf("unexpected decoded response: %+v", response)
	}

	unavailableHandler := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusServiceUnavailable)
	})

	failingClient := NewHTTPPyAINutritionDefaultsClient("http://py-ai.test", buildInProcessHTTPClientForHandler(unavailableHandler))
	if _, failingError := failingClient.SuggestNutritionDefaults(context.Background(), &AnonymizedNutritionDefaultsRequest{
		AnonymousID: "abc123hash",
	}); failingError == nil {
		testingInstance.Fatal("expected error when py-ai returns HTTP 503, got nil")
	}
}
