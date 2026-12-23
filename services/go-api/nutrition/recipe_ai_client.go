// This file provides the PII-free outbound HTTP client for Slice 3A recipe AI endpoints:
// POST /api/v1/nutrition/calculate (function-calling nutrition math, 30s),
// POST /api/v1/nutrition/recipes/generate (RAG recipe generation, 120s), and
// POST /api/v1/nutrition/recipes/substitute (ingredient substitution, 60s).
// All payloads use a SHA-256("nutrisync-anon:" + userID) anonymous_id and never carry raw user IDs or emails.
package nutrition

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	calculateNutritionEndpointPath   = "/api/v1/nutrition/calculate"
	generateRecipeEndpointPath       = "/api/v1/nutrition/recipes/generate"
	substituteIngredientEndpointPath = "/api/v1/nutrition/recipes/substitute"

	defaultCalculateNutritionHTTPTimeout   = 30 * time.Second
	defaultGenerateRecipeHTTPTimeout       = 120 * time.Second
	defaultSubstituteIngredientHTTPTimeout = 60 * time.Second
)

// NutritionValues represents the canonical per-100g / per-serving macronutrient and energy values (kcal, gram).
type NutritionValues struct {
	Calories float64 `json:"calories"`
	Carbs    float64 `json:"carbs"`
	Protein  float64 `json:"protein"`
	Fats     float64 `json:"fats"`
}

// NutritionIngredientInput is one ingredient line item supplied to the calculate-nutrition endpoint.
type NutritionIngredientInput struct {
	ID       *string `json:"id,omitempty"`
	Name     string  `json:"name"`
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit"`
}

// IngredientCatalogEntry is one stateless ingredient catalog entry forwarded to py-ai so py-ai stays stateless.
type IngredientCatalogEntry struct {
	ID             string             `json:"id"`
	Label          string             `json:"label"`
	Unit           string             `json:"unit"`
	Quantity       float64            `json:"quantity"`
	Allergens      []string           `json:"allergens"`
	Nutrition      NutritionValues    `json:"nutrition"`
	Micronutrients map[string]float64 `json:"micronutrients"`
}

// CalculateNutritionRequest is the snake_case payload for POST /api/v1/nutrition/calculate.
type CalculateNutritionRequest struct {
	Ingredients           []NutritionIngredientInput `json:"ingredients"`
	Servings              float64                    `json:"servings"`
	IngredientCatalog     []IngredientCatalogEntry   `json:"ingredient_catalog"`
	AllowLLMOrchestration bool                       `json:"allow_llm_orchestration"`
}

// CalculateNutritionResponse is the camelCase response from POST /api/v1/nutrition/calculate.
type CalculateNutritionResponse struct {
	Servings                 float64            `json:"servings"`
	PerServing               NutritionValues    `json:"perServing"`
	Total                    NutritionValues    `json:"total"`
	PerServingMicronutrients map[string]float64 `json:"perServingMicronutrients"`
	Allergens                []string           `json:"allergens"`
	UnmatchedIngredients     []string           `json:"unmatchedIngredients"`
	ToolCallCount            int                `json:"toolCallCount"`
	FallbackUsed             bool               `json:"fallbackUsed"`
	FallbackReason           *string            `json:"fallbackReason,omitempty"`
	ModelUsed                string             `json:"modelUsed"`
}

// RecipeUserProfile is the anonymized biometric profile for recipe generation (zero PII).
type RecipeUserProfile struct {
	BMI               float64 `json:"bmi"`
	Age               int     `json:"age"`
	Gender            string  `json:"gender"`
	ActivityLevel     string  `json:"activity_level"`
	PrimaryGoal       string  `json:"primary_goal"`
	MedicalConditions string  `json:"medical_conditions"`
	AllowAIProcessing bool    `json:"allow_ai_processing"`
}

// RecipeUserPreferences is the anonymized dietary/allergy/calorie preference block for recipe generation.
type RecipeUserPreferences struct {
	Timezone             string                `json:"timezone"`
	DietaryPreferences   []string              `json:"dietary_preferences"`
	Allergies            []string              `json:"allergies"`
	DislikedIngredients  []string              `json:"disliked_ingredients"`
	CuisinePreferences   []string              `json:"cuisine_preferences"`
	CalorieTarget        int                   `json:"calorie_target"`
	MacronutrientTargets *MacronutrientTargets `json:"macronutrient_targets,omitempty"`
	MealsPerDay          int                   `json:"meals_per_day"`
	SnacksPerDay         int                   `json:"snacks_per_day"`
	MealStructure        []string              `json:"meal_structure"`
	PreferredMealTimes   map[string]string     `json:"preferred_meal_times"`
}

