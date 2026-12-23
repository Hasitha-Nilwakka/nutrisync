// This file contains unit tests for HTTPRecipeAIClient covering the three py-ai recipe endpoints,
// non-2xx error handling, and PII-stripping (SHA-256 anonymous_id with no raw user ID or email).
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

// startMockRecipeAIServer starts an httptest server whose handler is invoked for each request,
// returning the provided status code and JSON body, and recording the request path.
func startMockRecipeAIServer(
	testingInstance *testing.T,
	statusCode int,
	responseBody string,
	capturedPath *string,
	capturedBody *[]byte,
) *httptest.Server {
	testingInstance.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		if capturedPath != nil {
			*capturedPath = request.URL.Path
		}
		if capturedBody != nil {
			*capturedBody = append((*capturedBody)[:0], make([]byte, 0)...)
			buffer := make([]byte, request.ContentLength)
			_, _ = request.Body.Read(buffer)
			*capturedBody = buffer
		}
		responseWriter.Header().Set("Content-Type", "application/json")
		responseWriter.WriteHeader(statusCode)
		_, _ = responseWriter.Write([]byte(responseBody))
	}))

	return server
}

// TestBuildAnonymousRecipeIdentifierUsesSHA256SaltAndNeverExposesUserID verifies the ADR-0003 anonymization contract.
func TestBuildAnonymousRecipeIdentifierUsesSHA256SaltAndNeverExposesUserID(testingInstance *testing.T) {
	rawUserID := "550e8400-e29b-41d4-a716-446655440001"
	anonymousID, buildError := BuildAnonymousRecipeIdentifier(rawUserID)
	if buildError != nil {
		testingInstance.Fatalf("expected BuildAnonymousRecipeIdentifier to succeed, got: %v", buildError)
	}

	expectedHash := sha256.Sum256([]byte(anonymizedNutritionIDSaltPrefix + rawUserID))
	expectedHex := hex.EncodeToString(expectedHash[:])
	if anonymousID != expectedHex {
		testingInstance.Fatalf("expected anonymous ID %q, got %q", expectedHex, anonymousID)
	}
	if len(anonymousID) != 64 {
		testingInstance.Errorf("expected 64-character hex digest, got %d characters", len(anonymousID))
	}
	if strings.Contains(anonymousID, rawUserID) || strings.Contains(anonymousID, "@") {
		testingInstance.Errorf("anonymous ID must never expose raw user ID or email, got %q", anonymousID)
	}

	if _, blankError := BuildAnonymousRecipeIdentifier("   "); blankError == nil {
		testingInstance.Fatal("expected error when user ID is blank")
	}
}

// TestHTTPRecipeAIClientCalculateNutritionPostsCorrectEndpointAndDecodesResponse verifies endpoint and decoding.
func TestHTTPRecipeAIClientCalculateNutritionPostsCorrectEndpointAndDecodesResponse(testingInstance *testing.T) {
	responseJSON := `{"servings":2,"perServing":{"calories":425,"carbs":48.3,"protein":15.2,"fats":18.4},"total":{"calories":850,"carbs":96.6,"protein":30.4,"fats":36.8},"modelUsed":"test-model"}`

	var capturedPath string
	server := startMockRecipeAIServer(testingInstance, http.StatusOK, responseJSON, &capturedPath, nil)
	defer server.Close()

	client := NewHTTPRecipeAIClient(server.URL, server.Client())
	payload := &CalculateNutritionRequest{
		Ingredients: []NutritionIngredientInput{
			{Name: "quinoa", Quantity: 180, Unit: "gram"},
		},
		Servings: 2,
	}

	response, callError := client.CalculateNutrition(context.Background(), payload)
	if callError != nil {
		testingInstance.Fatalf("expected CalculateNutrition to succeed, got: %v", callError)
	}
	if capturedPath != calculateNutritionEndpointPath {
		testingInstance.Errorf("expected path %q, got %q", calculateNutritionEndpointPath, capturedPath)
	}
	if response.PerServing.Calories != 425 || response.Servings != 2 {
		testingInstance.Errorf("unexpected decoded response: %+v", response)
	}
}

