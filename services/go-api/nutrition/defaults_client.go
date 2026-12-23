// Package nutrition provides PII-free outbound AI request builders, Part 1 HealthProfile
// dietary/allergy normalization, deterministic Mifflin-St Jeor nutrition target calculations,
// and the HTTP client for the py-ai nutrition microservice.
package nutrition

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"strings"
	"time"

	"nutrysync/go-api/models"
)

const (
	anonymizedNutritionIDSaltPrefix = "nutrisync-anon:"
	defaultPyAINutritionBaseURL     = "http://localhost:8000"
	defaultPyAINutritionHTTPTimeout = 20 * time.Second
)

// MacronutrientTargets represents daily macronutrient goals measured in grams (g).
type MacronutrientTargets struct {
	Protein int `json:"protein"`
	Carbs   int `json:"carbs"`
	Fats    int `json:"fats"`
}

// AnonymizedNutritionDefaultsRequest is the PII-free snake_case payload sent from go-api
// to POST ${PY_AI_URL}/api/v1/nutrition/preferences/suggest-defaults.
type AnonymizedNutritionDefaultsRequest struct {
	AnonymousID        string   `json:"anonymous_id"`
	Age                int      `json:"age"`
	Gender             string   `json:"gender"`
	HeightCm           float64  `json:"height_cm"`
	CurrentWeightKg    float64  `json:"current_weight_kg"`
	TargetWeightKg     float64  `json:"target_weight_kg"`
	ActivityLevel      string   `json:"activity_level"`
	PrimaryGoal        string   `json:"primary_goal"`
	DietaryPreferences []string `json:"dietary_preferences"`
	Allergies          []string `json:"allergies"`
	Timezone           string   `json:"timezone"`
	AllowLLMRationale  bool     `json:"allow_llm_rationale"`
}

// NutritionDefaultsResponse represents the camelCase response returned by py-ai or the
// deterministic Go Mifflin-St Jeor fallback for POST /api/nutrition/preferences/suggest-defaults.
type NutritionDefaultsResponse struct {
	CalorieTarget        int                  `json:"calorieTarget"`
	MacronutrientTargets MacronutrientTargets `json:"macronutrientTargets"`
	MealsPerDay          int                  `json:"mealsPerDay"`
	SnacksPerDay         int                  `json:"snacksPerDay"`
	MealStructure        []string             `json:"mealStructure"`
	PreferredMealTimes   map[string]string    `json:"preferredMealTimes"`
	CuisinePreferences   []string             `json:"cuisinePreferences"`
	Rationale            string               `json:"rationale"`
	FallbackUsed         bool                 `json:"fallbackUsed"`
}

// NutritionDefaultsClient defines the contract for requesting suggested nutrition defaults from py-ai.
type NutritionDefaultsClient interface {
	SuggestNutritionDefaults(
		ctx context.Context,
		payload *AnonymizedNutritionDefaultsRequest,
	) (*NutritionDefaultsResponse, error)
}

// HTTPPyAINutritionDefaultsClient implements NutritionDefaultsClient over HTTP against py-ai.
type HTTPPyAINutritionDefaultsClient struct {
	baseURL    string
	httpClient *http.Client
}

// NewHTTPPyAINutritionDefaultsClient constructs an HTTPPyAINutritionDefaultsClient using baseURL
// (falling back to PY_AI_URL or http://localhost:8000 when blank).
func NewHTTPPyAINutritionDefaultsClient(baseURL string, httpClient *http.Client) *HTTPPyAINutritionDefaultsClient {
	resolvedBaseURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if resolvedBaseURL == "" {
		resolvedBaseURL = strings.TrimRight(strings.TrimSpace(os.Getenv("PY_AI_URL")), "/")
	}
	if resolvedBaseURL == "" {
		resolvedBaseURL = defaultPyAINutritionBaseURL
	}

	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultPyAINutritionHTTPTimeout}
	}

	return &HTTPPyAINutritionDefaultsClient{
		baseURL:    resolvedBaseURL,
		httpClient: httpClient,
	}
}