// RetrievedRecipeIngredient is one ingredient line item inside a RAG-retrieved recipe.
type RetrievedRecipeIngredient struct {
	ID       *string `json:"id,omitempty"`
	Name     string  `json:"name"`
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit"`
}

// RetrievedRecipePreparationStep is one preparation step within a RAG-retrieved recipe.
type RetrievedRecipePreparationStep struct {
	Step        string   `json:"step"`
	Description string   `json:"description"`
	Ingredients []string `json:"ingredients"`
}

// RetrievedRecipe is a single RAG-retrieved candidate recipe passed into the recipe generator.
type RetrievedRecipe struct {
	ID              string                           `json:"id"`
	Title           string                           `json:"title"`
	Cuisine         string                           `json:"cuisine"`
	Meal            string                           `json:"meal"`
	Servings        float64                          `json:"servings"`
	Time            int                              `json:"time"`
	DifficultyLevel string                           `json:"difficulty_level"`
	Summary         string                           `json:"summary"`
	DietaryTags     []string                         `json:"dietary_tags"`
	Allergens       []string                         `json:"allergens"`
	Source          string                           `json:"source"`
	Img             string                           `json:"img"`
	Ingredients     []RetrievedRecipeIngredient      `json:"ingredients"`
	Preparation     []RetrievedRecipePreparationStep `json:"preparation"`
	RelevanceScore  float64                          `json:"relevance_score"`
}

// GenerateRecipeRequest is the anonymized snake_case payload for POST /api/v1/nutrition/recipes/generate.
type GenerateRecipeRequest struct {
	AnonymousID       string                   `json:"anonymous_id"`
	UserProfile       RecipeUserProfile        `json:"user_profile"`
	UserPreferences   RecipeUserPreferences    `json:"user_preferences"`
	Meal              string                   `json:"meal"`
	Cuisine           *string                  `json:"cuisine,omitempty"`
	MaxTimeMinutes    *int                     `json:"max_time_minutes,omitempty"`
	ThemePrompt       *string                  `json:"theme_prompt,omitempty"`
	VariationCount    int                      `json:"variation_count"`
	RetrievedRecipes  []RetrievedRecipe        `json:"retrieved_recipes"`
	IngredientCatalog []IngredientCatalogEntry `json:"ingredient_catalog"`
	AllowAIProcessing bool                     `json:"allow_ai_processing"`
}

// GeneratedRecipeIngredient is one ingredient line item inside a generated recipe.
type GeneratedRecipeIngredient struct {
	ID       *string `json:"id,omitempty"`
	Name     string  `json:"name"`
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit"`
}

// GeneratedRecipePreparationStep is one preparation step inside a generated recipe.
type GeneratedRecipePreparationStep struct {
	Step        string   `json:"step"`
	Description string   `json:"description"`
	Ingredients []string `json:"ingredients"`
}

// GeneratedRecipe is the canonical outbound generated recipe with authoritative per-serving nutrition.
type GeneratedRecipe struct {
	Title           string                           `json:"title"`
	Cuisine         string                           `json:"cuisine"`
	Meal            string                           `json:"meal"`
	Servings        float64                          `json:"servings"`
	Ingredients     []GeneratedRecipeIngredient      `json:"ingredients"`
	Summary         string                           `json:"summary"`
	Time            int                              `json:"time"`
	DifficultyLevel string                           `json:"difficultyLevel"`
	DietaryTags     []string                         `json:"dietaryTags"`
	Allergens       []string                         `json:"allergens"`
	Source          string                           `json:"source"`
	Img             string                           `json:"img"`
	Preparation     []GeneratedRecipePreparationStep `json:"preparation"`
	Nutrition       NutritionValues                  `json:"nutrition"`
	Micronutrients  map[string]float64               `json:"micronutrients"`
}

