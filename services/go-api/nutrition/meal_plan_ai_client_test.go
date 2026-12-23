// This file contains unit tests for HTTPMealPlanAIClient covering generate/regenerate endpoints,
// 120s/90s timeout configuration, non-2xx error handling, SHA-256 PII stripping, and catalog canonical units.
package nutrition

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// startMockMealPlanAIServer starts an httptest server returning statusCode/responseBody and capturing path/body.
func startMockMealPlanAIServer(
	testingInstance *testing.T,
	statusCode int,
	responseBody string,
	capturedPath *string,
	capturedBody *string,
) *httptest.Server {
	testingInstance.Helper()
	return httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		if capturedPath != nil {
			*capturedPath = request.URL.Path
		}
		if capturedBody != nil {
			bodyBytes, readError := io.ReadAll(request.Body)
			if readError != nil {
				testingInstance.Errorf("failed to read request body: %v", readError)
			}
			*capturedBody = string(bodyBytes)
		}
		responseWriter.Header().Set("Content-Type", "application/json")
		responseWriter.WriteHeader(statusCode)
		_, _ = responseWriter.Write([]byte(responseBody))
	}))
}

// TestBuildAnonymousMealPlanIdentifierUsesSHA256AndNeverExposesUserID verifies anonymization.
func TestBuildAnonymousMealPlanIdentifierUsesSHA256AndNeverExposesUserID(testingInstance *testing.T) {
	rawUserID := "550e8400-e29b-41d4-a716-446655440001"
	anonymousID, buildError := BuildAnonymousMealPlanIdentifier(rawUserID)
	if buildError != nil {
		testingInstance.Fatalf("expected identifier build to succeed, got: %v", buildError)
	}
	expectedHash := sha256.Sum256([]byte(anonymizedNutritionIDSaltPrefix + rawUserID))
	expectedHex := hex.EncodeToString(expectedHash[:])
	if anonymousID != expectedHex || len(anonymousID) != 64 {
		testingInstance.Fatalf("expected 64-char SHA-256 %q, got %q", expectedHex, anonymousID)
	}
	if strings.Contains(anonymousID, rawUserID) || strings.Contains(anonymousID, "@") {
		testingInstance.Errorf("anonymous ID must not expose raw user ID or email: %q", anonymousID)
	}
	if _, blankError := BuildAnonymousMealPlanIdentifier("   "); blankError == nil {
		testingInstance.Fatal("expected error for blank user ID")
	}
}

// TestMealPlanAIClientUses120SecondGenerateAnd90SecondRegenerateTimeouts verifies timeout contract.
func TestMealPlanAIClientUses120SecondGenerateAnd90SecondRegenerateTimeouts(testingInstance *testing.T) {
	if defaultGenerateMealPlanHTTPTimeout != 120*time.Second {
		testingInstance.Errorf("expected 120s generate timeout, got %v", defaultGenerateMealPlanHTTPTimeout)
	}
	if defaultRegenerateMealSlotHTTPTimeout != 90*time.Second {
		testingInstance.Errorf("expected 90s regenerate timeout, got %v", defaultRegenerateMealSlotHTTPTimeout)
	}
	client := NewHTTPMealPlanAIClient("http://example.test", &http.Client{})
	if client.httpClient == nil {
		testingInstance.Fatal("expected non-nil http client")
	}
}

// TestResolveCanonicalMealPlanIngredientUnitPrefersCatalog verifies units resolve from catalog, not hardcoded gram.
func TestResolveCanonicalMealPlanIngredientUnitPrefersCatalog(testingInstance *testing.T) {
	catalog := []IngredientCatalogEntry{
		{ID: "ing-milk", Label: "milk", Unit: "milliliter", Quantity: 1000},
		{ID: "ing-oat", Label: "oats", Unit: "gram", Quantity: 100},
	}
	if unit := ResolveCanonicalMealPlanIngredientUnit("ing-milk", "milk", "gram", catalog); unit != "milliliter" {
		testingInstance.Errorf("expected catalog unit milliliter by ID, got %q", unit)
	}
	if unit := ResolveCanonicalMealPlanIngredientUnit("", "MILK", "gram", catalog); unit != "milliliter" {
		testingInstance.Errorf("expected catalog unit milliliter by label, got %q", unit)
	}
	if unit := ResolveCanonicalMealPlanIngredientUnit("", "water", "ml", catalog); unit != "milliliter" {
		testingInstance.Errorf("expected normalized requested unit milliliter, got %q", unit)
	}
	if unit := ResolveCanonicalMealPlanIngredientUnit("", "unknown", "", catalog); unit != "gram" {
		testingInstance.Errorf("expected canonical fallback gram, got %q", unit)
	}
}