// SuggestNutritionDefaults sends a POST request to ${PY_AI_URL}/api/v1/nutrition/preferences/suggest-defaults
// with an anonymized payload and decodes the suggested defaults response.
func (client *HTTPPyAINutritionDefaultsClient) SuggestNutritionDefaults(
	ctx context.Context,
	payload *AnonymizedNutritionDefaultsRequest,
) (*NutritionDefaultsResponse, error) {
	if client == nil {
		return nil, errors.New("nutrition defaults client must not be nil")
	}
	if payload == nil {
		return nil, errors.New("anonymized nutrition defaults payload must not be nil")
	}

	requestBodyBytes, marshalError := json.Marshal(payload)
	if marshalError != nil {
		return nil, marshalError
	}

	endpointURL := strings.TrimRight(client.baseURL, "/") + "/api/v1/nutrition/preferences/suggest-defaults"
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
		activeHTTPClient = &http.Client{Timeout: defaultPyAINutritionHTTPTimeout}
	}

	httpResponse, requestExecutionError := activeHTTPClient.Do(httpRequest)
	if requestExecutionError != nil {
		return nil, requestExecutionError
	}
	defer httpResponse.Body.Close()

	if httpResponse.StatusCode < http.StatusOK || httpResponse.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("py-ai nutrition suggest-defaults endpoint returned HTTP status %d", httpResponse.StatusCode)
	}

	var parsedResponse NutritionDefaultsResponse
	if decodeError := json.NewDecoder(httpResponse.Body).Decode(&parsedResponse); decodeError != nil {
		return nil, decodeError
	}

	ensureNonNilNutritionDefaultsCollections(&parsedResponse)
	return &parsedResponse, nil
}

// ensureNonNilNutritionDefaultsCollections guarantees slices and maps on NutritionDefaultsResponse never serialize as null.
func ensureNonNilNutritionDefaultsCollections(response *NutritionDefaultsResponse) {
	if response == nil {
		return
	}
	if response.MealStructure == nil {
		response.MealStructure = []string{}
	}
	if response.PreferredMealTimes == nil {
		response.PreferredMealTimes = map[string]string{}
	}
	if response.CuisinePreferences == nil {
		response.CuisinePreferences = []string{}
	}
}

// BuildAnonymizedNutritionDefaultsRequest constructs a PII-stripped AnonymizedNutritionDefaultsRequest
// using a SHA-256 hex digest for anonymous_id and omitting UserID, email, name, and free-text medical notes.
func BuildAnonymizedNutritionDefaultsRequest(
	profile *models.HealthProfile,
	dietaryPreferences []string,
	allergies []string,
	timezone string,
) (*AnonymizedNutritionDefaultsRequest, error) {
	if profile == nil || strings.TrimSpace(profile.UserID) == "" {
		return nil, errors.New("health profile with non-empty user ID is required")
	}

	subjectHash := sha256.Sum256([]byte(anonymizedNutritionIDSaltPrefix + strings.TrimSpace(profile.UserID)))
	anonymousID := hex.EncodeToString(subjectHash[:])

	sanitizedDietaryPreferences := filterCanonicalDietaryPreferenceSlugs(dietaryPreferences)
	sanitizedAllergies := filterCanonicalAllergySlugs(allergies)

	resolvedTimezone := strings.TrimSpace(timezone)
	if resolvedTimezone == "" {
		resolvedTimezone = "UTC"
	}

	return &AnonymizedNutritionDefaultsRequest{
		AnonymousID:        anonymousID,
		Age:                profile.Age,
		Gender:             strings.TrimSpace(profile.Gender),
		HeightCm:           profile.HeightCm,
		CurrentWeightKg:    profile.CurrentWeightKg,
		TargetWeightKg:     profile.TargetWeightKg,
		ActivityLevel:      strings.TrimSpace(profile.ActivityLevel),
		PrimaryGoal:        strings.TrimSpace(profile.PrimaryGoal),
		DietaryPreferences: sanitizedDietaryPreferences,
		Allergies:          sanitizedAllergies,
		Timezone:           resolvedTimezone,
		AllowLLMRationale:  profile.AllowAIProcessing,
	}, nil
}

