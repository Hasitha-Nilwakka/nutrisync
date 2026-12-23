// This file implements the five authenticated Slice 5B nutrition analysis HTTP handlers:
// POST /api/nutrition/logs, DELETE /api/nutrition/logs/{id},
// GET /api/nutrition/analysis/daily, GET /api/nutrition/analysis/range,
// and POST /api/nutrition/analysis/insights. All reads/writes are scoped strictly to
// the authenticated session's user_id and outbound AI payloads are PII-anonymized.
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"nutrysync/go-api/auth"
	"nutrysync/go-api/health"
	"nutrysync/go-api/models"
	"nutrysync/go-api/nutrition"
	"nutrysync/go-api/repositories"
)

const (
	maximumNutritionAnalysisRequestBodyBytes = 1 << 20
	defaultNutritionInsightsDays             = 7
	minimumNutritionInsightsDays             = 1
	maximumNutritionInsightsDays             = 30
	maximumNutritionRangeDays                = 90
	defaultNutritionRangeDays                = 7
	deterministicNutritionAnalysisModelName  = "deterministic-nutrition-analysis-go"
	severeNutritionDeficitThresholdKcal      = -750.0
	maximumNutritionLogDateLookbackDays      = 365
	nutritionLogDateStorageLayout            = "2006-01-02"
)

// NutritionTargetsPayload represents daily calorie and macronutrient targets in kcal/grams.
type NutritionTargetsPayload struct {
	Calories float64 `json:"calories"`
	Protein  float64 `json:"protein"`
	Carbs    float64 `json:"carbs"`
	Fats     float64 `json:"fats"`
}

// NutritionTotalsPayload represents summed calorie and macronutrient intake in kcal/grams.
type NutritionTotalsPayload struct {
	Calories float64 `json:"calories"`
	Protein  float64 `json:"protein"`
	Carbs    float64 `json:"carbs"`
	Fats     float64 `json:"fats"`
}

// DailyNutritionMealResponse represents one logged meal with its percentage of the daily calorie target.
type DailyNutritionMealResponse struct {
	ID                   string             `json:"id"`
	MealType             string             `json:"mealType"`
	Title                string             `json:"title"`
	Calories             float64            `json:"calories"`
	Protein              float64            `json:"protein"`
	Carbs                float64            `json:"carbs"`
	Fats                 float64            `json:"fats"`
	Micronutrients       map[string]float64 `json:"micronutrients"`
	PercentOfDailyTarget float64            `json:"percentOfDailyTarget"`
	SourceEntryID        *string            `json:"sourceEntryId,omitempty"`
	LoggedAt             time.Time          `json:"loggedAt"`
}

// DailyNutritionAnalysisResponse represents GET /api/nutrition/analysis/daily data.
type DailyNutritionAnalysisResponse struct {
	Date              string                       `json:"date"`
	MinLogDate        string                       `json:"minLogDate,omitempty"`
	MaxLogDate        string                       `json:"maxLogDate,omitempty"`
	Targets           NutritionTargetsPayload      `json:"targets"`
	Totals            NutritionTotalsPayload       `json:"totals"`
	TargetPercentages NutritionTotalsPayload       `json:"targetPercentages"`
	DeficitOrSurplus  float64                      `json:"deficitOrSurplus"`
	StatusColor       string                       `json:"statusColor"`
	Micronutrients    map[string]float64           `json:"micronutrients"`
	Meals             []DailyNutritionMealResponse `json:"meals"`
}

// NutritionRangeAveragesPayload represents period averages across logged days.
type NutritionRangeAveragesPayload struct {
	Calories         float64 `json:"calories"`
	Protein          float64 `json:"protein"`
	Carbs            float64 `json:"carbs"`
	Fats             float64 `json:"fats"`
	DeficitOrSurplus float64 `json:"deficitOrSurplus"`
}

// NutritionDailyTrendPoint represents one date in the range analysis dailyTrend array.
type NutritionDailyTrendPoint struct {
	Date             string  `json:"date"`
	Calories         float64 `json:"calories"`
	CalorieTarget    float64 `json:"calorieTarget"`
	DeficitOrSurplus float64 `json:"deficitOrSurplus"`
	StatusColor      string  `json:"statusColor"`
	Protein          float64 `json:"protein"`
	Carbs            float64 `json:"carbs"`
	Fats             float64 `json:"fats"`
}

// NutritionRangeAnalysisResponse represents GET /api/nutrition/analysis/range data.
type NutritionRangeAnalysisResponse struct {
	StartDate          string                        `json:"startDate"`
	EndDate            string                        `json:"endDate"`
	Targets            NutritionTargetsPayload       `json:"targets"`
	DaysLogged         int                           `json:"daysLogged"`
	Averages           NutritionRangeAveragesPayload `json:"averages"`
	OverallStatusColor string                        `json:"overallStatusColor"`
	DailyTrend         []NutritionDailyTrendPoint    `json:"dailyTrend"`
}

// CreateNutritionLogRequestPayload represents the request body accepted by POST /api/nutrition/logs.
// It accepts either manual macro/meal fields or a mealPlanEntryId sourced from a user-owned MealPlanEntry.
type CreateNutritionLogRequestPayload struct {
	LogDate         string             `json:"logDate"`
	MealType        string             `json:"mealType"`
	Title           string             `json:"title"`
	Calories        float64            `json:"calories"`
	Protein         float64            `json:"protein"`
	Carbs           float64            `json:"carbs"`
	Fats            float64            `json:"fats"`
	Micronutrients  map[string]float64 `json:"micronutrients,omitempty"`
	MealPlanEntryID string             `json:"mealPlanEntryId,omitempty"`
}

// AnalyzeNutritionInsightsHandlerRequestPayload represents the optional body for POST /api/nutrition/analysis/insights.
type AnalyzeNutritionInsightsHandlerRequestPayload struct {
	Days int `json:"days"`
}

// NutritionAnalysisHandler coordinates authenticated nutrition log and analysis endpoints.
type NutritionAnalysisHandler struct {
	nutritionLogRepository        repositories.NutritionLogRepository
	nutritionPreferenceRepository repositories.NutritionPreferenceRepository
	mealPlanRepository            repositories.MealPlanRepository
	healthProfileRepository       repositories.HealthProfileRepository
	sessionRepository             repositories.UserSessionRepository
	analysisAIClient              nutrition.NutritionAnalysisAIClient
	wellnessRecalculator          func(ctx context.Context, userID string)
	jwtSecret                     string
}