// TestHTTPMealPlanAIClientGenerateMealPlanPostsEndpointAndResolvesCatalogUnits verifies path, PII, and unit resolution.
func TestHTTPMealPlanAIClientGenerateMealPlanPostsEndpointAndResolvesCatalogUnits(testingInstance *testing.T) {
	responseJSON := `{"duration":"weekly","startDate":"2026-12-20","endDate":"2026-12-26","strategySummary":"Balanced","days":[{"dayDate":"2026-12-20","meals":[{"slotIndex":0,"mealType":"breakfast","recipeId":"rec-1","title":"Oatmeal","servings":1,"nutrition":{"calories":400,"carbs":50,"protein":20,"fats":10}}],"dailyTotals":{"calories":400,"carbs":50,"protein":20,"fats":10}}],"pipelineSteps":[{"stepNumber":1,"stepName":"strategy"}],"fallbackUsed":false}`

	var capturedPath string
	var capturedBody string
	server := startMockMealPlanAIServer(testingInstance, http.StatusOK, responseJSON, &capturedPath, &capturedBody)
	defer server.Close()

	client := NewHTTPMealPlanAIClient(server.URL, server.Client())
	anonymousID, _ := BuildAnonymousMealPlanIdentifier("user-secret-123")
	milkID := "ing-milk"
	payload := &GenerateMealPlanRequest{
		AnonymousID: anonymousID,
		UserProfile: RecipeUserProfile{Age: 30, Gender: "female", ActivityLevel: "moderately_active", PrimaryGoal: "maintain_weight"},
		UserPreferences: RecipeUserPreferences{
			Timezone: "UTC", CalorieTarget: 2000, MealsPerDay: 3, SnacksPerDay: 1,
			MealStructure: []string{"breakfast", "lunch", "dinner"},
		},
		Duration:  "weekly",
		StartDate: "2026-12-20",
		RetrievedRecipes: []RetrievedRecipe{
			{ID: "rec-1", Title: "Oatmeal", Meal: "breakfast", Ingredients: []RetrievedRecipeIngredient{
				{ID: &milkID, Name: "milk", Quantity: 250, Unit: "gram"},
			}},
		},
		IngredientCatalog: []IngredientCatalogEntry{
			{ID: "ing-milk", Label: "milk", Unit: "milliliter", Quantity: 1000, Nutrition: NutritionValues{Calories: 42}},
		},
	}

	response, callError := client.GenerateMealPlan(context.Background(), payload)
	if callError != nil {
		testingInstance.Fatalf("expected generate call to succeed, got: %v", callError)
	}
	if capturedPath != generateMealPlanEndpointPath {
		testingInstance.Errorf("expected path %q, got %q", generateMealPlanEndpointPath, capturedPath)
	}
	if response.StrategySummary != "Balanced" || len(response.Days) != 1 || response.Days[0].Meals[0].Title != "Oatmeal" {
		testingInstance.Errorf("unexpected decoded response: %+v", response)
	}
	if strings.Contains(capturedBody, "user-secret-123") || strings.Contains(capturedBody, "@") {
		testingInstance.Errorf("request body must never expose raw user ID or email: %s", capturedBody)
	}
	if !strings.Contains(capturedBody, anonymousID) {
		testingInstance.Errorf("request body must contain anonymous_id, got: %s", capturedBody)
	}
	if !strings.Contains(capturedBody, `"unit":"milliliter"`) {
		testingInstance.Errorf("expected milk unit resolved to milliliter from catalog, body: %s", capturedBody)
	}
	var decodedRequest GenerateMealPlanRequest
	if decodeError := json.Unmarshal([]byte(capturedBody), &decodedRequest); decodeError != nil {
		testingInstance.Fatalf("failed to decode captured request: %v", decodeError)
	}
	if decodedRequest.RetrievedRecipes[0].Ingredients[0].Unit != "milliliter" {
		testingInstance.Errorf("expected resolved retrieved ingredient unit milliliter, got %q", decodedRequest.RetrievedRecipes[0].Ingredients[0].Unit)
	}
}