// GenerateRecipeResponse is the camelCase response from POST /api/v1/nutrition/recipes/generate.
type GenerateRecipeResponse struct {
	Recipe                GeneratedRecipe   `json:"recipe"`
	Variations            []GeneratedRecipe `json:"variations"`
	GuardrailReplacements int               `json:"guardrailReplacements"`
	ModelUsed             string            `json:"modelUsed"`
	FallbackUsed          bool              `json:"fallbackUsed"`
	FallbackReason        *string           `json:"fallbackReason,omitempty"`
}

// SubstituteIngredientRequest is the anonymized snake_case payload for POST /api/v1/nutrition/recipes/substitute.
type SubstituteIngredientRequest struct {
	RecipeTitle          string                      `json:"recipe_title"`
	Servings             float64                     `json:"servings"`
	Ingredients          []RetrievedRecipeIngredient `json:"ingredients"`
	TargetIngredientName string                      `json:"target_ingredient_name"`
	AvailableIngredients []string                    `json:"available_ingredients,omitempty"`
	CandidateIngredients []string                    `json:"candidate_ingredients,omitempty"`
	Allergies            []string                    `json:"allergies"`
	DietaryPreferences   []string                    `json:"dietary_preferences"`
	DislikedIngredients  []string                    `json:"disliked_ingredients"`
	IngredientCatalog    []IngredientCatalogEntry    `json:"ingredient_catalog"`
	AllowAIProcessing    bool                        `json:"allow_ai_processing"`
}

// NutritionDeltaValues is the signed macronutrient/energy difference between updated and original nutrition.
type NutritionDeltaValues struct {
	Calories float64 `json:"calories"`
	Carbs    float64 `json:"carbs"`
	Protein  float64 `json:"protein"`
	Fats     float64 `json:"fats"`
}

// IngredientSubstitute is one safe ingredient substitute with recalculated nutrition and delta.
type IngredientSubstitute struct {
	IngredientID            *string              `json:"ingredientId,omitempty"`
	Name                    string               `json:"name"`
	Quantity                float64              `json:"quantity"`
	Unit                    string               `json:"unit"`
	Reason                  string               `json:"reason"`
	UsesAvailableIngredient bool                 `json:"usesAvailableIngredient"`
	UpdatedNutrition        NutritionValues      `json:"updatedNutrition"`
	NutritionDelta          NutritionDeltaValues `json:"nutritionDelta"`
}

// SubstituteIngredientResponse is the camelCase response from POST /api/v1/nutrition/recipes/substitute.
type SubstituteIngredientResponse struct {
	TargetIngredient  string                 `json:"targetIngredient"`
	OriginalNutrition NutritionValues        `json:"originalNutrition"`
	Substitutes       []IngredientSubstitute `json:"substitutes"`
	ModelUsed         string                 `json:"modelUsed"`
	FallbackUsed      bool                   `json:"fallbackUsed"`
	FallbackReason    *string                `json:"fallbackReason,omitempty"`
}

// RecipeAIClient defines the contract for the three Slice 3A recipe AI endpoints.
type RecipeAIClient interface {
	CalculateNutrition(ctx context.Context, payload *CalculateNutritionRequest) (*CalculateNutritionResponse, error)
	GenerateCustomRecipe(ctx context.Context, payload *GenerateRecipeRequest) (*GenerateRecipeResponse, error)
	SubstituteRecipeIngredient(ctx context.Context, payload *SubstituteIngredientRequest) (*SubstituteIngredientResponse, error)
}

// HTTPRecipeAIClient implements RecipeAIClient over HTTP against py-ai.
type HTTPRecipeAIClient struct {
	baseURL    string
	httpClient *http.Client
}

// NewHTTPRecipeAIClient constructs an HTTPRecipeAIClient using baseURL
// (falling back to PY_AI_URL or http://localhost:8000 when blank).
func NewHTTPRecipeAIClient(baseURL string, httpClient *http.Client) *HTTPRecipeAIClient {
	resolvedBaseURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if resolvedBaseURL == "" {
		resolvedBaseURL = strings.TrimRight(strings.TrimSpace(os.Getenv("PY_AI_URL")), "/")
	}
	if resolvedBaseURL == "" {
		resolvedBaseURL = defaultPyAINutritionBaseURL
	}

	if httpClient == nil {
		// The shared client must not impose a blanket timeout; each endpoint controls its own
		// deadline via a per-request context in postJSON (30s calculate, 60s substitute, 120s generate).
		httpClient = &http.Client{}
	}

	return &HTTPRecipeAIClient{
		baseURL:    resolvedBaseURL,
		httpClient: httpClient,
	}
}