// NewNutritionAnalysisHandler constructs a NutritionAnalysisHandler after validating required dependencies.
func NewNutritionAnalysisHandler(
	nutritionLogRepository repositories.NutritionLogRepository,
	nutritionPreferenceRepository repositories.NutritionPreferenceRepository,
	mealPlanRepository repositories.MealPlanRepository,
	healthProfileRepository repositories.HealthProfileRepository,
	sessionRepository repositories.UserSessionRepository,
	jwtSecret string,
	optionalAnalysisClient ...nutrition.NutritionAnalysisAIClient,
) (*NutritionAnalysisHandler, error) {
	if nutritionLogRepository == nil {
		return nil, errors.New("nutrition log repository must not be nil")
	}
	if sessionRepository == nil {
		return nil, errors.New("session repository must not be nil")
	}
	trimmedJWTSecret := strings.TrimSpace(jwtSecret)
	if trimmedJWTSecret == "" {
		return nil, errors.New("JWT secret must not be empty")
	}

	var configuredAnalysisClient nutrition.NutritionAnalysisAIClient
	if len(optionalAnalysisClient) > 0 && optionalAnalysisClient[0] != nil {
		configuredAnalysisClient = optionalAnalysisClient[0]
	} else {
		configuredAnalysisClient = nutrition.NewHTTPNutritionAnalysisAIClient("", nil)
	}

	return &NutritionAnalysisHandler{
		nutritionLogRepository:        nutritionLogRepository,
		nutritionPreferenceRepository: nutritionPreferenceRepository,
		mealPlanRepository:            mealPlanRepository,
		healthProfileRepository:       healthProfileRepository,
		sessionRepository:             sessionRepository,
		analysisAIClient:              configuredAnalysisClient,
		jwtSecret:                     trimmedJWTSecret,
	}, nil
}

// SetAnalysisAIClient overrides the py-ai nutrition analysis client (ignoring nil values).
func (handler *NutritionAnalysisHandler) SetAnalysisAIClient(analysisClient nutrition.NutritionAnalysisAIClient) {
	if analysisClient != nil {
		handler.analysisAIClient = analysisClient
	}
}

// SetWellnessRecalculator configures an optional callback invoked after a nutrition log is created
// or deleted so the user's WellnessSnapshot can be recalculated without blocking on LLM insights.
func (handler *NutritionAnalysisHandler) SetWellnessRecalculator(recalculate func(ctx context.Context, userID string)) {
	handler.wellnessRecalculator = recalculate
}

// authenticateSessionFromRequest validates the access_token cookie and returns the active models.Session.
func (handler *NutritionAnalysisHandler) authenticateSessionFromRequest(request *http.Request) (*models.Session, error) {
	accessCookie, cookieError := request.Cookie(auth.AccessTokenCookieName)
	if cookieError != nil || accessCookie == nil {
		return nil, errors.New("missing access_token cookie")
	}

	claims, verifyError := auth.VerifyAndParseAccessToken(accessCookie.Value, handler.jwtSecret)
	if verifyError != nil || claims == nil {
		return nil, errors.New("invalid access_token cookie")
	}

	sessionRecord, lookupError := handler.sessionRepository.FindSessionByID(request.Context(), claims.SessionID)
	currentTimeUTC := time.Now().UTC()
	if lookupError != nil ||
		sessionRecord == nil ||
		sessionRecord.UserID != claims.Subject ||
		!isSessionActiveAt(sessionRecord, currentTimeUTC) {
		return nil, errors.New("expired or revoked session")
	}
	if touchError := handler.sessionRepository.TouchSessionActivity(request.Context(), sessionRecord.ID, currentTimeUTC); touchError != nil {
		return nil, errors.New("failed to update session activity")
	}

	return sessionRecord, nil
}

// parseNutritionISO8601Date validates a strict ISO 8601 YYYY-MM-DD date string.
func parseNutritionISO8601Date(rawDate string) (string, time.Time, error) {
	trimmedDate := strings.TrimSpace(rawDate)
	if trimmedDate == "" {
		return "", time.Time{}, errors.New("date must not be blank")
	}
	parsedDate, parseError := time.Parse("2006-01-02", trimmedDate)
	if parseError != nil {
		return "", time.Time{}, parseError
	}
	return trimmedDate, parsedDate.UTC(), nil
}

// todayUTCDateString returns today's UTC date formatted as ISO 8601 YYYY-MM-DD.
func todayUTCDateString() string {
	return time.Now().UTC().Format("2006-01-02")
}

// resolveUserNutritionLocation returns the user's saved valid IANA timezone location or UTC.
func resolveUserNutritionLocation(preference *models.NutritionPreference) *time.Location {
	if preference == nil {
		return time.UTC
	}
	trimmedTimezone := strings.TrimSpace(preference.Timezone)
	if trimmedTimezone == "" || strings.EqualFold(trimmedTimezone, "Local") {
		return time.UTC
	}
	location, locationError := time.LoadLocation(trimmedTimezone)
	if locationError != nil || location == nil {
		return time.UTC
	}
	return location
}

// resolveUserNutritionLogDateBounds returns the minimum and maximum ISO 8601 dates a user may log meals for,
// using the user's local timezone and account registration date (or health profile creation date / 365-day fallback).
func (handler *NutritionAnalysisHandler) resolveUserNutritionLogDateBounds(
	ctx context.Context,
	sessionRecord *models.Session,
	preferenceRepository repositories.NutritionPreferenceRepository,
) (string, string) {
	location := time.UTC
	if preferenceRepository != nil && sessionRecord != nil {
		preferenceRecord, preferenceError := preferenceRepository.FindNutritionPreferenceByUserID(ctx, sessionRecord.UserID)
		if preferenceError == nil {
			location = resolveUserNutritionLocation(preferenceRecord)
		}
	}

	nowInLocation := time.Now().In(location)
	maxDate := nowInLocation.Format(nutritionLogDateStorageLayout)

	var registrationTime time.Time
	if sessionRecord != nil {
		registrationTime = sessionRecord.User.CreatedAt
		if registrationTime.IsZero() && handler.healthProfileRepository != nil {
			profileRecord, profileError := handler.healthProfileRepository.FindHealthProfileByUserID(ctx, sessionRecord.UserID)
			if profileError == nil && profileRecord != nil {
				registrationTime = profileRecord.CreatedAt
			}
		}
		if registrationTime.IsZero() && sessionRecord.User.HealthProfile != nil {
			registrationTime = sessionRecord.User.HealthProfile.CreatedAt
		}
	}

	if registrationTime.IsZero() {
		minDate := nowInLocation.AddDate(0, 0, -maximumNutritionLogDateLookbackDays).Format(nutritionLogDateStorageLayout)
		return minDate, maxDate
	}
	return registrationTime.In(location).Format(nutritionLogDateStorageLayout), maxDate
}