// filterCanonicalDietaryPreferenceSlugs retains unique canonical dietary preference slugs in order and returns a non-nil slice.
func filterCanonicalDietaryPreferenceSlugs(candidates []string) []string {
	filtered := make([]string, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		normalized := normalizeTaxonomyToken(candidate)
		if models.IsCanonicalDietaryPreferenceSlug(normalized) {
			if _, alreadyAdded := seen[normalized]; !alreadyAdded {
				seen[normalized] = struct{}{}
				filtered = append(filtered, normalized)
			}
		}
	}
	return filtered
}

// filterCanonicalAllergySlugs retains unique canonical allergy slugs in order and returns a non-nil slice.
func filterCanonicalAllergySlugs(candidates []string) []string {
	filtered := make([]string, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		normalized := normalizeTaxonomyToken(candidate)
		if models.IsCanonicalAllergySlug(normalized) {
			if _, alreadyAdded := seen[normalized]; !alreadyAdded {
				seen[normalized] = struct{}{}
				filtered = append(filtered, normalized)
			}
		}
	}
	return filtered
}

// normalizeTaxonomyToken lowercases, trims whitespace, and converts underscores and spaces into hyphens.
func normalizeTaxonomyToken(rawToken string) string {
	normalized := strings.ToLower(strings.TrimSpace(rawToken))
	normalized = strings.ReplaceAll(normalized, "_", "-")
	normalized = strings.ReplaceAll(normalized, " ", "-")
	return normalized
}

// parseJSONStringSlice decodes a JSON string array into a []string or returns an empty slice when blank/malformed.
func parseJSONStringSlice(rawJSON string) []string {
	if strings.TrimSpace(rawJSON) == "" {
		return []string{}
	}
	var decoded []string
	if unmarshalError := json.Unmarshal([]byte(rawJSON), &decoded); unmarshalError != nil || decoded == nil {
		return []string{}
	}
	return decoded
}

// appendUniqueSlug appends slug to targetSlice only if it is not already present in seenMap.
func appendUniqueSlug(targetSlice []string, seenMap map[string]struct{}, slug string) []string {
	if _, exists := seenMap[slug]; exists {
		return targetSlice
	}
	seenMap[slug] = struct{}{}
	return append(targetSlice, slug)
}