// TestHTTPRecipeAIClientGenerateCustomRecipePostsToGenerateEndpoint verifies the generate endpoint path and PII stripping.
func TestHTTPRecipeAIClientGenerateCustomRecipePostsToGenerateEndpoint(testingInstance *testing.T) {
	responseJSON := `{"recipe":{"title":"Test Bowl","meal":"dinner","servings":2,"nutrition":{"calories":400,"carbs":40,"protein":20,"fats":10},"micronutrients":{}},"variations":[],"guardrailReplacements":0,"modelUsed":"test-model"}`

	var capturedPath string
	var capturedBody []byte
	server := startMockRecipeAIServer(testingInstance, http.StatusOK, responseJSON, &capturedPath, &capturedBody)
	defer server.Close()

	client := NewHTTPRecipeAIClient(server.URL, server.Client())
	anonymousID, _ := BuildAnonymousRecipeIdentifier("user-123")
	payload := &GenerateRecipeRequest{
		AnonymousID:    anonymousID,
		Meal:           "dinner",
		VariationCount: 1,
		RetrievedRecipes: []RetrievedRecipe{
			{ID: "rec-0001", Title: "Seed Bowl", Meal: "dinner"},
		},
	}

	response, callError := client.GenerateCustomRecipe(context.Background(), payload)
	if callError != nil {
		testingInstance.Fatalf("expected GenerateCustomRecipe to succeed, got: %v", callError)
	}
	if capturedPath != generateRecipeEndpointPath {
		testingInstance.Errorf("expected path %q, got %q", generateRecipeEndpointPath, capturedPath)
	}
	if response.Recipe.Title != "Test Bowl" {
		testingInstance.Errorf("unexpected decoded recipe: %+v", response.Recipe)
	}

	bodyText := string(capturedBody)
	if strings.Contains(bodyText, "user-123") || strings.Contains(bodyText, "@") {
		testingInstance.Errorf("generate payload must not expose raw user ID or email, got %q", bodyText)
	}
	if !strings.Contains(bodyText, anonymousID) {
		testingInstance.Errorf("generate payload must contain the SHA-256 anonymous_id, got %q", bodyText)
	}
}

// TestHTTPRecipeAIClientSubstituteRecipeIngredientPostsToSubstituteEndpoint verifies the substitute endpoint path.
func TestHTTPRecipeAIClientSubstituteRecipeIngredientPostsToSubstituteEndpoint(testingInstance *testing.T) {
	responseJSON := `{"targetIngredient":"feta cheese","originalNutrition":{"calories":100,"carbs":1,"protein":6,"fats":8},"substitutes":[],"modelUsed":"test-model"}`

	var capturedPath string
	server := startMockRecipeAIServer(testingInstance, http.StatusOK, responseJSON, &capturedPath, nil)
	defer server.Close()

	client := NewHTTPRecipeAIClient(server.URL, server.Client())
	payload := &SubstituteIngredientRequest{
		RecipeTitle:          "Greek Bowl",
		Servings:             2,
		Ingredients:          []RetrievedRecipeIngredient{{Name: "feta cheese", Quantity: 50, Unit: "gram"}},
		TargetIngredientName: "feta cheese",
		AvailableIngredients: []string{"tofu"},
		Allergies:            []string{"milk-dairy"},
	}

	response, callError := client.SubstituteRecipeIngredient(context.Background(), payload)
	if callError != nil {
		testingInstance.Fatalf("expected SubstituteRecipeIngredient to succeed, got: %v", callError)
	}
	if capturedPath != substituteIngredientEndpointPath {
		testingInstance.Errorf("expected path %q, got %q", substituteIngredientEndpointPath, capturedPath)
	}
	if response.TargetIngredient != "feta cheese" {
		testingInstance.Errorf("unexpected decoded response: %+v", response)
	}
}

// TestHTTPRecipeAIClientReturnsErrorOnNon2xxResponse verifies non-2xx status handling.
func TestHTTPRecipeAIClientReturnsErrorOnNon2xxResponse(testingInstance *testing.T) {
	server := startMockRecipeAIServer(testingInstance, http.StatusInternalServerError, `{"error":"boom"}`, nil, nil)
	defer server.Close()

	client := NewHTTPRecipeAIClient(server.URL, server.Client())
	_, callError := client.CalculateNutrition(context.Background(), &CalculateNutritionRequest{
		Ingredients: []NutritionIngredientInput{{Name: "rice", Quantity: 100, Unit: "gram"}},
		Servings:    1,
	})
	if callError == nil {
		testingInstance.Fatal("expected error for non-2xx response")
	}
}