// parseNutritionMicronutrientsJSON decodes a MicronutrientsJSON string into a non-nil float map.
func parseNutritionMicronutrientsJSON(rawJSON string) map[string]float64 {
	if strings.TrimSpace(rawJSON) == "" {
		return map[string]float64{}
	}
	var decoded map[string]float64
	if unmarshalError := json.Unmarshal([]byte(rawJSON), &decoded); unmarshalError != nil || decoded == nil {
		return map[string]float64{}
	}
	return decoded
}

// marshalNutritionMicronutrientsJSON encodes a micronutrient map as JSON (non-nil default "{}").
func marshalNutritionMicronutrientsJSON(micronutrients map[string]float64) string {
	if micronutrients == nil {
		micronutrients = map[string]float64{}
	}
	encodedBytes, marshalError := json.Marshal(micronutrients)
	if marshalError != nil {
		return "{}"
	}
	return string(encodedBytes)
}

// resolveNutritionTargetsFromPreferenceAndProfile computes daily targets from a saved NutritionPreference
// or falls back deterministically to Go Mifflin-St Jeor defaults derived from the HealthProfile.
func resolveNutritionTargetsFromPreferenceAndProfile(
	preference *models.NutritionPreference,
	profile *models.HealthProfile,
) NutritionTargetsPayload {
	if preference != nil && preference.CalorieTargetKcal > 0 {
		return NutritionTargetsPayload{
			Calories: float64(preference.CalorieTargetKcal),
			Protein:  float64(preference.ProteinTargetG),
			Carbs:    float64(preference.CarbsTargetG),
			Fats:     float64(preference.FatsTargetG),
		}
	}

	var dietaryPreferences []string
	timezone := "UTC"
	if preference != nil {
		dietaryPreferences = unmarshalStringSliceJSON(preference.DietaryPreferencesJSON)
		if trimmedTimezone := strings.TrimSpace(preference.Timezone); trimmedTimezone != "" {
			timezone = trimmedTimezone
		}
	} else if profile != nil {
		dietaryPreferences, _ = nutrition.NormalizeHealthProfileDietaryAndAllergySlugs(
			profile.DietaryPreferencesJSON,
			profile.DietaryRestrictionsJSON,
		)
	}

	defaults := nutrition.CalculateDeterministicNutritionDefaults(profile, dietaryPreferences, timezone, true)
	return NutritionTargetsPayload{
		Calories: float64(defaults.CalorieTarget),
		Protein:  float64(defaults.MacronutrientTargets.Protein),
		Carbs:    float64(defaults.MacronutrientTargets.Carbs),
		Fats:     float64(defaults.MacronutrientTargets.Fats),
	}
}

// loadNutritionAnalysisUserContext fetches the user's optional NutritionPreference and HealthProfile.
func loadNutritionAnalysisUserContext(
	ctx context.Context,
	userID string,
	preferenceRepository repositories.NutritionPreferenceRepository,
	healthProfileRepository repositories.HealthProfileRepository,
) (*models.NutritionPreference, *models.HealthProfile, error) {
	var preferenceRecord *models.NutritionPreference
	if preferenceRepository != nil {
		loadedPreference, preferenceError := preferenceRepository.FindNutritionPreferenceByUserID(ctx, userID)
		if preferenceError != nil {
			return nil, nil, preferenceError
		}
		preferenceRecord = loadedPreference
	}

	var profileRecord *models.HealthProfile
	if healthProfileRepository != nil {
		loadedProfile, profileError := healthProfileRepository.FindHealthProfileByUserID(ctx, userID)
		if profileError != nil {
			return nil, nil, profileError
		}
		profileRecord = loadedProfile
	}
	return preferenceRecord, profileRecord, nil
}

// computeNutritionCalorieStatusColor returns green/ yellow/ red based on Python parity thresholds:
// <=10% green, <=20% yellow, >20% or deficit < -750 kcal red.
func computeNutritionCalorieStatusColor(deficitOrSurplus float64, calorieTarget float64) string {
	if calorieTarget <= 0 {
		return "green"
	}
	absolutePercent := math.Abs((deficitOrSurplus / calorieTarget) * 100.0)
	if deficitOrSurplus < severeNutritionDeficitThresholdKcal || absolutePercent > 20.0 {
		return "red"
	}
	if absolutePercent > 10.0 {
		return "yellow"
	}
	return "green"
}

// computeNutritionTargetPercentage returns percentage of target rounded to two decimals (0 when target <= 0).
func computeNutritionTargetPercentage(actual float64, target float64) float64 {
	if target <= 0 {
		return 0
	}
	return roundToTwoDecimalPlaces((actual / target) * 100.0)
}

// nutritionDailyAggregate holds raw summed totals and micronutrients for one ISO 8601 date.
type nutritionDailyAggregate struct {
	totals         NutritionTotalsPayload
	micronutrients map[string]float64
}

// aggregateNutritionLogsByDate groups logs by LogDate and sums calories, macros, and micronutrients.
func aggregateNutritionLogsByDate(logs []models.NutritionLog) map[string]nutritionDailyAggregate {
	aggregates := make(map[string]nutritionDailyAggregate)
	for _, logRecord := range logs {
		dateKey := strings.TrimSpace(logRecord.LogDate)
		if dateKey == "" {
			continue
		}
		aggregate, exists := aggregates[dateKey]
		if !exists {
			aggregate = nutritionDailyAggregate{
				micronutrients: map[string]float64{},
			}
		}
		aggregate.totals.Calories += logRecord.CaloriesKcal
		aggregate.totals.Protein += logRecord.ProteinG
		aggregate.totals.Carbs += logRecord.CarbsG
		aggregate.totals.Fats += logRecord.FatsG
		for nutrientKey, amount := range parseNutritionMicronutrientsJSON(logRecord.MicronutrientsJSON) {
			aggregate.micronutrients[nutrientKey] += amount
		}
		aggregates[dateKey] = aggregate
	}
	return aggregates
}

