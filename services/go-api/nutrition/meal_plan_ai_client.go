// This file provides the PII-free outbound HTTP client for the Part 2 meal plan AI endpoints:
// POST /api/v1/nutrition/meal-plans/generate (120s timeout) and
// POST /api/v1/nutrition/meal-plans/regenerate-meal (90s timeout).
// Every payload uses the SHA-256("nutrisync-anon:" + userID) anonymous_id and resolves every
// ingredient unit to the canonical "gram"/"milliliter" values supplied by the ingredient catalog.
package nutrition

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	generateMealPlanEndpointPath   = "/api/v1/nutrition/meal-plans/generate"
	regenerateMealSlotEndpointPath = "/api/v1/nutrition/meal-plans/regenerate-meal"

	defaultGenerateMealPlanHTTPTimeout   = 120 * time.Second
	defaultRegenerateMealSlotHTTPTimeout = 90 * time.Second
)

// GenerateMealPlanRequest is the anonymized snake_case payload for POST /api/v1/nutrition/meal-plans/generate.
type GenerateMealPlanRequest struct {
	AnonymousID              string                   `json:"anonymous_id"`
	UserProfile              RecipeUserProfile        `json:"user_profile"`
	UserPreferences          RecipeUserPreferences    `json:"user_preferences"`
	Duration                 string                   `json:"duration"`
	StartDate                string                   `json:"start_date"`
	RetrievedRecipes         []RetrievedRecipe        `json:"retrieved_recipes"`
	IngredientCatalog        []IngredientCatalogEntry `json:"ingredient_catalog"`
	PreferenceHistorySummary string                   `json:"preference_history_summary"`
}

// RegenerateMealRequest is the anonymized payload for POST /api/v1/nutrition/meal-plans/regenerate-meal.
type RegenerateMealRequest struct {
	UserProfile       RecipeUserProfile        `json:"user_profile"`
	UserPreferences   RecipeUserPreferences    `json:"user_preferences"`
	DayDate           string                   `json:"day_date"`
	SlotIndex         int                      `json:"slot_index"`
	MealType          string                   `json:"meal_type"`
	ScheduledTime     string                   `json:"scheduled_time"`
	TargetCalories    float64                  `json:"target_calories"`
	ExcludedRecipeIDs []string                 `json:"excluded_recipe_ids"`
	RetrievedRecipes  []RetrievedRecipe        `json:"retrieved_recipes"`
	IngredientCatalog []IngredientCatalogEntry `json:"ingredient_catalog"`
}

// GeneratedMealAlternative is one alternative meal suggestion inside a generated meal slot.
type GeneratedMealAlternative struct {
	RecipeID  string          `json:"recipeId"`
	Title     string          `json:"title"`
	Servings  float64         `json:"servings"`
	Nutrition NutritionValues `json:"nutrition"`
	Allergens []string        `json:"allergens"`
	Img       string          `json:"img"`
}

// GeneratedMealSlot is one generated meal slot with authoritative per-serving nutrition.
type GeneratedMealSlot struct {
	SlotIndex       int                              `json:"slotIndex"`
	MealType        string                           `json:"mealType"`
	ScheduledTime   string                           `json:"scheduledTime"`
	RecipeID        string                           `json:"recipeId"`
	Title           string                           `json:"title"`
	Cuisine         string                           `json:"cuisine"`
	Servings        float64                          `json:"servings"`
	Time            int                              `json:"time"`
	DifficultyLevel string                           `json:"difficultyLevel"`
	Summary         string                           `json:"summary"`
	DietaryTags     []string                         `json:"dietaryTags"`
	Allergens       []string                         `json:"allergens"`
	Img             string                           `json:"img"`
	Ingredients     []GeneratedRecipeIngredient      `json:"ingredients"`
	Preparation     []GeneratedRecipePreparationStep `json:"preparation"`
	Nutrition       NutritionValues                  `json:"nutrition"`
	Micronutrients  map[string]float64               `json:"micronutrients"`
	Alternatives    []GeneratedMealAlternative       `json:"alternatives"`
}

// GeneratedMealDay is one day of generated meals with daily totals.
type GeneratedMealDay struct {
	DayDate             string              `json:"dayDate"`
	Meals               []GeneratedMealSlot `json:"meals"`
	DailyTotals         NutritionValues     `json:"dailyTotals"`
	CalorieDeviationPct float64             `json:"calorieDeviationPct"`
	WasRefined          bool                `json:"wasRefined"`
}