// NormalizeHealthProfileDietaryAndAllergySlugs maps Part 1 HealthProfile DietaryPreferencesJSON and
// DietaryRestrictionsJSON values into Part 2's 16 canonical dietary slugs and 12 canonical allergy slugs.
func NormalizeHealthProfileDietaryAndAllergySlugs(
	dietaryPreferencesJSON string,
	dietaryRestrictionsJSON string,
) ([]string, []string) {
	dietaryPreferences := make([]string, 0)
	allergies := make([]string, 0)
	seenDiets := make(map[string]struct{})
	seenAllergies := make(map[string]struct{})
	hasBalancedPreference := false

	for _, rawPreference := range parseJSONStringSlice(dietaryPreferencesJSON) {
		token := normalizeTaxonomyToken(rawPreference)
		if token == "" {
			continue
		}
		if token == "balanced" {
			hasBalancedPreference = true
			continue
		}
		if models.IsCanonicalDietaryPreferenceSlug(token) {
			dietaryPreferences = appendUniqueSlug(dietaryPreferences, seenDiets, token)
		}
	}

	for _, rawRestriction := range parseJSONStringSlice(dietaryRestrictionsJSON) {
		token := normalizeTaxonomyToken(rawRestriction)
		if token == "" {
			continue
		}

		if models.IsCanonicalAllergySlug(token) {
			allergies = appendUniqueSlug(allergies, seenAllergies, token)
			continue
		}
		if models.IsCanonicalDietaryPreferenceSlug(token) {
			dietaryPreferences = appendUniqueSlug(dietaryPreferences, seenDiets, token)
			continue
		}

		switch token {
		case "nut-allergy", "nuts", "nut-free":
			allergies = appendUniqueSlug(allergies, seenAllergies, "peanuts")
			allergies = appendUniqueSlug(allergies, seenAllergies, "tree-nuts")
		case "peanut", "peanut-allergy", "peanut-free":
			allergies = appendUniqueSlug(allergies, seenAllergies, "peanuts")
		case "tree-nut", "tree-nut-allergy", "tree-nut-free":
			allergies = appendUniqueSlug(allergies, seenAllergies, "tree-nuts")
		case "shellfish-allergy", "shellfish-free":
			allergies = appendUniqueSlug(allergies, seenAllergies, "shellfish")
		case "fish-allergy", "fish-free":
			allergies = appendUniqueSlug(allergies, seenAllergies, "fish")
		case "soy-free", "soy-allergy":
			allergies = appendUniqueSlug(allergies, seenAllergies, "soy")
		case "egg-free", "egg-allergy", "egg":
			allergies = appendUniqueSlug(allergies, seenAllergies, "eggs")
		case "lactose-intolerant", "lactose", "milk", "milk-allergy", "dairy-allergy":
			allergies = appendUniqueSlug(allergies, seenAllergies, "milk-dairy")
			dietaryPreferences = appendUniqueSlug(dietaryPreferences, seenDiets, "dairy-free")
		case "celiac", "wheat", "wheat-allergy", "gluten-allergy":
			allergies = appendUniqueSlug(allergies, seenAllergies, "wheat-gluten")
			dietaryPreferences = appendUniqueSlug(dietaryPreferences, seenDiets, "gluten-free")
		case "sesame-allergy", "sesame-free":
			allergies = appendUniqueSlug(allergies, seenAllergies, "sesame")
		case "mustard-allergy":
			allergies = appendUniqueSlug(allergies, seenAllergies, "mustard")
		case "sulphites", "sulfite-allergy":
			allergies = appendUniqueSlug(allergies, seenAllergies, "sulfites")
		case "celery-allergy":
			allergies = appendUniqueSlug(allergies, seenAllergies, "celery")
		}
	}

	if hasBalancedPreference {
		_, hasVegetarian := seenDiets["vegetarian"]
		_, hasVegan := seenDiets["vegan"]
		_, hasPescatarian := seenDiets["pescatarian"]
		_, hasFlexitarian := seenDiets["flexitarian"]
		if !hasVegetarian && !hasVegan && !hasPescatarian && !hasFlexitarian {
			dietaryPreferences = appendUniqueSlug(dietaryPreferences, seenDiets, "omnivore")
		}
	}

	return dietaryPreferences, allergies
}

// part1SlugMapping describes the Part 1 HealthProfile slug paired with an overlapping Part 2 slug.
type part1SlugMapping struct {
	part1Slug             string
	belongsToRestrictions bool
}

// part2DietaryPreferenceToPart1Mapping maps overlapping Part 2 dietary preference slugs to Part 1 slugs.
var part2DietaryPreferenceToPart1Mapping = map[string]part1SlugMapping{
	"omnivore":      {part1Slug: "balanced"},
	"high-protein":  {part1Slug: "high_protein"},
	"low-carb":      {part1Slug: "low_carb"},
	"vegetarian":    {part1Slug: "vegetarian"},
	"vegan":         {part1Slug: "vegan"},
	"pescatarian":   {part1Slug: "pescatarian"},
	"keto":          {part1Slug: "keto"},
	"paleo":         {part1Slug: "paleo"},
	"mediterranean": {part1Slug: "mediterranean"},
	"gluten-free":   {part1Slug: "gluten_free", belongsToRestrictions: true},
	"dairy-free":    {part1Slug: "dairy_free", belongsToRestrictions: true},
	"halal":         {part1Slug: "halal", belongsToRestrictions: true},
	"kosher":        {part1Slug: "kosher", belongsToRestrictions: true},
}