// buildDailyNutritionAnalysisResponse computes the full daily analysis response for a date.
func buildDailyNutritionAnalysisResponse(
	dateText string,
	targets NutritionTargetsPayload,
	logs []models.NutritionLog,
) DailyNutritionAnalysisResponse {
	aggregates := aggregateNutritionLogsByDate(logs)
	var dayAggregate nutritionDailyAggregate
	if found, exists := aggregates[dateText]; exists {
		dayAggregate = found
	} else {
		dayAggregate.micronutrients = map[string]float64{}
	}

	micronutrients := map[string]float64{}
	for nutrientKey, amount := range dayAggregate.micronutrients {
		micronutrients[nutrientKey] = roundToTwoDecimalPlaces(amount)
	}

	totals := NutritionTotalsPayload{
		Calories: roundToTwoDecimalPlaces(dayAggregate.totals.Calories),
		Protein:  roundToTwoDecimalPlaces(dayAggregate.totals.Protein),
		Carbs:    roundToTwoDecimalPlaces(dayAggregate.totals.Carbs),
		Fats:     roundToTwoDecimalPlaces(dayAggregate.totals.Fats),
	}
	deficitOrSurplus := roundToTwoDecimalPlaces(totals.Calories - targets.Calories)

	meals := make([]DailyNutritionMealResponse, 0, len(logs))
	for _, logRecord := range logs {
		meals = append(meals, DailyNutritionMealResponse{
			ID:                   logRecord.ID,
			MealType:             logRecord.MealType,
			Title:                logRecord.Title,
			Calories:             roundToTwoDecimalPlaces(logRecord.CaloriesKcal),
			Protein:              roundToTwoDecimalPlaces(logRecord.ProteinG),
			Carbs:                roundToTwoDecimalPlaces(logRecord.CarbsG),
			Fats:                 roundToTwoDecimalPlaces(logRecord.FatsG),
			Micronutrients:       parseNutritionMicronutrientsJSON(logRecord.MicronutrientsJSON),
			PercentOfDailyTarget: computeNutritionTargetPercentage(logRecord.CaloriesKcal, targets.Calories),
			SourceEntryID:        logRecord.SourceEntryID,
			LoggedAt:             logRecord.LoggedAt,
		})
	}

	return DailyNutritionAnalysisResponse{
		Date:    dateText,
		Targets: targets,
		Totals:  totals,
		TargetPercentages: NutritionTotalsPayload{
			Calories: computeNutritionTargetPercentage(totals.Calories, targets.Calories),
			Protein:  computeNutritionTargetPercentage(totals.Protein, targets.Protein),
			Carbs:    computeNutritionTargetPercentage(totals.Carbs, targets.Carbs),
			Fats:     computeNutritionTargetPercentage(totals.Fats, targets.Fats),
		},
		DeficitOrSurplus: deficitOrSurplus,
		StatusColor:      computeNutritionCalorieStatusColor(deficitOrSurplus, targets.Calories),
		Micronutrients:   micronutrients,
		Meals:            meals,
	}
}

// computeRollingAnonymizedNutritionSummary aggregates distinct logged days within [startDate, endDate]
// into an ADR-0006 AnonymizedNutritionSummary against the user's preference or deterministic targets.
func computeRollingAnonymizedNutritionSummary(
	ctx context.Context,
	userID string,
	nutritionLogRepository repositories.NutritionLogRepository,
	nutritionPreferenceRepository repositories.NutritionPreferenceRepository,
	profile *models.HealthProfile,
	startDate string,
	endDate string,
) (*health.AnonymizedNutritionSummary, error) {
	if nutritionLogRepository == nil {
		return nil, nil
	}

	var preferenceRecord *models.NutritionPreference
	if nutritionPreferenceRepository != nil {
		loadedPreference, preferenceError := nutritionPreferenceRepository.FindNutritionPreferenceByUserID(ctx, userID)
		if preferenceError != nil {
			return nil, preferenceError
		}
		preferenceRecord = loadedPreference
	}

	logs, listError := nutritionLogRepository.ListNutritionLogsByUserAndDateRange(ctx, userID, startDate, endDate)
	if listError != nil {
		return nil, listError
	}

	aggregates := aggregateNutritionLogsByDate(logs)
	targets := resolveNutritionTargetsFromPreferenceAndProfile(preferenceRecord, profile)
	summary := &health.AnonymizedNutritionSummary{
		CalorieTarget: targets.Calories,
		ProteinTarget: targets.Protein,
		CarbsTarget:   targets.Carbs,
		FatsTarget:    targets.Fats,
		LoggedDays:    len(aggregates),
	}
	if len(aggregates) == 0 {
		return summary, nil
	}

	var totalCalories, totalProtein, totalCarbs, totalFats float64
	for _, aggregate := range aggregates {
		totalCalories += aggregate.totals.Calories
		totalProtein += aggregate.totals.Protein
		totalCarbs += aggregate.totals.Carbs
		totalFats += aggregate.totals.Fats
	}
	dayCount := float64(len(aggregates))
	summary.AverageCalories = roundToTwoDecimalPlaces(totalCalories / dayCount)
	summary.AverageProtein = roundToTwoDecimalPlaces(totalProtein / dayCount)
	summary.AverageCarbs = roundToTwoDecimalPlaces(totalCarbs / dayCount)
	summary.AverageFats = roundToTwoDecimalPlaces(totalFats / dayCount)
	return summary, nil
}