// TestGenerateRecipeRequestJSONNeverSerializesRawUserIDOrEmail verifies PII is stripped from marshaled payloads.
func TestGenerateRecipeRequestJSONNeverSerializesRawUserIDOrEmail(testingInstance *testing.T) {
	rawUserID := "550e8400-e29b-41d4-a716-446655440001"
	rawEmail := "private.user@example.com"
	anonymousID, _ := BuildAnonymousRecipeIdentifier(rawUserID)

	payload := &GenerateRecipeRequest{
		AnonymousID:     anonymousID,
		UserProfile:     RecipeUserProfile{Age: 30, Gender: "male", ActivityLevel: "moderately_active", PrimaryGoal: "weight_loss"},
		UserPreferences: RecipeUserPreferences{CalorieTarget: 2000, Allergies: []string{"peanuts"}},
		Meal:            "dinner",
		RetrievedRecipes: []RetrievedRecipe{
			{ID: "rec-0001", Title: "Seed Bowl"},
		},
	}

	marshaled, marshalError := json.Marshal(payload)
	if marshalError != nil {
		testingInstance.Fatalf("failed to marshal generate payload: %v", marshalError)
	}

	bodyText := string(marshaled)
	if strings.Contains(bodyText, rawUserID) || strings.Contains(bodyText, rawEmail) {
		testingInstance.Errorf("marshaled payload must never expose raw user ID or email, got %q", bodyText)
	}
	if !strings.Contains(bodyText, anonymousID) {
		testingInstance.Errorf("marshaled payload must contain the SHA-256 anonymous_id, got %q", bodyText)
	}
}

// TestNewHTTPRecipeAIClientDefaultsToNoClientLevelTimeout verifies the shared client no longer imposes a
// blanket 30s Timeout, so the per-request context deadline controls each endpoint (including 120s generate).
func TestNewHTTPRecipeAIClientDefaultsToNoClientLevelTimeout(testingInstance *testing.T) {
	client := NewHTTPRecipeAIClient("", nil)
	if client.httpClient == nil {
		testingInstance.Fatal("expected a non-nil default http client")
	}
	if client.httpClient.Timeout != 0 {
		testingInstance.Errorf("expected shared client Timeout 0 so per-request context controls, got %s", client.httpClient.Timeout)
	}
}

// TestHTTPRecipeAIClientAppliesPerEndpointContextTimeouts verifies CalculateNutrition uses ~30s,
// SubstituteRecipeIngredient uses ~60s, and GenerateCustomRecipe uses ~120s via request context deadlines.
func TestHTTPRecipeAIClientAppliesPerEndpointContextTimeouts(testingInstance *testing.T) {
	deadlineRemainingChannel := make(chan time.Duration, 8)
	mockTransport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if deadline, hasDeadline := request.Context().Deadline(); hasDeadline {
			deadlineRemainingChannel <- time.Until(deadline)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"servings":1}`)),
		}, nil
	})

	client := NewHTTPRecipeAIClient("http://py-ai.test", &http.Client{Transport: mockTransport})

	assertDeadlineCloseTo := func(expectedTimeout time.Duration) {
		testingInstance.Helper()
		remaining := <-deadlineRemainingChannel
		tolerance := time.Second
		if remaining < expectedTimeout-tolerance || remaining > expectedTimeout+tolerance {
			testingInstance.Errorf("expected request context deadline remaining near %s, got %s", expectedTimeout, remaining)
		}
	}

	_, _ = client.CalculateNutrition(context.Background(), &CalculateNutritionRequest{
		Ingredients: []NutritionIngredientInput{{Name: "rice", Quantity: 100, Unit: "gram"}},
		Servings:    1,
	})
	assertDeadlineCloseTo(defaultCalculateNutritionHTTPTimeout)

	_, _ = client.SubstituteRecipeIngredient(context.Background(), &SubstituteIngredientRequest{
		RecipeTitle:          "Bowl",
		Servings:             1,
		Ingredients:          []RetrievedRecipeIngredient{{Name: "feta cheese", Quantity: 50, Unit: "gram"}},
		TargetIngredientName: "feta cheese",
	})
	assertDeadlineCloseTo(defaultSubstituteIngredientHTTPTimeout)

	_, _ = client.GenerateCustomRecipe(context.Background(), &GenerateRecipeRequest{
		Meal:           "dinner",
		VariationCount: 1,
	})
	assertDeadlineCloseTo(defaultGenerateRecipeHTTPTimeout)
}

// roundTripFunc adapts a standalone function into an http.RoundTripper for deterministic transport tests.
type roundTripFunc func(request *http.Request) (*http.Response, error)

// RoundTrip invokes the wrapped transport function.
func (roundTrip roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
}