// part2AllergyToPart1Mapping maps overlapping Part 2 allergy slugs to Part 1 restriction slugs.
var part2AllergyToPart1Mapping = map[string]part1SlugMapping{
	"wheat-gluten": {part1Slug: "gluten_free", belongsToRestrictions: true},
	"milk-dairy":   {part1Slug: "dairy_free", belongsToRestrictions: true},
	"tree-nuts":    {part1Slug: "nut_allergy", belongsToRestrictions: true},
	"shellfish":    {part1Slug: "shellfish_allergy", belongsToRestrictions: true},
	"soy":          {part1Slug: "soy_free", belongsToRestrictions: true},
	"eggs":         {part1Slug: "egg_free", belongsToRestrictions: true},
}

// part1OnlyDietaryPreferenceTokens lists Part 1 dietary options with no Part 2 overlap that must be preserved.
var part1OnlyDietaryPreferenceTokens = map[string]struct{}{
	"intermittent_fasting": {},
}

// part1OnlyDietaryRestrictionTokens lists Part 1 restriction options with no Part 2 overlap that must be preserved.
var part1OnlyDietaryRestrictionTokens = map[string]struct{}{
	"low_sodium": {},
	"low_sugar":  {},
}

// normalizePart1HealthProfileToken lowercases, trims, and normalizes Part 1 tokens to underscore form.
func normalizePart1HealthProfileToken(rawToken string) string {
	normalized := strings.ToLower(strings.TrimSpace(rawToken))
	normalized = strings.ReplaceAll(normalized, "-", "_")
	normalized = strings.ReplaceAll(normalized, " ", "_")
	return normalized
}

// appendPreservedPart1OnlyOptions carries Part 1-only options from an existing Part 1 slice into mapped outputs.
func appendPreservedPart1OnlyOptions(
	existingTokens []string,
	part1Diets []string,
	part1Restrictions []string,
	seenDiets map[string]struct{},
	seenRestrictions map[string]struct{},
) ([]string, []string) {
	for _, rawToken := range existingTokens {
		normalizedToken := normalizePart1HealthProfileToken(rawToken)
		if _, isPart1OnlyDiet := part1OnlyDietaryPreferenceTokens[normalizedToken]; isPart1OnlyDiet {
			part1Diets = appendUniqueSlug(part1Diets, seenDiets, normalizedToken)
			continue
		}
		if _, isPart1OnlyRestriction := part1OnlyDietaryRestrictionTokens[normalizedToken]; isPart1OnlyRestriction {
			part1Restrictions = appendUniqueSlug(part1Restrictions, seenRestrictions, normalizedToken)
		}
	}
	return part1Diets, part1Restrictions
}