// HandleCreateNutritionLog handles POST /api/nutrition/logs for manual logs or mealPlanEntryId logs.
func (handler *NutritionAnalysisHandler) HandleCreateNutritionLog(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumNutritionAnalysisRequestBodyBytes)
	var payload CreateNutritionLogRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}

	logDateText, _, dateError := parseNutritionISO8601Date(payload.LogDate)
	if dateError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "logDate must be an ISO 8601 YYYY-MM-DD date")
		return
	}

	minLogDate, maxLogDate := handler.resolveUserNutritionLogDateBounds(
		request.Context(),
		sessionRecord,
		handler.nutritionPreferenceRepository,
	)
	if logDateText > maxLogDate {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "logDate cannot be in the future")
		return
	}
	if logDateText < minLogDate {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "logDate cannot be before your account registration date")
		return
	}

	logID, uuidError := generateRandomUUIDv4()
	if uuidError != nil || strings.TrimSpace(logID) == "" {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to create nutrition log identifier")
		return
	}
	currentTimeUTC := time.Now().UTC()
	nutritionLog := &models.NutritionLog{
		ID:       logID,
		UserID:   sessionRecord.UserID,
		LogDate:  logDateText,
		LoggedAt: currentTimeUTC,
	}

	trimmedMealPlanEntryID := strings.TrimSpace(payload.MealPlanEntryID)
	if trimmedMealPlanEntryID != "" {
		if handler.mealPlanRepository == nil {
			writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Meal plan repository is not configured")
			return
		}
		entryRecord, lookupError := handler.mealPlanRepository.FindMealPlanEntryByIDForUser(
			request.Context(),
			sessionRecord.UserID,
			"",
			trimmedMealPlanEntryID,
		)
		if lookupError != nil {
			writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan entry")
			return
		}
		if entryRecord == nil {
			writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan entry not found")
			return
		}

		servings := entryRecord.Servings
		if servings <= 0 {
			servings = 1
		}
		entryNutrition := parseMealPlanEntryNutrition(*entryRecord)
		scaledMicronutrients := map[string]float64{}
		for nutrientKey, amount := range parseNutritionMicronutrientsJSON(entryRecord.MicronutrientsJSON) {
			scaledMicronutrients[nutrientKey] = roundToTwoDecimalPlaces(amount * servings)
		}

		nutritionLog.MealType = strings.TrimSpace(entryRecord.MealType)
		nutritionLog.Title = strings.TrimSpace(entryRecord.Title)
		nutritionLog.CaloriesKcal = roundToTwoDecimalPlaces(entryNutrition.Calories * servings)
		nutritionLog.ProteinG = roundToTwoDecimalPlaces(entryNutrition.Protein * servings)
		nutritionLog.CarbsG = roundToTwoDecimalPlaces(entryNutrition.Carbs * servings)
		nutritionLog.FatsG = roundToTwoDecimalPlaces(entryNutrition.Fats * servings)
		nutritionLog.MicronutrientsJSON = marshalNutritionMicronutrientsJSON(scaledMicronutrients)
		sourceEntryID := entryRecord.ID
		nutritionLog.SourceEntryID = &sourceEntryID
	} else {
		trimmedMealType := strings.ToLower(strings.TrimSpace(payload.MealType))
		if trimmedMealType == "" {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, "mealType is required")
			return
		}
		if !isCanonicalMealType(trimmedMealType) {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, "mealType must be one of breakfast, lunch, dinner, snack")
			return
		}
		trimmedTitle := strings.TrimSpace(payload.Title)
		if trimmedTitle == "" {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, "title is required")
			return
		}
		if err := validateNonNegativeFiniteNutritionNumber(payload.Calories, "calories"); err != nil {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, err.Error())
			return
		}
		if err := validateNonNegativeFiniteNutritionNumber(payload.Protein, "protein"); err != nil {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, err.Error())
			return
		}
		if err := validateNonNegativeFiniteNutritionNumber(payload.Carbs, "carbs"); err != nil {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, err.Error())
			return
		}
		if err := validateNonNegativeFiniteNutritionNumber(payload.Fats, "fats"); err != nil {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, err.Error())
			return
		}
		for nutrientKey, amount := range payload.Micronutrients {
			if err := validateNonNegativeFiniteNutritionNumber(amount, "micronutrients."+nutrientKey); err != nil {
				writeNutritionJSONError(responseWriter, http.StatusBadRequest, err.Error())
				return
			}
		}

		nutritionLog.MealType = trimmedMealType
		nutritionLog.Title = trimmedTitle
		nutritionLog.CaloriesKcal = roundToTwoDecimalPlaces(payload.Calories)
		nutritionLog.ProteinG = roundToTwoDecimalPlaces(payload.Protein)
		nutritionLog.CarbsG = roundToTwoDecimalPlaces(payload.Carbs)
		nutritionLog.FatsG = roundToTwoDecimalPlaces(payload.Fats)
		nutritionLog.MicronutrientsJSON = marshalNutritionMicronutrientsJSON(payload.Micronutrients)
	}

	createdLog, createError := handler.nutritionLogRepository.CreateNutritionLogForUser(request.Context(), nutritionLog)
	if createError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to save nutrition log")
		return
	}
	if handler.wellnessRecalculator != nil {
		handler.wellnessRecalculator(request.Context(), sessionRecord.UserID)
	}
	WriteJSONResponse(responseWriter, http.StatusCreated, createdLog)
}

// validateNonNegativeFiniteNutritionNumber rejects NaN, Inf, and negative numeric values.
func validateNonNegativeFiniteNutritionNumber(value float64, fieldName string) error {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return errors.New(fieldName + " must be a finite non-negative number")
	}
	return nil
}

// HandleDeleteNutritionLog handles DELETE /api/nutrition/logs/{id}.
func (handler *NutritionAnalysisHandler) HandleDeleteNutritionLog(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodDelete {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	logID := strings.TrimSpace(request.PathValue("id"))
	if logID == "" {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Nutrition log ID is required")
		return
	}

	deleted, deleteError := handler.nutritionLogRepository.DeleteNutritionLogForUser(
		request.Context(),
		sessionRecord.UserID,
		logID,
	)
	if deleteError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to delete nutrition log")
		return
	}
	if !deleted {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Nutrition log not found")
		return
	}
	if handler.wellnessRecalculator != nil {
		handler.wellnessRecalculator(request.Context(), sessionRecord.UserID)
	}
	WriteJSONResponse(responseWriter, http.StatusOK, MessageOnlyResponsePayload{Message: "Nutrition log deleted"})
}

// HandleGetDailyNutritionAnalysis handles GET /api/nutrition/analysis/daily?date=YYYY-MM-DD.
func (handler *NutritionAnalysisHandler) HandleGetDailyNutritionAnalysis(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	requestedDate := strings.TrimSpace(request.URL.Query().Get("date"))
	if requestedDate == "" {
		requestedDate = todayUTCDateString()
	}
	dateText, _, dateError := parseNutritionISO8601Date(requestedDate)
	if dateError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "date must be an ISO 8601 YYYY-MM-DD date")
		return
	}

	preferenceRecord, profileRecord, contextError := loadNutritionAnalysisUserContext(
		request.Context(),
		sessionRecord.UserID,
		handler.nutritionPreferenceRepository,
		handler.healthProfileRepository,
	)
	if contextError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load nutrition targets")
		return
	}
	targets := resolveNutritionTargetsFromPreferenceAndProfile(preferenceRecord, profileRecord)

	logs, listError := handler.nutritionLogRepository.ListNutritionLogsByUserAndDate(
		request.Context(),
		sessionRecord.UserID,
		dateText,
	)
	if listError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load nutrition logs")
		return
	}

	dailyResponse := buildDailyNutritionAnalysisResponse(dateText, targets, logs)
	minLogDate, maxLogDate := handler.resolveUserNutritionLogDateBounds(
		request.Context(),
		sessionRecord,
		handler.nutritionPreferenceRepository,
	)
	dailyResponse.MinLogDate = minLogDate
	dailyResponse.MaxLogDate = maxLogDate

	WriteJSONResponse(responseWriter, http.StatusOK, dailyResponse)
}

