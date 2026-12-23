// This file implements authenticated HTTP handlers for Part 2 Nutrition Preferences:
// GET /api/nutrition/preferences (with zero-duplicate-input pre-fill from Part 1 HealthProfile),
// PUT /api/nutrition/preferences (strict taxonomy, range, timezone, and ISO 8601 validation + upsert),
// and POST /api/nutrition/preferences/suggest-defaults (anonymized py-ai proxy with deterministic Mifflin-St Jeor fallback).
package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"nutrysync/go-api/auth"
	"nutrysync/go-api/health"
	"nutrysync/go-api/models"
	"nutrysync/go-api/nutrition"
	"nutrysync/go-api/repositories"
)

const (
	minimumCalorieTargetKcal     = 1000
	maximumCalorieTargetKcal     = 6000
	minimumProteinTargetGrams    = 20
	maximumProteinTargetGrams    = 400
	minimumCarbsTargetGrams      = 0
	maximumCarbsTargetGrams      = 800
	minimumFatsTargetGrams       = 15
	maximumFatsTargetGrams       = 300
	minimumMealsPerDay           = 1
	maximumMealsPerDay           = 6
	minimumSnacksPerDay          = 0
	maximumSnacksPerDay          = 4
	maximumMealStructureSlots    = 10
	maximumPreferenceTagByteSize = 100
	maximumCustomTagCount        = 30
	maximumCustomTagLength       = 64
	maximumNutritionRequestBytes = 1 << 20
)