// MapNutritionPreferencesToHealthProfileSlugs maps overlapping Part 2 dietary preference and allergy slugs back
// to valid Part 1 HealthProfile slugs while preserving Part 1-only options already set on the existing profile.
func MapNutritionPreferencesToHealthProfileSlugs(
	part2Diets []string,
	part2Allergies []string,
	existingPart1Diets []string,
	existingPart1Restrictions []string,
) (part1Diets []string, part1Restrictions []string) {
	part1Diets = make([]string, 0)
	part1Restrictions = make([]string, 0)
	seenDiets := make(map[string]struct{})
	seenRestrictions := make(map[string]struct{})

	part1Diets, part1Restrictions = appendPreservedPart1OnlyOptions(
		existingPart1Diets,
		part1Diets,
		part1Restrictions,
		seenDiets,
		seenRestrictions,
	)
	part1Diets, part1Restrictions = appendPreservedPart1OnlyOptions(
		existingPart1Restrictions,
		part1Diets,
		part1Restrictions,
		seenDiets,
		seenRestrictions,
	)

	for _, rawDiet := range part2Diets {
		mapping, hasMapping := part2DietaryPreferenceToPart1Mapping[normalizeTaxonomyToken(rawDiet)]
		if !hasMapping {
			continue
		}
		if mapping.belongsToRestrictions {
			part1Restrictions = appendUniqueSlug(part1Restrictions, seenRestrictions, mapping.part1Slug)
		} else {
			part1Diets = appendUniqueSlug(part1Diets, seenDiets, mapping.part1Slug)
		}
	}

	for _, rawAllergy := range part2Allergies {
		mapping, hasMapping := part2AllergyToPart1Mapping[normalizeTaxonomyToken(rawAllergy)]
		if !hasMapping {
			continue
		}
		part1Restrictions = appendUniqueSlug(part1Restrictions, seenRestrictions, mapping.part1Slug)
	}

	return part1Diets, part1Restrictions
}

// MergeHealthProfileIntoNutritionPreferences replaces overlapping canonical Part 1-mapped slugs with updated
// Part 1 selections while preserving Part 2-only canonical slugs and all custom tags.
func MergeHealthProfileIntoNutritionPreferences(
	part1DietsJSON string,
	part1RestrictionsJSON string,
	existingPart2Diets []string,
	existingPart2Allergies []string,
) (mergedDiets []string, mergedAllergies []string) {
	mergedDiets = make([]string, 0, len(existingPart2Diets))
	mergedAllergies = make([]string, 0, len(existingPart2Allergies))
	seenDiets := make(map[string]struct{})
	seenAllergies := make(map[string]struct{})

	for _, existingDiet := range existingPart2Diets {
		normalizedDiet := strings.ToLower(strings.TrimSpace(existingDiet))
		if normalizedDiet == "" {
			continue
		}
		if _, isOverlapping := part2DietaryPreferenceToPart1Mapping[normalizedDiet]; isOverlapping {
			continue
		}
		mergedDiets = appendUniqueSlug(mergedDiets, seenDiets, normalizedDiet)
	}

	for _, existingAllergy := range existingPart2Allergies {
		normalizedAllergy := strings.ToLower(strings.TrimSpace(existingAllergy))
		if normalizedAllergy == "" {
			continue
		}
		if _, isOverlapping := part2AllergyToPart1Mapping[normalizedAllergy]; isOverlapping {
			continue
		}
		mergedAllergies = appendUniqueSlug(mergedAllergies, seenAllergies, normalizedAllergy)
	}

	normalizedPart1Diets, normalizedPart1Allergies := NormalizeHealthProfileDietaryAndAllergySlugs(
		part1DietsJSON,
		part1RestrictionsJSON,
	)
	for _, diet := range normalizedPart1Diets {
		mergedDiets = appendUniqueSlug(mergedDiets, seenDiets, diet)
	}
	for _, allergy := range normalizedPart1Allergies {
		mergedAllergies = appendUniqueSlug(mergedAllergies, seenAllergies, allergy)
	}

	return mergedDiets, mergedAllergies
}

// calculateMifflinStJeorBMR computes basal metabolic rate (kcal/day) from weight (kg), height (cm), age, and gender.
func calculateMifflinStJeorBMR(weightKg float64, heightCm float64, age int, gender string) float64 {
	baseRate := (10.0 * weightKg) + (6.25 * heightCm) - (5.0 * float64(age))
	switch strings.ToLower(strings.TrimSpace(gender)) {
	case "male":
		return baseRate + 5.0
	case "female":
		return baseRate - 161.0
	default:
		return baseRate - 78.0
	}
}

