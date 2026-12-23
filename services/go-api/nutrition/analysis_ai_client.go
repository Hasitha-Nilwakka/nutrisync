// This file provides the PII-free outbound HTTP client for Slice 2C nutritional analysis insights:
// POST ${PY_AI_URL}/api/v1/nutrition/analysis/insights (60s timeout).
// Request payloads use snake_case with a SHA-256("nutrisync-anon:" + userID) anonymous_id and never
// carry raw user IDs, emails, session IDs, or IP addresses.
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
	analyzeNutritionInsightsEndpointPath = "/api/v1/nutrition/analysis/insights"
	defaultNutritionInsightsHTTPTimeout  = 60 * time.Second
)

// DailyNutritionLog represents one day's aggregated calorie, macro, and optional micronutrient intake
// sent to py-ai POST /api/v1/nutrition/analysis/insights (snake_case).
type DailyNutritionLog struct {
	Date           string             `json:"date"`
	Calories       float64            `json:"calories"`
	Protein        float64            `json:"protein"`
	Carbs          float64            `json:"carbs"`
	Fats           float64            `json:"fats"`
	Micronutrients map[string]float64 `json:"micronutrients,omitempty"`
}

// AnalyzeNutritionInsightsRequest is the anonymized snake_case payload for
// POST /api/v1/nutrition/analysis/insights.
type AnalyzeNutritionInsightsRequest struct {
	AnonymousID          string               `json:"anonymous_id"`
	PrimaryGoal          string               `json:"primary_goal"`
	CalorieTarget        float64              `json:"calorie_target"`
	MacronutrientTargets MacronutrientTargets `json:"macronutrient_targets"`
	Allergies            []string             `json:"allergies"`
	DietaryPreferences   []string             `json:"dietary_preferences"`
	MedicalConditions    string               `json:"medical_conditions"`
	DailyLogs            []DailyNutritionLog  `json:"daily_logs"`
	AllowAIProcessing    bool                 `json:"allow_ai_processing"`
}

// DailyNutritionBreakdown represents one day's calorie intake vs target with status color.
type DailyNutritionBreakdown struct {
	Date             string  `json:"date"`
	Calories         float64 `json:"calories"`
	DeficitOrSurplus float64 `json:"deficitOrSurplus"`
	StatusColor      string  `json:"statusColor"`
}

// MicronutrientCoverage represents Q3 micronutrient RDA coverage, deficiencies, and excess nutrients.
type MicronutrientCoverage struct {
	Percentage   float64  `json:"percentage"`
	Deficiencies []string `json:"deficiencies"`
	Excess       []string `json:"excess"`
}

// NutritionHighlightsSummary represents AI-generated or deterministic period highlights.
type NutritionHighlightsSummary struct {
	Achievements         []string `json:"achievements"`
	Concerns             []string `json:"concerns"`
	MacroBalanceAnalysis string   `json:"macroBalanceAnalysis"`
}

// NutritionImprovementSuggestions contains all five required improvement suggestion categories.
type NutritionImprovementSuggestions struct {
	FoodRecommendations      []string `json:"foodRecommendations"`
	MealTimingAdjustments    []string `json:"mealTimingAdjustments"`
	PortionSizeModifications []string `json:"portionSizeModifications"`
	AlternativeIngredients   []string `json:"alternativeIngredients"`
	WeeklyPlanOptimizations  []string `json:"weeklyPlanOptimizations"`
}

// AnalyzeNutritionInsightsResponse is the camelCase response returned by py-ai or deterministic fallback
// for POST /api/v1/nutrition/analysis/insights.
type AnalyzeNutritionInsightsResponse struct {
	PeriodDays              int                             `json:"periodDays"`
	AverageCalories         float64                         `json:"averageCalories"`
	AverageProtein          float64                         `json:"averageProtein"`
	AverageCarbs            float64                         `json:"averageCarbs"`
	AverageFats             float64                         `json:"averageFats"`
	AverageDeficitOrSurplus float64                         `json:"averageDeficitOrSurplus"`
	MacroTargetPercentages  map[string]float64              `json:"macroTargetPercentages"`
	OverallStatusColor      string                          `json:"overallStatusColor"`
	DailyBreakdown          []DailyNutritionBreakdown       `json:"dailyBreakdown"`
	MicronutrientCoverage   *MicronutrientCoverage          `json:"micronutrientCoverage,omitempty"`
	HighlightsSummary       NutritionHighlightsSummary      `json:"highlightsSummary"`
	ImprovementSuggestions  NutritionImprovementSuggestions `json:"improvementSuggestions"`
	ModelUsed               string                          `json:"modelUsed"`
	FallbackUsed            bool                            `json:"fallbackUsed"`
	FallbackReason          *string                         `json:"fallbackReason,omitempty"`
}

// NutritionAnalysisAIClient defines the contract for requesting nutritional analysis insights from py-ai.
type NutritionAnalysisAIClient interface {
	AnalyzeNutritionInsights(
		ctx context.Context,
		payload *AnalyzeNutritionInsightsRequest,
	) (*AnalyzeNutritionInsightsResponse, error)
}