// customPreferenceTagPattern matches sanitized lowercase custom dietary preference or allergy tags.
var customPreferenceTagPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9 -]{0,63}$`)

// NutritionErrorResponsePayload represents the canonical Part 2 JSON error object {"error": "..."}.
type NutritionErrorResponsePayload struct {
	Error string `json:"error"`
}

// NutritionProfileSummaryPayload summarizes key Part 1 HealthProfile fields returned alongside nutrition preferences.
type NutritionProfileSummaryPayload struct {
	BMI               float64 `json:"bmi"`
	PrimaryGoal       string  `json:"primaryGoal"`
	ActivityLevel     string  `json:"activityLevel"`
	AllowAIProcessing bool    `json:"allowAiProcessing"`
}

// NutritionPreferencesResponsePayload represents the JSON response for GET and PUT /api/nutrition/preferences.
type NutritionPreferencesResponsePayload struct {
	NeedsConfirmation      bool                           `json:"needsConfirmation"`
	ConfirmedFromProfileAt *string                        `json:"confirmedFromProfileAt"`
	Timezone               string                         `json:"timezone"`
	DietaryPreferences     []string                       `json:"dietaryPreferences"`
	Allergies              []string                       `json:"allergies"`
	DislikedIngredients    []string                       `json:"dislikedIngredients"`
	CuisinePreferences     []string                       `json:"cuisinePreferences"`
	CalorieTarget          int                            `json:"calorieTarget"`
	MacronutrientTargets   nutrition.MacronutrientTargets `json:"macronutrientTargets"`
	MealsPerDay            int                            `json:"mealsPerDay"`
	SnacksPerDay           int                            `json:"snacksPerDay"`
	MealStructure          []string                       `json:"mealStructure"`
	PreferredMealTimes     map[string]string              `json:"preferredMealTimes"`
	ProfileSummary         NutritionProfileSummaryPayload `json:"profileSummary"`
	UpdatedAt              *string                        `json:"updatedAt"`
}

// SaveNutritionPreferencesRequestPayload represents the writable JSON body accepted by PUT /api/nutrition/preferences.
type SaveNutritionPreferencesRequestPayload struct {
	Timezone             string                         `json:"timezone"`
	DietaryPreferences   []string                       `json:"dietaryPreferences"`
	Allergies            []string                       `json:"allergies"`
	DislikedIngredients  []string                       `json:"dislikedIngredients"`
	CuisinePreferences   []string                       `json:"cuisinePreferences"`
	CalorieTarget        int                            `json:"calorieTarget"`
	MacronutrientTargets nutrition.MacronutrientTargets `json:"macronutrientTargets"`
	MealsPerDay          int                            `json:"mealsPerDay"`
	SnacksPerDay         int                            `json:"snacksPerDay"`
	MealStructure        []string                       `json:"mealStructure"`
	PreferredMealTimes   map[string]string              `json:"preferredMealTimes"`
}

// SuggestNutritionDefaultsRequestPayload represents the optional JSON body accepted by POST /api/nutrition/preferences/suggest-defaults.
type SuggestNutritionDefaultsRequestPayload struct {
	Timezone string `json:"timezone"`
}

// NutritionPreferenceHandler coordinates authenticated HTTP requests for user nutrition preferences and AI-suggested defaults.
type NutritionPreferenceHandler struct {
	nutritionPreferenceRepository repositories.NutritionPreferenceRepository
	healthProfileRepository       repositories.HealthProfileRepository
	sessionRepository             repositories.UserSessionRepository
	defaultsClient                nutrition.NutritionDefaultsClient
	jwtSecret                     string
}

// NewNutritionPreferenceHandler constructs a NutritionPreferenceHandler after validating required dependencies.
func NewNutritionPreferenceHandler(
	nutritionPreferenceRepository repositories.NutritionPreferenceRepository,
	healthProfileRepository repositories.HealthProfileRepository,
	sessionRepository repositories.UserSessionRepository,
	jwtSecret string,
	optionalDefaultsClient ...nutrition.NutritionDefaultsClient,
) (*NutritionPreferenceHandler, error) {
	if nutritionPreferenceRepository == nil {
		return nil, errors.New("nutrition preference repository must not be nil")
	}
	if healthProfileRepository == nil {
		return nil, errors.New("health profile repository must not be nil")
	}
	if sessionRepository == nil {
		return nil, errors.New("session repository must not be nil")
	}

	trimmedJWTSecret := strings.TrimSpace(jwtSecret)
	if trimmedJWTSecret == "" {
		return nil, errors.New("JWT secret must not be empty")
	}

	var configuredDefaultsClient nutrition.NutritionDefaultsClient
	if len(optionalDefaultsClient) > 0 && optionalDefaultsClient[0] != nil {
		configuredDefaultsClient = optionalDefaultsClient[0]
	} else {
		configuredDefaultsClient = nutrition.NewHTTPPyAINutritionDefaultsClient("", nil)
	}

	return &NutritionPreferenceHandler{
		nutritionPreferenceRepository: nutritionPreferenceRepository,
		healthProfileRepository:       healthProfileRepository,
		sessionRepository:             sessionRepository,
		defaultsClient:                configuredDefaultsClient,
		jwtSecret:                     trimmedJWTSecret,
	}, nil
}

// writeNutritionJSONError writes a structured {"error": "..."} JSON response with the given HTTP status code.
func writeNutritionJSONError(responseWriter http.ResponseWriter, statusCode int, errorMessage string) {
	WriteJSONResponse(responseWriter, statusCode, NutritionErrorResponsePayload{
		Error: errorMessage,
	})
}

// authenticateSessionFromRequest validates the access_token cookie and returns the active models.Session.
func (handler *NutritionPreferenceHandler) authenticateSessionFromRequest(request *http.Request) (*models.Session, error) {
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

// buildNutritionProfileSummary constructs a NutritionProfileSummaryPayload from a user's HealthProfile.
func buildNutritionProfileSummary(profile *models.HealthProfile) NutritionProfileSummaryPayload {
	bmiValue, _, bmiError := health.CalculateAndValidateBMI(profile.CurrentWeightKg, profile.HeightCm)
	if bmiError != nil {
		bmiValue = 0
	}

	return NutritionProfileSummaryPayload{
		BMI:               bmiValue,
		PrimaryGoal:       profile.PrimaryGoal,
		ActivityLevel:     profile.ActivityLevel,
		AllowAIProcessing: profile.AllowAIProcessing,
	}
}

// marshalStringMapJSON encodes a map[string]string as a JSON object string (defaulting nil maps to "{}").
func marshalStringMapJSON(entries map[string]string) string {
	if entries == nil {
		entries = map[string]string{}
	}
	encodedBytes, encodeError := json.Marshal(entries)
	if encodeError != nil {
		return "{}"
	}
	return string(encodedBytes)
}

// unmarshalStringMapJSON decodes a JSON object string into a non-nil map[string]string.
func unmarshalStringMapJSON(rawJSON string) map[string]string {
	if strings.TrimSpace(rawJSON) == "" {
		return map[string]string{}
	}
	var decoded map[string]string
	if unmarshalError := json.Unmarshal([]byte(rawJSON), &decoded); unmarshalError != nil || decoded == nil {
		return map[string]string{}
	}
	return decoded
}

// formatOptionalTimestampISO8601 formats a non-nil time.Time pointer as a UTC RFC3339 string pointer.
func formatOptionalTimestampISO8601(timestamp *time.Time) *string {
	if timestamp == nil || timestamp.IsZero() {
		return nil
	}
	formatted := timestamp.UTC().Format(time.RFC3339)
	return &formatted
}

// buildSavedNutritionPreferencesResponse maps a persisted models.NutritionPreference and models.HealthProfile
// into the API response payload with needsConfirmation=false and non-nil slices/maps.
func buildSavedNutritionPreferencesResponse(
	preference *models.NutritionPreference,
	profile *models.HealthProfile,
) NutritionPreferencesResponsePayload {
	updatedAtTimestamp := preference.UpdatedAt
	return NutritionPreferencesResponsePayload{
		NeedsConfirmation:      false,
		ConfirmedFromProfileAt: formatOptionalTimestampISO8601(preference.ConfirmedFromProfileAt),
		Timezone:               preference.Timezone,
		DietaryPreferences:     unmarshalStringSliceJSON(preference.DietaryPreferencesJSON),
		Allergies:              unmarshalStringSliceJSON(preference.AllergiesJSON),
		DislikedIngredients:    unmarshalStringSliceJSON(preference.DislikedIngredientsJSON),
		CuisinePreferences:     unmarshalStringSliceJSON(preference.CuisinePreferencesJSON),
		CalorieTarget:          preference.CalorieTargetKcal,
		MacronutrientTargets: nutrition.MacronutrientTargets{
			Protein: preference.ProteinTargetG,
			Carbs:   preference.CarbsTargetG,
			Fats:    preference.FatsTargetG,
		},
		MealsPerDay:        preference.MealsPerDay,
		SnacksPerDay:       preference.SnacksPerDay,
		MealStructure:      unmarshalStringSliceJSON(preference.MealStructureJSON),
		PreferredMealTimes: unmarshalStringMapJSON(preference.PreferredMealTimesJSON),
		ProfileSummary:     buildNutritionProfileSummary(profile),
		UpdatedAt:          formatOptionalTimestampISO8601(&updatedAtTimestamp),
	}
}

// buildPrefilledDraftNutritionPreferencesResponse derives an unconfirmed pre-filled nutrition preferences draft
// directly from the user's Part 1 HealthProfile without requiring duplicate data entry.
func buildPrefilledDraftNutritionPreferencesResponse(
	profile *models.HealthProfile,
) NutritionPreferencesResponsePayload {
	dietaryPreferences, allergies := nutrition.NormalizeHealthProfileDietaryAndAllergySlugs(
		profile.DietaryPreferencesJSON,
		profile.DietaryRestrictionsJSON,
	)
	defaultTargets := nutrition.CalculateDeterministicNutritionDefaults(profile, dietaryPreferences, "UTC", true)

	return NutritionPreferencesResponsePayload{
		NeedsConfirmation:      true,
		ConfirmedFromProfileAt: nil,
		Timezone:               "UTC",
		DietaryPreferences:     dietaryPreferences,
		Allergies:              allergies,
		DislikedIngredients:    []string{},
		CuisinePreferences:     []string{},
		CalorieTarget:          defaultTargets.CalorieTarget,
		MacronutrientTargets:   defaultTargets.MacronutrientTargets,
		MealsPerDay:            defaultTargets.MealsPerDay,
		SnacksPerDay:           defaultTargets.SnacksPerDay,
		MealStructure:          defaultTargets.MealStructure,
		PreferredMealTimes:     defaultTargets.PreferredMealTimes,
		ProfileSummary:         buildNutritionProfileSummary(profile),
		UpdatedAt:              nil,
	}
}

// validateIANATimezone checks that rawTimezone is a non-empty, valid IANA timezone recognized by time.LoadLocation.
func validateIANATimezone(rawTimezone string) (string, error) {
	trimmedTimezone := strings.TrimSpace(rawTimezone)
	if trimmedTimezone == "" {
		return "", errors.New("timezone is required")
	}
	if strings.EqualFold(trimmedTimezone, "Local") {
		return "", errors.New("timezone must be a valid IANA timezone identifier")
	}
	if _, locationError := time.LoadLocation(trimmedTimezone); locationError != nil {
		return "", fmt.Errorf("invalid IANA timezone %q", trimmedTimezone)
	}
	return trimmedTimezone, nil
}

// validateAndNormalizePreferenceTagList trims/lowercases entries, enforces item count and length bounds,
// and accepts each entry when it is either canonical or matches the sanitized custom tag pattern.
func validateAndNormalizePreferenceTagList(
	rawTags []string,
	itemLabel string,
	isCanonicalTag func(string) bool,
) ([]string, error) {
	if len(rawTags) > maximumCustomTagCount {
		return nil, fmt.Errorf("%s must contain at most %d items", itemLabel, maximumCustomTagCount)
	}

	normalizedTags := make([]string, 0, len(rawTags))
	seen := make(map[string]struct{}, len(rawTags))
	for _, rawTag := range rawTags {
		candidate := strings.ToLower(strings.TrimSpace(rawTag))
		if candidate == "" {
			return nil, fmt.Errorf("%s entries must not be blank", itemLabel)
		}
		if len(candidate) > maximumCustomTagLength {
			return nil, fmt.Errorf("%s entries must not exceed %d characters", itemLabel, maximumCustomTagLength)
		}
		if !isCanonicalTag(candidate) && !customPreferenceTagPattern.MatchString(candidate) {
			return nil, fmt.Errorf("unsupported %s %q", itemLabel, rawTag)
		}
		if _, exists := seen[candidate]; !exists {
			seen[candidate] = struct{}{}
			normalizedTags = append(normalizedTags, candidate)
		}
	}
	return normalizedTags, nil
}

// validateAndNormalizeDietaryPreferenceSlugs accepts the 16 canonical dietary preference slugs
// plus sanitized custom tags matching customPreferenceTagPattern.
func validateAndNormalizeDietaryPreferenceSlugs(rawPreferences []string) ([]string, error) {
	return validateAndNormalizePreferenceTagList(
		rawPreferences,
		"dietary preference",
		models.IsCanonicalDietaryPreferenceSlug,
	)
}

// validateAndNormalizeAllergySlugs accepts the 12 canonical allergy/intolerance slugs
// plus sanitized custom tags matching customPreferenceTagPattern.
func validateAndNormalizeAllergySlugs(rawAllergies []string) ([]string, error) {
	return validateAndNormalizePreferenceTagList(
		rawAllergies,
		"allergy or intolerance",
		models.IsCanonicalAllergySlug,
	)
}

// sanitizeFreeTextPreferenceItems trims free-text items (disliked ingredients or cuisine names),
// drops blank strings, enforces length bounds, deduplicates case-insensitively, and returns a non-nil slice.
func sanitizeFreeTextPreferenceItems(rawItems []string, fieldName string) ([]string, error) {
	cleanedItems := make([]string, 0, len(rawItems))
	seenLower := make(map[string]struct{}, len(rawItems))
	for _, rawItem := range rawItems {
		trimmedItem := strings.TrimSpace(rawItem)
		if trimmedItem == "" {
			continue
		}
		if len(trimmedItem) > maximumPreferenceTagByteSize {
			return nil, fmt.Errorf("%s entries must not exceed %d characters", fieldName, maximumPreferenceTagByteSize)
		}
		lowerKey := strings.ToLower(trimmedItem)
		if _, exists := seenLower[lowerKey]; !exists {
			seenLower[lowerKey] = struct{}{}
			cleanedItems = append(cleanedItems, trimmedItem)
		}
	}
	return cleanedItems, nil
}

// validateCalorieAndMacronutrientTargets enforces physiological bounds for daily calorie (kcal) and macro (g) targets.
func validateCalorieAndMacronutrientTargets(
	calorieTarget int,
	macronutrientTargets nutrition.MacronutrientTargets,
) error {
	if calorieTarget < minimumCalorieTargetKcal || calorieTarget > maximumCalorieTargetKcal {
		return fmt.Errorf("calorieTarget must be between %d and %d kcal", minimumCalorieTargetKcal, maximumCalorieTargetKcal)
	}
	if macronutrientTargets.Protein < minimumProteinTargetGrams || macronutrientTargets.Protein > maximumProteinTargetGrams {
		return fmt.Errorf("macronutrientTargets.protein must be between %d and %d grams", minimumProteinTargetGrams, maximumProteinTargetGrams)
	}
	if macronutrientTargets.Carbs < minimumCarbsTargetGrams || macronutrientTargets.Carbs > maximumCarbsTargetGrams {
		return fmt.Errorf("macronutrientTargets.carbs must be between %d and %d grams", minimumCarbsTargetGrams, maximumCarbsTargetGrams)
	}
	if macronutrientTargets.Fats < minimumFatsTargetGrams || macronutrientTargets.Fats > maximumFatsTargetGrams {
		return fmt.Errorf("macronutrientTargets.fats must be between %d and %d grams", minimumFatsTargetGrams, maximumFatsTargetGrams)
	}
	return nil
}

// validateMealFrequencyAndStructure verifies mealsPerDay (1..6), snacksPerDay (0..4), and a non-empty mealStructure list.
func validateMealFrequencyAndStructure(
	mealsPerDay int,
	snacksPerDay int,
	rawMealStructure []string,
) ([]string, error) {
	if mealsPerDay < minimumMealsPerDay || mealsPerDay > maximumMealsPerDay {
		return nil, fmt.Errorf("mealsPerDay must be between %d and %d", minimumMealsPerDay, maximumMealsPerDay)
	}
	if snacksPerDay < minimumSnacksPerDay || snacksPerDay > maximumSnacksPerDay {
		return nil, fmt.Errorf("snacksPerDay must be between %d and %d", minimumSnacksPerDay, maximumSnacksPerDay)
	}

	cleanedStructure := make([]string, 0, len(rawMealStructure))
	for _, rawSlot := range rawMealStructure {
		trimmedSlot := strings.ToLower(strings.TrimSpace(rawSlot))
		if trimmedSlot == "" {
			return nil, errors.New("mealStructure entries must not be empty")
		}
		if len(trimmedSlot) > maximumPreferenceTagByteSize {
			return nil, errors.New("mealStructure entry exceeds maximum allowed length")
		}
		cleanedStructure = append(cleanedStructure, trimmedSlot)
	}

	if len(cleanedStructure) == 0 {
		return nil, errors.New("mealStructure must contain at least one meal slot")
	}
	if len(cleanedStructure) > maximumMealStructureSlots {
		return nil, fmt.Errorf("mealStructure must contain at most %d slots", maximumMealStructureSlots)
	}

	return cleanedStructure, nil
}

// validatePreferredMealTimesISO8601 verifies that every entry in preferredMealTimes parses as valid ISO 8601 (RFC3339).
func validatePreferredMealTimesISO8601(rawMealTimes map[string]string) (map[string]string, error) {
	validatedMealTimes := make(map[string]string, len(rawMealTimes))
	for rawSlotKey, rawTimestamp := range rawMealTimes {
		trimmedSlotKey := strings.TrimSpace(rawSlotKey)
		if trimmedSlotKey == "" {
			return nil, errors.New("preferredMealTimes keys must not be empty")
		}
		trimmedTimestamp := strings.TrimSpace(rawTimestamp)
		if _, parseError := time.Parse(time.RFC3339, trimmedTimestamp); parseError != nil {
			return nil, fmt.Errorf("preferredMealTimes[%q] must be a valid ISO 8601 timestamp", trimmedSlotKey)
		}
		validatedMealTimes[trimmedSlotKey] = trimmedTimestamp
	}
	return validatedMealTimes, nil
}

// isNutritionDefaultsResponseWithinValidationBounds reports whether a py-ai suggested defaults response
// satisfies the same calorie, macronutrient, meal frequency, and ISO 8601 rules enforced on PUT,
// so malformed upstream output triggers the deterministic fallback instead of reaching the client.
func isNutritionDefaultsResponseWithinValidationBounds(response *nutrition.NutritionDefaultsResponse) bool {
	if response == nil {
		return false
	}
	if validateCalorieAndMacronutrientTargets(response.CalorieTarget, response.MacronutrientTargets) != nil {
		return false
	}
	if _, structureError := validateMealFrequencyAndStructure(
		response.MealsPerDay,
		response.SnacksPerDay,
		response.MealStructure,
	); structureError != nil {
		return false
	}
	if _, mealTimesError := validatePreferredMealTimesISO8601(response.PreferredMealTimes); mealTimesError != nil {
		return false
	}
	return true
}

// HandleGetNutritionPreferences handles GET /api/nutrition/preferences:
// returns the authenticated user's saved NutritionPreference or a pre-filled draft derived from their Part 1 HealthProfile.
func (handler *NutritionPreferenceHandler) HandleGetNutritionPreferences(
	responseWriter http.ResponseWriter,
	request *http.Request,
) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	profileRecord, profileLookupError := handler.healthProfileRepository.FindHealthProfileByUserID(
		request.Context(),
		sessionRecord.UserID,
	)
	if profileLookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load health profile")
		return
	}
	if profileRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Complete your health profile first")
		return
	}

	savedPreference, preferenceLookupError := handler.nutritionPreferenceRepository.FindNutritionPreferenceByUserID(
		request.Context(),
		sessionRecord.UserID,
	)
	if preferenceLookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load nutrition preferences")
		return
	}

	if savedPreference == nil {
		WriteJSONResponse(
			responseWriter,
			http.StatusOK,
			buildPrefilledDraftNutritionPreferencesResponse(profileRecord),
		)
		return
	}

	WriteJSONResponse(
		responseWriter,
		http.StatusOK,
		buildSavedNutritionPreferencesResponse(savedPreference, profileRecord),
	)
}

// HandleSaveNutritionPreferences handles PUT /api/nutrition/preferences:
// validates canonical taxonomies, calorie/macro bounds, meal frequency/structure, IANA timezone, and ISO 8601 meal times,
// then upserts the authenticated user's NutritionPreference record.
func (handler *NutritionPreferenceHandler) HandleSaveNutritionPreferences(
	responseWriter http.ResponseWriter,
	request *http.Request,
) {
	if request.Method != http.MethodPut {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumNutritionRequestBytes)
	var payload SaveNutritionPreferencesRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}

	validatedTimezone, timezoneError := validateIANATimezone(payload.Timezone)
	if timezoneError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, timezoneError.Error())
		return
	}

	validatedDietaryPreferences, dietError := validateAndNormalizeDietaryPreferenceSlugs(payload.DietaryPreferences)
	if dietError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, dietError.Error())
		return
	}

	validatedAllergies, allergyError := validateAndNormalizeAllergySlugs(payload.Allergies)
	if allergyError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, allergyError.Error())
		return
	}

	sanitizedDislikedIngredients, dislikedError := sanitizeFreeTextPreferenceItems(
		payload.DislikedIngredients,
		"dislikedIngredients",
	)
	if dislikedError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, dislikedError.Error())
		return
	}

	sanitizedCuisinePreferences, cuisineError := sanitizeFreeTextPreferenceItems(
		payload.CuisinePreferences,
		"cuisinePreferences",
	)
	if cuisineError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, cuisineError.Error())
		return
	}

	if targetValidationError := validateCalorieAndMacronutrientTargets(
		payload.CalorieTarget,
		payload.MacronutrientTargets,
	); targetValidationError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, targetValidationError.Error())
		return
	}

	validatedMealStructure, structureError := validateMealFrequencyAndStructure(
		payload.MealsPerDay,
		payload.SnacksPerDay,
		payload.MealStructure,
	)
	if structureError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, structureError.Error())
		return
	}

	validatedMealTimes, mealTimesError := validatePreferredMealTimesISO8601(payload.PreferredMealTimes)
	if mealTimesError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, mealTimesError.Error())
		return
	}

	profileRecord, profileLookupError := handler.healthProfileRepository.FindHealthProfileByUserID(
		request.Context(),
		sessionRecord.UserID,
	)
	if profileLookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load health profile")
		return
	}
	if profileRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Complete your health profile first")
		return
	}

	existingPreference, existingLookupError := handler.nutritionPreferenceRepository.FindNutritionPreferenceByUserID(
		request.Context(),
		sessionRecord.UserID,
	)
	if existingLookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load nutrition preferences")
		return
	}

	currentTimestampUTC := time.Now().UTC()
	confirmedAt := currentTimestampUTC
	preferenceID := ""
	createdAt := currentTimestampUTC
	if existingPreference != nil {
		preferenceID = existingPreference.ID
		if !existingPreference.CreatedAt.IsZero() {
			createdAt = existingPreference.CreatedAt.UTC()
		}
		if existingPreference.ConfirmedFromProfileAt != nil && !existingPreference.ConfirmedFromProfileAt.IsZero() {
			confirmedAt = existingPreference.ConfirmedFromProfileAt.UTC()
		}
	}
	if preferenceID == "" {
		preferenceID, _ = generateRandomUUIDv4()
	}

	preferenceToSave := &models.NutritionPreference{
		ID:                      preferenceID,
		UserID:                  sessionRecord.UserID,
		Timezone:                validatedTimezone,
		DietaryPreferencesJSON:  marshalStringSliceJSON(validatedDietaryPreferences),
		AllergiesJSON:           marshalStringSliceJSON(validatedAllergies),
		DislikedIngredientsJSON: marshalStringSliceJSON(sanitizedDislikedIngredients),
		CuisinePreferencesJSON:  marshalStringSliceJSON(sanitizedCuisinePreferences),
		CalorieTargetKcal:       payload.CalorieTarget,
		ProteinTargetG:          payload.MacronutrientTargets.Protein,
		CarbsTargetG:            payload.MacronutrientTargets.Carbs,
		FatsTargetG:             payload.MacronutrientTargets.Fats,
		MealsPerDay:             payload.MealsPerDay,
		SnacksPerDay:            payload.SnacksPerDay,
		MealStructureJSON:       marshalStringSliceJSON(validatedMealStructure),
		PreferredMealTimesJSON:  marshalStringMapJSON(validatedMealTimes),
		ConfirmedFromProfileAt:  &confirmedAt,
		CreatedAt:               createdAt,
		UpdatedAt:               currentTimestampUTC,
	}

	savedPreference, upsertError := handler.nutritionPreferenceRepository.UpsertNutritionPreferenceForUser(
		request.Context(),
		preferenceToSave,
	)
	if upsertError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to save nutrition preferences")
		return
	}

	existingPart1Diets := unmarshalStringSliceJSON(profileRecord.DietaryPreferencesJSON)
	existingPart1Restrictions := unmarshalStringSliceJSON(profileRecord.DietaryRestrictionsJSON)
	mappedPart1Diets, mappedPart1Restrictions := nutrition.MapNutritionPreferencesToHealthProfileSlugs(
		unmarshalStringSliceJSON(savedPreference.DietaryPreferencesJSON),
		unmarshalStringSliceJSON(savedPreference.AllergiesJSON),
		existingPart1Diets,
		existingPart1Restrictions,
	)
	profileRecord.DietaryPreferencesJSON = marshalStringSliceJSON(mappedPart1Diets)
	profileRecord.DietaryRestrictionsJSON = marshalStringSliceJSON(mappedPart1Restrictions)
	if profileSyncError := handler.healthProfileRepository.UpdateHealthProfileDietaryPreferencesAndRestrictionsForUser(
		request.Context(),
		sessionRecord.UserID,
		profileRecord.DietaryPreferencesJSON,
		profileRecord.DietaryRestrictionsJSON,
	); profileSyncError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to update health profile")
		return
	}

	WriteJSONResponse(
		responseWriter,
		http.StatusOK,
		buildSavedNutritionPreferencesResponse(savedPreference, profileRecord),
	)
}

// HandleSuggestNutritionDefaults handles POST /api/nutrition/preferences/suggest-defaults:
// strips PII from the authenticated user's HealthProfile, requests defaults from py-ai, and falls back
// deterministically to Go Mifflin-St Jeor calculations if py-ai is offline or returns an error.
func (handler *NutritionPreferenceHandler) HandleSuggestNutritionDefaults(
	responseWriter http.ResponseWriter,
	request *http.Request,
) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}

	var requestPayload SuggestNutritionDefaultsRequestPayload
	if request.Body != nil {
		request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumNutritionRequestBytes)
		decodeError := json.NewDecoder(request.Body).Decode(&requestPayload)
		if decodeError != nil && !errors.Is(decodeError, io.EOF) {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
			return
		}
	}

	var requestedTimezone string
	if strings.TrimSpace(requestPayload.Timezone) != "" {
		validatedTimezone, timezoneError := validateIANATimezone(requestPayload.Timezone)
		if timezoneError != nil {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, timezoneError.Error())
			return
		}
		requestedTimezone = validatedTimezone
	}

	profileRecord, profileLookupError := handler.healthProfileRepository.FindHealthProfileByUserID(
		request.Context(),
		sessionRecord.UserID,
	)
	if profileLookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load health profile")
		return
	}
	if profileRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Complete your health profile first")
		return
	}

	existingPreference, _ := handler.nutritionPreferenceRepository.FindNutritionPreferenceByUserID(
		request.Context(),
		sessionRecord.UserID,
	)

	resolvedTimezone := requestedTimezone
	if resolvedTimezone == "" && existingPreference != nil {
		if savedTimezone, timezoneErr := validateIANATimezone(existingPreference.Timezone); timezoneErr == nil {
			resolvedTimezone = savedTimezone
		}
	}
	if resolvedTimezone == "" {
		resolvedTimezone = "UTC"
	}

	var dietaryPreferences []string
	var allergies []string
	if existingPreference != nil {
		dietaryPreferences = unmarshalStringSliceJSON(existingPreference.DietaryPreferencesJSON)
		allergies = unmarshalStringSliceJSON(existingPreference.AllergiesJSON)
	} else {
		dietaryPreferences, allergies = nutrition.NormalizeHealthProfileDietaryAndAllergySlugs(
			profileRecord.DietaryPreferencesJSON,
			profileRecord.DietaryRestrictionsJSON,
		)
	}

	anonymizedRequest, buildError := nutrition.BuildAnonymizedNutritionDefaultsRequest(
		profileRecord,
		dietaryPreferences,
		allergies,
		resolvedTimezone,
	)
	if buildError != nil {
		fallbackDefaults := nutrition.CalculateDeterministicNutritionDefaults(
			profileRecord,
			dietaryPreferences,
			resolvedTimezone,
			true,
		)
		WriteJSONResponse(responseWriter, http.StatusOK, fallbackDefaults)
		return
	}

	if handler.defaultsClient != nil {
		suggestedResponse, suggestError := handler.defaultsClient.SuggestNutritionDefaults(
			request.Context(),
			anonymizedRequest,
		)
		if suggestError == nil && isNutritionDefaultsResponseWithinValidationBounds(suggestedResponse) {
			WriteJSONResponse(responseWriter, http.StatusOK, suggestedResponse)
			return
		}
	}

	fallbackDefaults := nutrition.CalculateDeterministicNutritionDefaults(
		profileRecord,
		dietaryPreferences,
		resolvedTimezone,
		true,
	)
	WriteJSONResponse(responseWriter, http.StatusOK, fallbackDefaults)
}