// resolveActivityLevelMultiplier returns the standard Mifflin-St Jeor physical activity multiplier.
func resolveActivityLevelMultiplier(activityLevel string) float64 {
	switch strings.ToLower(strings.TrimSpace(activityLevel)) {
	case "sedentary":
		return 1.2
	case "light", "lightly_active":
		return 1.375
	case "moderate", "moderately_active":
		return 1.55
	case "active", "very_active":
		return 1.725
	case "extra_active", "athlete":
		return 1.9
	default:
		return 1.55
	}
}

// adjustTDEEForPrimaryGoal applies a goal-appropriate daily caloric deficit or surplus to TDEE
// and clamps the result within safe physiological and validation bounds [1200, 4800] kcal.
func adjustTDEEForPrimaryGoal(tdee float64, primaryGoal string, currentWeightKg float64, targetWeightKg float64) int {
	adjustedCalories := tdee
	switch strings.ToLower(strings.TrimSpace(primaryGoal)) {
	case "lose_weight", "weight_loss":
		adjustedCalories = tdee - 400.0
	case "gain_weight", "muscle_gain":
		adjustedCalories = tdee + 300.0
	default:
		if targetWeightKg > 0 && currentWeightKg-targetWeightKg >= 2.0 {
			adjustedCalories = tdee - 250.0
		} else if targetWeightKg > 0 && targetWeightKg-currentWeightKg >= 2.0 {
			adjustedCalories = tdee + 200.0
		}
	}

	roundedToTenKcal := int(math.Round(adjustedCalories/10.0) * 10.0)
	return clampIntegerToRange(roundedToTenKcal, 1200, 4800)
}

// calculateMacronutrientGramTargets computes daily protein, carbohydrate, and fat targets in grams
// respecting dietary preference ratios and clamping to API validation ranges.
func calculateMacronutrientGramTargets(
	calorieTarget int,
	primaryGoal string,
	dietaryPreferences []string,
) MacronutrientTargets {
	dietSet := make(map[string]struct{}, len(dietaryPreferences))
	for _, diet := range dietaryPreferences {
		dietSet[normalizeTaxonomyToken(diet)] = struct{}{}
	}

	proteinRatio := 0.25
	fatRatio := 0.30
	normalizedGoal := strings.ToLower(strings.TrimSpace(primaryGoal))

	if _, isKeto := dietSet["keto"]; isKeto {
		proteinRatio = 0.25
		fatRatio = 0.70
	} else if _, isLowCarb := dietSet["low-carb"]; isLowCarb {
		proteinRatio = 0.35
		fatRatio = 0.45
	} else if _, isHighProtein := dietSet["high-protein"]; isHighProtein || normalizedGoal == "muscle_gain" || normalizedGoal == "gain_weight" {
		proteinRatio = 0.30
		fatRatio = 0.30
	} else if _, isLowFat := dietSet["low-fat"]; isLowFat {
		proteinRatio = 0.25
		fatRatio = 0.20
	}

	proteinGrams := clampIntegerToRange(int(math.Round((float64(calorieTarget)*proteinRatio)/4.0)), 20, 400)
	fatsGrams := clampIntegerToRange(int(math.Round((float64(calorieTarget)*fatRatio)/9.0)), 15, 300)

	remainingCarbCalories := float64(calorieTarget - ((proteinGrams * 4) + (fatsGrams * 9)))
	if remainingCarbCalories < 0 {
		remainingCarbCalories = 0
	}
	carbsGrams := clampIntegerToRange(int(math.Round(remainingCarbCalories/4.0)), 0, 800)

	return MacronutrientTargets{
		Protein: proteinGrams,
		Carbs:   carbsGrams,
		Fats:    fatsGrams,
	}
}