// HTTPNutritionAnalysisAIClient implements NutritionAnalysisAIClient over HTTP against py-ai.
type HTTPNutritionAnalysisAIClient struct {
	baseURL    string
	httpClient *http.Client
}

// NewHTTPNutritionAnalysisAIClient constructs an HTTPNutritionAnalysisAIClient using baseURL
// (falling back to PY_AI_URL or http://localhost:8000 when blank) with a 60s timeout.
func NewHTTPNutritionAnalysisAIClient(baseURL string, httpClient *http.Client) *HTTPNutritionAnalysisAIClient {
	resolvedBaseURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if resolvedBaseURL == "" {
		resolvedBaseURL = strings.TrimRight(strings.TrimSpace(os.Getenv("PY_AI_URL")), "/")
	}
	if resolvedBaseURL == "" {
		resolvedBaseURL = defaultPyAINutritionBaseURL
	}

	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultNutritionInsightsHTTPTimeout}
	}

	return &HTTPNutritionAnalysisAIClient{
		baseURL:    resolvedBaseURL,
		httpClient: httpClient,
	}
}

// BuildAnonymousNutritionAnalysisIdentifier returns the SHA-256 hex digest of "nutrisync-anon:" + userID.
func BuildAnonymousNutritionAnalysisIdentifier(userID string) (string, error) {
	return BuildAnonymousRecipeIdentifier(userID)
}

// AnalyzeNutritionInsights sends a POST request to ${PY_AI_URL}/api/v1/nutrition/analysis/insights
// with an anonymized payload and decodes the camelCase insights response.
func (client *HTTPNutritionAnalysisAIClient) AnalyzeNutritionInsights(
	ctx context.Context,
	payload *AnalyzeNutritionInsightsRequest,
) (*AnalyzeNutritionInsightsResponse, error) {
	if client == nil {
		return nil, errors.New("nutrition analysis AI client must not be nil")
	}
	if payload == nil {
		return nil, errors.New("nutrition analysis insights payload must not be nil")
	}

	requestBodyBytes, marshalError := json.Marshal(payload)
	if marshalError != nil {
		return nil, marshalError
	}

	endpointURL := strings.TrimRight(client.baseURL, "/") + analyzeNutritionInsightsEndpointPath
	httpRequest, requestBuildError := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		endpointURL,
		bytes.NewReader(requestBodyBytes),
	)
	if requestBuildError != nil {
		return nil, requestBuildError
	}
	httpRequest.Header.Set("Content-Type", "application/json")

	activeHTTPClient := client.httpClient
	if activeHTTPClient == nil {
		activeHTTPClient = &http.Client{Timeout: defaultNutritionInsightsHTTPTimeout}
	}

	httpResponse, requestExecutionError := activeHTTPClient.Do(httpRequest)
	if requestExecutionError != nil {
		return nil, requestExecutionError
	}
	defer httpResponse.Body.Close()

	if httpResponse.StatusCode < http.StatusOK || httpResponse.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("py-ai nutrition analysis insights endpoint returned HTTP status %d", httpResponse.StatusCode)
	}

	var parsedResponse AnalyzeNutritionInsightsResponse
	if decodeError := json.NewDecoder(httpResponse.Body).Decode(&parsedResponse); decodeError != nil {
		return nil, decodeError
	}

	EnsureNonNilNutritionInsightsResponseCollections(&parsedResponse)
	return &parsedResponse, nil
}

// EnsureNonNilNutritionInsightsResponseCollections guarantees required slices and maps never serialize as null.
func EnsureNonNilNutritionInsightsResponseCollections(response *AnalyzeNutritionInsightsResponse) {
	if response == nil {
		return
	}
	if response.MacroTargetPercentages == nil {
		response.MacroTargetPercentages = map[string]float64{}
	}
	if response.DailyBreakdown == nil {
		response.DailyBreakdown = []DailyNutritionBreakdown{}
	}
	if response.HighlightsSummary.Achievements == nil {
		response.HighlightsSummary.Achievements = []string{}
	}
	if response.HighlightsSummary.Concerns == nil {
		response.HighlightsSummary.Concerns = []string{}
	}
	if response.ImprovementSuggestions.FoodRecommendations == nil {
		response.ImprovementSuggestions.FoodRecommendations = []string{}
	}
	if response.ImprovementSuggestions.MealTimingAdjustments == nil {
		response.ImprovementSuggestions.MealTimingAdjustments = []string{}
	}
	if response.ImprovementSuggestions.PortionSizeModifications == nil {
		response.ImprovementSuggestions.PortionSizeModifications = []string{}
	}
	if response.ImprovementSuggestions.AlternativeIngredients == nil {
		response.ImprovementSuggestions.AlternativeIngredients = []string{}
	}
	if response.ImprovementSuggestions.WeeklyPlanOptimizations == nil {
		response.ImprovementSuggestions.WeeklyPlanOptimizations = []string{}
	}
	if response.MicronutrientCoverage != nil {
		if response.MicronutrientCoverage.Deficiencies == nil {
			response.MicronutrientCoverage.Deficiencies = []string{}
		}
		if response.MicronutrientCoverage.Excess == nil {
			response.MicronutrientCoverage.Excess = []string{}
		}
	}
}