// HandleGetRangeNutritionAnalysis handles GET /api/nutrition/analysis/range?start=YYYY-MM-DD&end=YYYY-MM-DD.
func (handler *NutritionAnalysisHandler) HandleGetRangeNutritionAnalysis(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	todayUTC, _ := time.Parse("2006-01-02", todayUTCDateString())
	endDateText := strings.TrimSpace(request.URL.Query().Get("end"))
	resolvedEndDate := todayUTC
	if endDateText != "" {
		parsedText, parsedDate, parseError := parseNutritionISO8601Date(endDateText)
		if parseError != nil {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, "end must be an ISO 8601 YYYY-MM-DD date")
			return
		}
		endDateText = parsedText
		resolvedEndDate = parsedDate
	} else {
		endDateText = resolvedEndDate.Format("2006-01-02")
	}

	startDateText := strings.TrimSpace(request.URL.Query().Get("start"))
	resolvedStartDate := resolvedEndDate.AddDate(0, 0, -(defaultNutritionRangeDays - 1))
	if startDateText != "" {
		parsedText, parsedDate, parseError := parseNutritionISO8601Date(startDateText)
		if parseError != nil {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, "start must be an ISO 8601 YYYY-MM-DD date")
			return
		}
		startDateText = parsedText
		resolvedStartDate = parsedDate
	} else {
		startDateText = resolvedStartDate.Format("2006-01-02")
	}

	if resolvedEndDate.Before(resolvedStartDate) {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "end date must be on or after start date")
		return
	}
	rangeDayCount := int(resolvedEndDate.Sub(resolvedStartDate).Hours()/24) + 1
	if rangeDayCount > maximumNutritionRangeDays {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "date range must not exceed 90 days")
		return
	}

	preferenceRecord, profileRecord, contextError := loadNutritionAnalysisUserContext(
		request.Context(),
		sessionRecord.UserID,
		handler.nutritionPreferenceRepository,
		handler.healthProfileRepository,
	)
	if contextError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load nutrition targets")
		return
	}
	targets := resolveNutritionTargetsFromPreferenceAndProfile(preferenceRecord, profileRecord)

	logs, listError := handler.nutritionLogRepository.ListNutritionLogsByUserAndDateRange(
		request.Context(),
		sessionRecord.UserID,
		startDateText,
		endDateText,
	)
	if listError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load nutrition logs")
		return
	}
	aggregates := aggregateNutritionLogsByDate(logs)

	dailyTrend := make([]NutritionDailyTrendPoint, 0, rangeDayCount)
	var totalCalories, totalProtein, totalCarbs, totalFats float64
	daysLogged := 0
	for cursorDate := resolvedStartDate; !cursorDate.After(resolvedEndDate); cursorDate = cursorDate.AddDate(0, 0, 1) {
		dateText := cursorDate.Format("2006-01-02")
		dayAggregate, hasLogs := aggregates[dateText]
		calories := 0.0
		protein := 0.0
		carbs := 0.0
		fats := 0.0
		if hasLogs {
			daysLogged++
			calories = roundToTwoDecimalPlaces(dayAggregate.totals.Calories)
			protein = roundToTwoDecimalPlaces(dayAggregate.totals.Protein)
			carbs = roundToTwoDecimalPlaces(dayAggregate.totals.Carbs)
			fats = roundToTwoDecimalPlaces(dayAggregate.totals.Fats)
			totalCalories += dayAggregate.totals.Calories
			totalProtein += dayAggregate.totals.Protein
			totalCarbs += dayAggregate.totals.Carbs
			totalFats += dayAggregate.totals.Fats
		}
		deficitOrSurplus := roundToTwoDecimalPlaces(calories - targets.Calories)
		dailyTrend = append(dailyTrend, NutritionDailyTrendPoint{
			Date:             dateText,
			Calories:         calories,
			CalorieTarget:    targets.Calories,
			DeficitOrSurplus: deficitOrSurplus,
			StatusColor:      computeNutritionCalorieStatusColor(deficitOrSurplus, targets.Calories),
			Protein:          protein,
			Carbs:            carbs,
			Fats:             fats,
		})
	}

	averageCalories := 0.0
	averageProtein := 0.0
	averageCarbs := 0.0
	averageFats := 0.0
	averageDeficitOrSurplus := 0.0
	if daysLogged > 0 {
		dayCount := float64(daysLogged)
		averageCalories = roundToTwoDecimalPlaces(totalCalories / dayCount)
		averageProtein = roundToTwoDecimalPlaces(totalProtein / dayCount)
		averageCarbs = roundToTwoDecimalPlaces(totalCarbs / dayCount)
		averageFats = roundToTwoDecimalPlaces(totalFats / dayCount)
		averageDeficitOrSurplus = roundToTwoDecimalPlaces(averageCalories - targets.Calories)
	}

	WriteJSONResponse(responseWriter, http.StatusOK, NutritionRangeAnalysisResponse{
		StartDate:  startDateText,
		EndDate:    endDateText,
		Targets:    targets,
		DaysLogged: daysLogged,
		Averages: NutritionRangeAveragesPayload{
			Calories:         averageCalories,
			Protein:          averageProtein,
			Carbs:            averageCarbs,
			Fats:             averageFats,
			DeficitOrSurplus: averageDeficitOrSurplus,
		},
		OverallStatusColor: computeNutritionCalorieStatusColor(averageDeficitOrSurplus, targets.Calories),
		DailyTrend:         dailyTrend,
	})
}