// BuildAnonymousRecipeIdentifier returns the SHA-256 hex digest of "nutrisync-anon:" + userID,
// ensuring raw user IDs and emails never leave go-api (ADR-0003).
func BuildAnonymousRecipeIdentifier(userID string) (string, error) {
	trimmedUserID := strings.TrimSpace(userID)
	if trimmedUserID == "" {
		return "", errors.New("user ID must not be empty")
	}
	subjectHash := sha256.Sum256([]byte(anonymizedNutritionIDSaltPrefix + trimmedUserID))
	return hex.EncodeToString(subjectHash[:]), nil
}

// CalculateNutrition sends a POST request to POST /api/v1/nutrition/calculate and decodes the response.
func (client *HTTPRecipeAIClient) CalculateNutrition(
	ctx context.Context,
	payload *CalculateNutritionRequest,
) (*CalculateNutritionResponse, error) {
	if payload == nil {
		return nil, errors.New("calculate nutrition payload must not be nil")
	}

	var parsedResponse CalculateNutritionResponse
	if err := client.postJSON(ctx, calculateNutritionEndpointPath, defaultCalculateNutritionHTTPTimeout, payload, &parsedResponse); err != nil {
		return nil, err
	}
	return &parsedResponse, nil
}

// GenerateCustomRecipe sends a POST request to POST /api/v1/nutrition/recipes/generate and decodes the response.
func (client *HTTPRecipeAIClient) GenerateCustomRecipe(
	ctx context.Context,
	payload *GenerateRecipeRequest,
) (*GenerateRecipeResponse, error) {
	if payload == nil {
		return nil, errors.New("generate recipe payload must not be nil")
	}

	var parsedResponse GenerateRecipeResponse
	if err := client.postJSON(ctx, generateRecipeEndpointPath, defaultGenerateRecipeHTTPTimeout, payload, &parsedResponse); err != nil {
		return nil, err
	}
	return &parsedResponse, nil
}

// SubstituteRecipeIngredient sends a POST request to POST /api/v1/nutrition/recipes/substitute and decodes the response.
func (client *HTTPRecipeAIClient) SubstituteRecipeIngredient(
	ctx context.Context,
	payload *SubstituteIngredientRequest,
) (*SubstituteIngredientResponse, error) {
	if payload == nil {
		return nil, errors.New("substitute ingredient payload must not be nil")
	}

	var parsedResponse SubstituteIngredientResponse
	if err := client.postJSON(ctx, substituteIngredientEndpointPath, defaultSubstituteIngredientHTTPTimeout, payload, &parsedResponse); err != nil {
		return nil, err
	}
	return &parsedResponse, nil
}

// postJSON marshals payload, POSTs it to endpointPath under the given timeout, and decodes the JSON response
// into destination. It returns a descriptive error on transport failure or any non-2xx status.
func (client *HTTPRecipeAIClient) postJSON(
	ctx context.Context,
	endpointPath string,
	timeout time.Duration,
	payload any,
	destination any,
) error {
	if client == nil {
		return errors.New("recipe AI client must not be nil")
	}

	requestBodyBytes, marshalError := json.Marshal(payload)
	if marshalError != nil {
		return marshalError
	}

	requestContext, cancelRequest := context.WithTimeout(ctx, timeout)
	defer cancelRequest()

	endpointURL := strings.TrimRight(client.baseURL, "/") + endpointPath
	httpRequest, requestBuildError := http.NewRequestWithContext(
		requestContext,
		http.MethodPost,
		endpointURL,
		bytes.NewReader(requestBodyBytes),
	)
	if requestBuildError != nil {
		return requestBuildError
	}
	httpRequest.Header.Set("Content-Type", "application/json")

	activeHTTPClient := client.httpClient
	if activeHTTPClient == nil {
		activeHTTPClient = &http.Client{}
	}

	httpResponse, requestExecutionError := activeHTTPClient.Do(httpRequest)
	if requestExecutionError != nil {
		return requestExecutionError
	}
	defer httpResponse.Body.Close()

	if httpResponse.StatusCode < http.StatusOK || httpResponse.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("py-ai recipe endpoint returned HTTP status %d", httpResponse.StatusCode)
	}

	return json.NewDecoder(httpResponse.Body).Decode(destination)
}