// PipelineStepTrace is the observability trace for one sequential planner step.
type PipelineStepTrace struct {
	StepNumber            int     `json:"stepNumber"`
	StepName              string  `json:"stepName"`
	ModelUsed             string  `json:"modelUsed"`
	Temperature           float64 `json:"temperature"`
	TopP                  float64 `json:"topP"`
	PromptCacheHitTokens  int     `json:"promptCacheHitTokens"`
	PromptCacheMissTokens int     `json:"promptCacheMissTokens"`
	FallbackUsed          bool    `json:"fallbackUsed"`
	Summary               string  `json:"summary"`
}

// GenerateMealPlanResponse is the camelCase response from POST /api/v1/nutrition/meal-plans/generate.
type GenerateMealPlanResponse struct {
	Duration              string              `json:"duration"`
	StartDate             string              `json:"startDate"`
	EndDate               string              `json:"endDate"`
	StrategySummary       string              `json:"strategySummary"`
	Days                  []GeneratedMealDay  `json:"days"`
	PipelineSteps         []PipelineStepTrace `json:"pipelineSteps"`
	GuardrailReplacements int                 `json:"guardrailReplacements"`
	FallbackUsed          bool                `json:"fallbackUsed"`
	FallbackReason        *string             `json:"fallbackReason,omitempty"`
	EnhancedMetrics       any                 `json:"enhancedMetrics,omitempty"`
}

// MealPlanAIClient defines the contract for the two Part 2 meal plan AI endpoints.
type MealPlanAIClient interface {
	GenerateMealPlan(ctx context.Context, payload *GenerateMealPlanRequest) (*GenerateMealPlanResponse, error)
	RegenerateMealSlot(ctx context.Context, payload *RegenerateMealRequest) (*GeneratedMealSlot, error)
}

// HTTPMealPlanAIClient implements MealPlanAIClient over HTTP against py-ai.
type HTTPMealPlanAIClient struct {
	baseURL    string
	httpClient *http.Client
}

// NewHTTPMealPlanAIClient constructs an HTTPMealPlanAIClient using baseURL
// (falling back to PY_AI_URL or http://localhost:8000 when blank).
func NewHTTPMealPlanAIClient(baseURL string, httpClient *http.Client) *HTTPMealPlanAIClient {
	resolvedBaseURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if resolvedBaseURL == "" {
		resolvedBaseURL = strings.TrimRight(strings.TrimSpace(os.Getenv("PY_AI_URL")), "/")
	}
	if resolvedBaseURL == "" {
		resolvedBaseURL = defaultPyAINutritionBaseURL
	}

	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultGenerateMealPlanHTTPTimeout}
	}

	return &HTTPMealPlanAIClient{
		baseURL:    resolvedBaseURL,
		httpClient: httpClient,
	}
}

// BuildAnonymousMealPlanIdentifier returns the SHA-256 hex digest of "nutrisync-anon:" + userID.
func BuildAnonymousMealPlanIdentifier(userID string) (string, error) {
	return BuildAnonymousRecipeIdentifier(userID)
}

// NormalizeCanonicalMealPlanUnit maps gram/milliliter aliases to their canonical values and reports validity.
func NormalizeCanonicalMealPlanUnit(rawUnit string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(rawUnit)) {
	case "gram", "g":
		return "gram", true
	case "milliliter", "ml", "millilitre":
		return "milliliter", true
	default:
		return "", false
	}
}

// ResolveCanonicalMealPlanIngredientUnit resolves an ingredient's canonical unit from the catalog by ID
// first and then by case-insensitive label, falling back to the normalized requested unit when valid.
func ResolveCanonicalMealPlanIngredientUnit(
	ingredientID string,
	ingredientName string,
	requestedUnit string,
	catalog []IngredientCatalogEntry,
) string {
	trimmedID := strings.TrimSpace(ingredientID)
	if trimmedID != "" {
		for _, entry := range catalog {
			if strings.TrimSpace(entry.ID) == trimmedID {
				if normalizedUnit, valid := NormalizeCanonicalMealPlanUnit(entry.Unit); valid {
					return normalizedUnit
				}
			}
		}
	}

	normalizedName := strings.ToLower(strings.TrimSpace(ingredientName))
	if normalizedName != "" {
		for _, entry := range catalog {
			if strings.ToLower(strings.TrimSpace(entry.Label)) == normalizedName {
				if normalizedUnit, valid := NormalizeCanonicalMealPlanUnit(entry.Unit); valid {
					return normalizedUnit
				}
			}
		}
	}

	if normalizedUnit, valid := NormalizeCanonicalMealPlanUnit(requestedUnit); valid {
		return normalizedUnit
	}
	return defaultSolidIngredientUnit
}

// defaultSolidIngredientUnit is the last-resort canonical unit when neither catalog nor request supplies one.
const defaultSolidIngredientUnit = "gram"