// HandleAnalyzeNutritionInsights handles POST /api/nutrition/analysis/insights with optional {"days": 1..30}.
func (handler *NutritionAnalysisHandler) HandleAnalyzeNutritionInsights(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	var requestPayload AnalyzeNutritionInsightsHandlerRequestPayload
	if request.Body != nil {
		request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumNutritionAnalysisRequestBodyBytes)
		decodeError := json.NewDecoder(request.Body).Decode(&requestPayload)
		if decodeError != nil && !errors.Is(decodeError, io.EOF) {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
			return
		}
	}

	requestedDays := requestPayload.Days
	if requestedDays == 0 {
		requestedDays = defaultNutritionInsightsDays
	}
	if requestedDays < minimumNutritionInsightsDays || requestedDays > maximumNutritionInsightsDays {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "days must be between 1 and 30")
		return
	}

	endDate := time.Now().UTC().Truncate(24 * time.Hour)
	startDate := endDate.AddDate(0, 0, -(requestedDays - 1))
	startDateText := startDate.Format("2006-01-02")
	endDateText := endDate.Format("2006-01-02")

	preferenceRecord, profileRecord, contextError := loadNutritionAnalysisUserContext(
		request.Context(),
		sessionRecord.UserID,
		handler.nutritionPreferenceRepository,
		handler.healthProfileRepository,
	)
	if contextError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load nutrition context")
		return
	}
	targets := resolveNutritionTargetsFromPreferenceAndProfile(preferenceRecord, profileRecord)

	logs, listError := handler.nutritionLogRepository.ListNutritionLogsByUserAndDateRange(
		request.Context(),
		sessionRecord.UserID,
		startDateText,
		endDateText,
	)
	if listError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load nutrition logs")
		return
	}

	aggregates := aggregateNutritionLogsByDate(logs)
	dates := make([]string, 0, len(aggregates))
	for dateKey := range aggregates {
		dates = append(dates, dateKey)
	}
	sort.Strings(dates)

	dailyLogs := make([]nutrition.DailyNutritionLog, 0, len(dates))
	for _, dateKey := range dates {
		aggregate := aggregates[dateKey]
		var micronutrients map[string]float64
		if len(aggregate.micronutrients) > 0 {
			micronutrients = make(map[string]float64, len(aggregate.micronutrients))
			for nutrientKey, amount := range aggregate.micronutrients {
				micronutrients[nutrientKey] = roundToTwoDecimalPlaces(amount)
			}
		}
		dailyLogs = append(dailyLogs, nutrition.DailyNutritionLog{
			Date:           dateKey,
			Calories:       roundToTwoDecimalPlaces(aggregate.totals.Calories),
			Protein:        roundToTwoDecimalPlaces(aggregate.totals.Protein),
			Carbs:          roundToTwoDecimalPlaces(aggregate.totals.Carbs),
			Fats:           roundToTwoDecimalPlaces(aggregate.totals.Fats),
			Micronutrients: micronutrients,
		})
	}

	anonymousID, anonymousIDError := nutrition.BuildAnonymousNutritionAnalysisIdentifier(sessionRecord.UserID)
	if anonymousIDError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to build anonymized analysis request")
		return
	}

	primaryGoal := "maintain_weight"
	medicalConditions := ""
	dietaryPreferences, allergies := []string{}, []string{}
	allowAIProcessing := true
	if preferenceRecord != nil {
		dietaryPreferences = unmarshalStringSliceJSON(preferenceRecord.DietaryPreferencesJSON)
		allergies = unmarshalStringSliceJSON(preferenceRecord.AllergiesJSON)
	}
	if profileRecord != nil {
		if trimmedGoal := strings.TrimSpace(profileRecord.PrimaryGoal); trimmedGoal != "" {
			primaryGoal = trimmedGoal
		}
		medicalConditions = strings.TrimSpace(profileRecord.MedicalConditions)
		allowAIProcessing = profileRecord.AllowAIProcessing
		if preferenceRecord == nil {
			dietaryPreferences, allergies = nutrition.NormalizeHealthProfileDietaryAndAllergySlugs(
				profileRecord.DietaryPreferencesJSON,
				profileRecord.DietaryRestrictionsJSON,
			)
		}
	}

	analysisRequest := &nutrition.AnalyzeNutritionInsightsRequest{
		AnonymousID:   anonymousID,
		PrimaryGoal:   primaryGoal,
		CalorieTarget: targets.Calories,
		MacronutrientTargets: nutrition.MacronutrientTargets{
			Protein: int(math.Round(targets.Protein)),
			Carbs:   int(math.Round(targets.Carbs)),
			Fats:    int(math.Round(targets.Fats)),
		},
		Allergies:          allergies,
		DietaryPreferences: dietaryPreferences,
		MedicalConditions:  medicalConditions,
		DailyLogs:          dailyLogs,
		AllowAIProcessing:  allowAIProcessing,
	}

	if len(dailyLogs) == 0 {
		fallbackReason := "No nutrition logs found for the selected period; used deterministic nutrition analysis."
		WriteJSONResponse(responseWriter, http.StatusOK, buildDeterministicNutritionInsightsResponse(analysisRequest, fallbackReason))
		return
	}

	if handler.analysisAIClient != nil {
		analysisResponse, analysisError := handler.analysisAIClient.AnalyzeNutritionInsights(request.Context(), analysisRequest)
		if analysisError == nil && analysisResponse != nil {
			nutrition.EnsureNonNilNutritionInsightsResponseCollections(analysisResponse)
			WriteJSONResponse(responseWriter, http.StatusOK, analysisResponse)
			return
		}
	}

	fallbackReason := "AI nutrition analysis service unavailable; used deterministic nutrition analysis."
	WriteJSONResponse(responseWriter, http.StatusOK, buildDeterministicNutritionInsightsResponse(analysisRequest, fallbackReason))
}

// micronutrientReferenceDailyValues matches Python's STANDARD_DAILY_MICRONUTRIENT_REFERENCE_VALUES for fallback coverage.
var micronutrientReferenceDailyValues = map[string]float64{
	"vitamin_d_mcg":   15.0,
	"vitamin_b12_mcg": 2.4,
	"vitamin_c_mg":    90.0,
	"iron_mg":         14.0,
	"calcium_mg":      1000.0,
	"magnesium_mg":    400.0,
	"potassium_mg":    3400.0,
	"sodium_mg":       2300.0,
	"fiber_g":         28.0,
}

// computeFallbackMicronutrientCoverage computes fallback RDA coverage when any daily log supplies micronutrients.
func computeFallbackMicronutrientCoverage(dailyLogs []nutrition.DailyNutritionLog) *nutrition.MicronutrientCoverage {
	hasMicronutrients := false
	for _, dailyLog := range dailyLogs {
		if len(dailyLog.Micronutrients) > 0 {
			hasMicronutrients = true
			break
		}
	}
	if !hasMicronutrients || len(dailyLogs) == 0 {
		return nil
	}

	nutrientKeys := make([]string, 0, len(micronutrientReferenceDailyValues))
	for nutrientKey := range micronutrientReferenceDailyValues {
		nutrientKeys = append(nutrientKeys, nutrientKey)
	}
	sort.Strings(nutrientKeys)

	coverage := &nutrition.MicronutrientCoverage{
		Deficiencies: []string{},
		Excess:       []string{},
	}
	clampedCoverageSum := 0.0
	for _, nutrientKey := range nutrientKeys {
		referenceValue := micronutrientReferenceDailyValues[nutrientKey]
		totalAmount := 0.0
		for _, dailyLog := range dailyLogs {
			if dailyLog.Micronutrients != nil {
				totalAmount += dailyLog.Micronutrients[nutrientKey]
			}
		}
		averageAmount := totalAmount / float64(len(dailyLogs))
		coveragePercent := 0.0
		if referenceValue > 0 {
			coveragePercent = (averageAmount / referenceValue) * 100.0
		}
		clampedCoverageSum += math.Min(100.0, coveragePercent)
		if nutrientKey == "sodium_mg" {
			if coveragePercent > micronutrientSodiumExcessLimit {
				coverage.Excess = append(coverage.Excess, nutrientKey)
			}
			continue
		}
		if coveragePercent < 80.0 {
			coverage.Deficiencies = append(coverage.Deficiencies, nutrientKey)
		}
		if coveragePercent > 150.0 {
			coverage.Excess = append(coverage.Excess, nutrientKey)
		}
	}
	coverage.Percentage = roundToTwoDecimalPlaces(clampedCoverageSum / float64(len(nutrientKeys)))
	return coverage
}