// BuildDefaultPreferredMealTimesISO8601 builds canonical ISO 8601 (RFC3339) meal timestamps
// for breakfast, lunch, snack, and dinner localized to the provided IANA timezone.
func BuildDefaultPreferredMealTimesISO8601(timezone string) map[string]string {
	location := time.UTC
	trimmedTimezone := strings.TrimSpace(timezone)
	if trimmedTimezone != "" && !strings.EqualFold(trimmedTimezone, "Local") {
		if parsedLocation, locationError := time.LoadLocation(trimmedTimezone); locationError == nil && parsedLocation != nil {
			location = parsedLocation
		}
	}

	return map[string]string{
		"breakfast": time.Date(2026, time.January, 1, 8, 0, 0, 0, location).Format(time.RFC3339),
		"lunch":     time.Date(2026, time.January, 1, 12, 30, 0, 0, location).Format(time.RFC3339),
		"snack":     time.Date(2026, time.January, 1, 16, 0, 0, 0, location).Format(time.RFC3339),
		"dinner":    time.Date(2026, time.January, 1, 19, 0, 0, 0, location).Format(time.RFC3339),
	}
}

// clampIntegerToRange restricts value to the inclusive interval [minimumValue, maximumValue].
func clampIntegerToRange(value int, minimumValue int, maximumValue int) int {
	if value < minimumValue {
		return minimumValue
	}
	if value > maximumValue {
		return maximumValue
	}
	return value
}

// CalculateDeterministicNutritionDefaults computes deterministic Mifflin-St Jeor calorie and macronutrient
// targets, default 3-meal + 1-snack structure, and timezone-aware ISO 8601 meal times from a user's HealthProfile.
func CalculateDeterministicNutritionDefaults(
	profile *models.HealthProfile,
	dietaryPreferences []string,
	timezone string,
	fallbackUsed bool,
) *NutritionDefaultsResponse {
	weightKg := 70.0
	heightCm := 170.0
	age := 30
	gender := "other"
	activityLevel := "moderately_active"
	primaryGoal := "maintain_weight"
	targetWeightKg := 70.0

	if profile != nil {
		if profile.CurrentWeightKg > 0 {
			weightKg = profile.CurrentWeightKg
		}
		if profile.HeightCm > 0 {
			heightCm = profile.HeightCm
		}
		if profile.Age > 0 {
			age = profile.Age
		}
		if strings.TrimSpace(profile.Gender) != "" {
			gender = profile.Gender
		}
		if strings.TrimSpace(profile.ActivityLevel) != "" {
			activityLevel = profile.ActivityLevel
		}
		if strings.TrimSpace(profile.PrimaryGoal) != "" {
			primaryGoal = profile.PrimaryGoal
		}
		if profile.TargetWeightKg > 0 {
			targetWeightKg = profile.TargetWeightKg
		} else {
			targetWeightKg = weightKg
		}
	}

	bmr := calculateMifflinStJeorBMR(weightKg, heightCm, age, gender)
	tdee := bmr * resolveActivityLevelMultiplier(activityLevel)
	calorieTarget := adjustTDEEForPrimaryGoal(tdee, primaryGoal, weightKg, targetWeightKg)
	macroTargets := calculateMacronutrientGramTargets(calorieTarget, primaryGoal, dietaryPreferences)

	return &NutritionDefaultsResponse{
		CalorieTarget:        calorieTarget,
		MacronutrientTargets: macroTargets,
		MealsPerDay:          3,
		SnacksPerDay:         1,
		MealStructure:        []string{"breakfast", "lunch", "snack", "dinner"},
		PreferredMealTimes:   BuildDefaultPreferredMealTimesISO8601(timezone),
		CuisinePreferences:   []string{"Mediterranean", "Nordic", "Italian"},
		Rationale:            "Estimated from your Health Profile (age, height, weight, activity level, and goal) using the Mifflin-St Jeor formula.",
		FallbackUsed:         fallbackUsed,
	}
}