// ResolveCanonicalUnitsForRetrievedRecipes returns a copy of recipes whose ingredient units are all
// resolved to canonical gram/milliliter values from the supplied ingredient catalog.
func ResolveCanonicalUnitsForRetrievedRecipes(
	recipes []RetrievedRecipe,
	catalog []IngredientCatalogEntry,
) []RetrievedRecipe {
	resolvedRecipes := make([]RetrievedRecipe, 0, len(recipes))
	for _, recipe := range recipes {
		resolvedIngredients := make([]RetrievedRecipeIngredient, 0, len(recipe.Ingredients))
		for _, ingredient := range recipe.Ingredients {
			ingredientID := ""
			if ingredient.ID != nil {
				ingredientID = *ingredient.ID
			}
			resolvedIngredients = append(resolvedIngredients, RetrievedRecipeIngredient{
				ID:       ingredient.ID,
				Name:     ingredient.Name,
				Quantity: ingredient.Quantity,
				Unit:     ResolveCanonicalMealPlanIngredientUnit(ingredientID, ingredient.Name, ingredient.Unit, catalog),
			})
		}
		resolvedRecipe := recipe
		resolvedRecipe.Ingredients = resolvedIngredients
		resolvedRecipes = append(resolvedRecipes, resolvedRecipe)
	}
	return resolvedRecipes
}

// GenerateMealPlan sends a POST request to /api/v1/nutrition/meal-plans/generate and decodes the response.
func (client *HTTPMealPlanAIClient) GenerateMealPlan(
	ctx context.Context,
	payload *GenerateMealPlanRequest,
) (*GenerateMealPlanResponse, error) {
	if payload == nil {
		return nil, errors.New("generate meal plan payload must not be nil")
	}
	if client == nil {
		return nil, errors.New("meal plan AI client must not be nil")
	}

	payloadCopy := *payload
	payloadCopy.RetrievedRecipes = ResolveCanonicalUnitsForRetrievedRecipes(payload.RetrievedRecipes, payload.IngredientCatalog)

	var parsedResponse GenerateMealPlanResponse
	if postError := client.postJSON(ctx, generateMealPlanEndpointPath, defaultGenerateMealPlanHTTPTimeout, &payloadCopy, &parsedResponse); postError != nil {
		return nil, postError
	}
	return &parsedResponse, nil
}

// RegenerateMealSlot sends a POST request to /api/v1/nutrition/meal-plans/regenerate-meal and decodes the slot.
func (client *HTTPMealPlanAIClient) RegenerateMealSlot(
	ctx context.Context,
	payload *RegenerateMealRequest,
) (*GeneratedMealSlot, error) {
	if payload == nil {
		return nil, errors.New("regenerate meal payload must not be nil")
	}
	if client == nil {
		return nil, errors.New("meal plan AI client must not be nil")
	}

	payloadCopy := *payload
	payloadCopy.RetrievedRecipes = ResolveCanonicalUnitsForRetrievedRecipes(payload.RetrievedRecipes, payload.IngredientCatalog)

	var parsedResponse GeneratedMealSlot
	if postError := client.postJSON(ctx, regenerateMealSlotEndpointPath, defaultRegenerateMealSlotHTTPTimeout, &payloadCopy, &parsedResponse); postError != nil {
		return nil, postError
	}
	return &parsedResponse, nil
}

// postJSON marshals payload, POSTs it to endpointPath with the given timeout, and decodes the JSON response.
func (client *HTTPMealPlanAIClient) postJSON(
	ctx context.Context,
	endpointPath string,
	timeout time.Duration,
	payload any,
	destination any,
) error {
	if client == nil {
		return errors.New("meal plan AI client must not be nil")
	}

	requestBodyBytes, marshalError := json.Marshal(payload)
	if marshalError != nil {
		return marshalError
	}

	endpointURL := strings.TrimRight(client.baseURL, "/") + endpointPath
	httpRequest, requestBuildError := http.NewRequestWithContext(
		ctx,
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
		activeHTTPClient = &http.Client{Timeout: timeout}
	} else if activeHTTPClient.Timeout == 0 {
		requestClientCopy := *activeHTTPClient
		requestClientCopy.Timeout = timeout
		activeHTTPClient = &requestClientCopy
	}

	httpResponse, requestExecutionError := activeHTTPClient.Do(httpRequest)
	if requestExecutionError != nil {
		return requestExecutionError
	}
	defer httpResponse.Body.Close()

	if httpResponse.StatusCode < http.StatusOK || httpResponse.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("py-ai meal plan endpoint returned HTTP status %d", httpResponse.StatusCode)
	}

	return json.NewDecoder(httpResponse.Body).Decode(destination)
}