// buildDeterministicNutritionInsightsResponse mirrors Python's offline fallback with zero AI dependency.
func buildDeterministicNutritionInsightsResponse(
	request *nutrition.AnalyzeNutritionInsightsRequest,
	fallbackReason string,
) *nutrition.AnalyzeNutritionInsightsResponse {
	fallbackReasonCopy := fallbackReason
	if request == nil {
		request = &nutrition.AnalyzeNutritionInsightsRequest{CalorieTarget: 2000}
	}

	response := &nutrition.AnalyzeNutritionInsightsResponse{
		PeriodDays:             len(request.DailyLogs),
		MacroTargetPercentages: map[string]float64{"protein": 0, "carbs": 0, "fats": 0},
		OverallStatusColor:     "green",
		DailyBreakdown:         []nutrition.DailyNutritionBreakdown{},
		ModelUsed:              deterministicNutritionAnalysisModelName,
		FallbackUsed:           true,
		FallbackReason:         &fallbackReasonCopy,
	}
	if response.PeriodDays <= 0 {
		response.PeriodDays = 1
	}

	if len(request.DailyLogs) == 0 {
		response.HighlightsSummary = nutrition.NutritionHighlightsSummary{
			Achievements:         []string{"No nutrition logs were recorded for this period."},
			Concerns:             []string{"Log meals to receive personalized nutrition insights."},
			MacroBalanceAnalysis: "No calorie or macronutrient intake was logged in this period.",
		}
		response.ImprovementSuggestions = nutrition.NutritionImprovementSuggestions{
			FoodRecommendations:      []string{"Log your meals consistently to build a complete nutrition picture."},
			MealTimingAdjustments:    []string{"Keep consistent meal times throughout the day."},
			PortionSizeModifications: []string{"Use consistent portion sizes aligned with your calorie target."},
			AlternativeIngredients:   []string{"Select nutrient-dense alternatives that fit your dietary preferences."},
			WeeklyPlanOptimizations:  []string{"Review your weekly nutrition plan and adjust portions gradually."},
		}
		return response
	}

	dayCount := float64(len(request.DailyLogs))
	var totalCalories, totalProtein, totalCarbs, totalFats float64
	for _, dailyLog := range request.DailyLogs {
		totalCalories += dailyLog.Calories
		totalProtein += dailyLog.Protein
		totalCarbs += dailyLog.Carbs
		totalFats += dailyLog.Fats
		deficitOrSurplus := roundToTwoDecimalPlaces(dailyLog.Calories - request.CalorieTarget)
		response.DailyBreakdown = append(response.DailyBreakdown, nutrition.DailyNutritionBreakdown{
			Date:             dailyLog.Date,
			Calories:         roundToTwoDecimalPlaces(dailyLog.Calories),
			DeficitOrSurplus: deficitOrSurplus,
			StatusColor:      computeNutritionCalorieStatusColor(deficitOrSurplus, request.CalorieTarget),
		})
	}
	response.AverageCalories = roundToTwoDecimalPlaces(totalCalories / dayCount)
	response.AverageProtein = roundToTwoDecimalPlaces(totalProtein / dayCount)
	response.AverageCarbs = roundToTwoDecimalPlaces(totalCarbs / dayCount)
	response.AverageFats = roundToTwoDecimalPlaces(totalFats / dayCount)
	response.AverageDeficitOrSurplus = roundToTwoDecimalPlaces(response.AverageCalories - request.CalorieTarget)
	response.OverallStatusColor = computeNutritionCalorieStatusColor(response.AverageDeficitOrSurplus, request.CalorieTarget)
	response.MacroTargetPercentages = map[string]float64{
		"protein": computeNutritionTargetPercentage(response.AverageProtein, float64(request.MacronutrientTargets.Protein)),
		"carbs":   computeNutritionTargetPercentage(response.AverageCarbs, float64(request.MacronutrientTargets.Carbs)),
		"fats":    computeNutritionTargetPercentage(response.AverageFats, float64(request.MacronutrientTargets.Fats)),
	}
	response.MicronutrientCoverage = computeFallbackMicronutrientCoverage(request.DailyLogs)

	achievements := []string{"Logged nutrition consistently for " + formatDayCountLabel(len(request.DailyLogs)) + "."}
	concerns := []string{}
	if response.OverallStatusColor == "green" {
		achievements = append(achievements, "Average intake stayed within 10% of your daily calorie target.")
	} else if response.OverallStatusColor == "yellow" {
		concerns = append(concerns, "Average intake deviated between 10% and 20% from your calorie target.")
	} else {
		concerns = append(concerns, "Average intake deviated more than 20% from your calorie target or included a severe calorie deficit.")
	}
	for _, macroName := range []string{"protein", "carbs", "fats"} {
		if response.MacroTargetPercentages[macroName] < 80.0 {
			concerns = append(concerns, "Average "+macroName+" intake was below 80% of your daily target.")
		}
	}
	if len(concerns) == 0 {
		concerns = append(concerns, "No major nutritional concerns detected for this period.")
	}
	response.HighlightsSummary = nutrition.NutritionHighlightsSummary{
		Achievements: achievements,
		Concerns:     concerns,
		MacroBalanceAnalysis: "Average daily intake was " + formatFloatForSummary(response.AverageCalories) + " kcal (" +
			formatFloatForSummary(response.AverageDeficitOrSurplus) + " kcal vs. target) with " +
			formatFloatForSummary(response.AverageProtein) + "g protein, " +
			formatFloatForSummary(response.AverageCarbs) + "g carbs, and " +
			formatFloatForSummary(response.AverageFats) + "g fats.",
	}
	response.ImprovementSuggestions = nutrition.NutritionImprovementSuggestions{
		FoodRecommendations:      []string{"Add a protein-rich component to each main meal to better meet your protein target."},
		MealTimingAdjustments:    []string{"Space meals and snacks evenly across the day to support steady energy levels."},
		PortionSizeModifications: []string{"Use consistent portion measures to stay close to your calorie target."},
		AlternativeIngredients:   []string{"Replace refined grain products with whole-grain alternatives that fit your preferences."},
		WeeklyPlanOptimizations:  []string{"Plan weekly meals around your calorie and macronutrient targets."},
	}
	nutrition.EnsureNonNilNutritionInsightsResponseCollections(response)
	return response
}

// formatDayCountLabel returns a human-readable day count label.
func formatDayCountLabel(dayCount int) string {
	if dayCount == 1 {
		return "1 day"
	}
	return formatFloatForSummary(float64(dayCount)) + " days"
}

// formatFloatForSummary renders a compact decimal string without unnecessary trailing zeros.
func formatFloatForSummary(value float64) string {
	formatted := strings.TrimRight(strings.TrimRight(strconvFormatFloat(value), "0"), ".")
	if formatted == "" || formatted == "-0" {
		return "0"
	}
	return formatted
}

// strconvFormatFloat formats value with up to two decimals using the standard library.
func strconvFormatFloat(value float64) string {
	return strconv.FormatFloat(roundToTwoDecimalPlaces(value), 'f', 2, 64)
}