// TestHTTPMealPlanAIClientRegenerateMealSlotPostsToRegenerateEndpoint verifies regenerate path and decoding.
func TestHTTPMealPlanAIClientRegenerateMealSlotPostsToRegenerateEndpoint(testingInstance *testing.T) {
	responseJSON := `{"slotIndex":2,"mealType":"dinner","scheduledTime":"2026-12-20T19:00:00Z","recipeId":"rec-9","title":"Salmon Bowl","cuisine":"Nordic","servings":1.5,"time":25,"difficultyLevel":"easy","nutrition":{"calories":520,"carbs":40,"protein":35,"fats":20},"alternatives":[]}`

	var capturedPath string
	server := startMockMealPlanAIServer(testingInstance, http.StatusOK, responseJSON, &capturedPath, nil)
	defer server.Close()

	client := NewHTTPMealPlanAIClient(server.URL, server.Client())
	payload := &RegenerateMealRequest{
		UserProfile:     RecipeUserProfile{Age: 30, Gender: "male", ActivityLevel: "active", PrimaryGoal: "weight_loss"},
		UserPreferences: RecipeUserPreferences{Timezone: "UTC", CalorieTarget: 2000},
		DayDate:         "2026-12-20",
		SlotIndex:       2,
		MealType:        "dinner",
		ScheduledTime:   "2026-12-20T19:00:00Z",
		TargetCalories:  500,
		RetrievedRecipes: []RetrievedRecipe{
			{ID: "rec-9", Title: "Salmon Bowl", Meal: "dinner"},
		},
	}

	response, callError := client.RegenerateMealSlot(context.Background(), payload)
	if callError != nil {
		testingInstance.Fatalf("expected regenerate call to succeed, got: %v", callError)
	}
	if capturedPath != regenerateMealSlotEndpointPath {
		testingInstance.Errorf("expected path %q, got %q", regenerateMealSlotEndpointPath, capturedPath)
	}
	if response.Title != "Salmon Bowl" || response.Nutrition.Calories != 520 {
		testingInstance.Errorf("unexpected decoded slot: %+v", response)
	}
}

// TestHTTPMealPlanAIClientReturnsErrorOnNon2xxResponse verifies non-2xx error propagation.
func TestHTTPMealPlanAIClientReturnsErrorOnNon2xxResponse(testingInstance *testing.T) {
	server := startMockMealPlanAIServer(testingInstance, http.StatusInternalServerError, `{"error":"boom"}`, nil, nil)
	defer server.Close()

	client := NewHTTPMealPlanAIClient(server.URL, server.Client())
	if _, generateError := client.GenerateMealPlan(context.Background(), &GenerateMealPlanRequest{Duration: "daily", StartDate: "2026-12-20"}); generateError == nil {
		testingInstance.Fatal("expected error on non-2xx generate response")
	}
	if _, regenerateError := client.RegenerateMealSlot(context.Background(), &RegenerateMealRequest{DayDate: "2026-12-20", MealType: "lunch", TargetCalories: 500}); regenerateError == nil {
		testingInstance.Fatal("expected error on non-2xx regenerate response")
	}
	if _, nilError := client.GenerateMealPlan(context.Background(), nil); nilError == nil {
		testingInstance.Fatal("expected error for nil generate payload")
	}
	if _, nilError := client.RegenerateMealSlot(context.Background(), nil); nilError == nil {
		testingInstance.Fatal("expected error for nil regenerate payload")
	}
}
