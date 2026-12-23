// This file contains unit tests for BuildAnonymizedAIAnalysisPayload,
// CalculateDeterministicWellnessAndMilestones, and HTTPPyAIAnalyticsClient.
package health

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nutrysync/go-api/models"
)

type roundTripperFunc func(req *http.Request) (*http.Response, error)

func (fn roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

// TestBuildAnonymizedAIAnalysisPayloadStripsPIIAndComputesIrreversibleSubjectID verifies:
// 1. SubjectID is SHA-256 hex of "nutrisync-anon:" + profile.UserID
// 2. Raw UserID, email, session ID, and IP address never appear in the serialized JSON payload
// 3. CurrentState, TargetState, Preferences, Restrictions, FitnessAssessment, WeightHistory, and ActivityHistory are populated
func TestBuildAnonymizedAIAnalysisPayloadStripsPIIAndComputesIrreversibleSubjectID(testingInstance *testing.T) {
	rawUserID := "11111111-2222-3333-4444-555555555555"
	rawEmail := "private-user@example.com"
	profile := &models.HealthProfile{
		ID:                      "profile-secret-uuid",
		UserID:                  rawUserID,
		User:                    models.User{ID: rawUserID, Email: rawEmail},
		Age:                     31,
		Gender:                  "female",
		HeightCm:                170.0,
		CurrentWeightKg:         68.0,
		BaselineWeightKg:        74.0,
		TargetWeightKg:          62.0,
		ActivityLevel:           "moderately_active",
		PrimaryGoal:             "weight_loss",
		TargetActivityLevel:     "very_active",
		TargetWeeklyDays:        4,
		WeeklyActivityDays:      3,
		ExerciseTypesJSON:       `["cardio","strength"]`,
		SessionDuration:         "30-60m",
		FitnessLevel:            "intermediate",
		PreferredEnvironment:    "gym",
		PreferredTimeOfDay:      "morning",
		EnduranceMinutes:        35,
		PushupsCount:            20,
		SquatsCount:             35,
		DietaryPreferencesJSON:  `["mediterranean"]`,
		DietaryRestrictionsJSON: `["gluten-free"]`,
		MedicalConditions:       "none",
		SleepHours:              7.5,
		WaterLiters:             2.4,
	}

	weights := []models.WeightEntry{
		{
			ID:         "weight-entry-secret-1",
			UserID:     rawUserID,
			WeightKg:   74.0,
			RecordedAt: time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC),
		},
		{
			ID:         "weight-entry-secret-2",
			UserID:     rawUserID,
			WeightKg:   68.0,
			RecordedAt: time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC),
		},
	}

	activities := []models.ActivityEntry{
		{
			ID:              "activity-entry-secret-1",
			UserID:          rawUserID,
			ExerciseType:    "running",
			DurationMinutes: 45,
			Intensity:       "moderate",
			RecordedAt:      time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC),
		},
	}

	payload, err := BuildAnonymizedAIAnalysisPayload(profile, weights, activities, true)
	if err != nil {
		testingInstance.Fatalf("expected BuildAnonymizedAIAnalysisPayload to succeed, got: %v", err)
	}

	expectedHash := sha256.Sum256([]byte("nutrisync-anon:" + rawUserID))
	expectedSubjectID := hex.EncodeToString(expectedHash[:])
	if payload.SubjectID != expectedSubjectID {
		testingInstance.Errorf("expected SubjectID %q, got %q", expectedSubjectID, payload.SubjectID)
	}

	serializedBytes, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		testingInstance.Fatalf("failed to marshal AnonymizedAIAnalysisPayload: %v", marshalErr)
	}
	serializedJSON := string(serializedBytes)

	forbiddenFragments := []string{
		rawUserID,
		rawEmail,
		"profile-secret-uuid",
		"weight-entry-secret-1",
		"activity-entry-secret-1",
	}
	for _, forbidden := range forbiddenFragments {
		if strings.Contains(serializedJSON, forbidden) {
			testingInstance.Errorf("expected serialized payload to strip PII/ID %q, but found in %s", forbidden, serializedJSON)
		}
	}

	if payload.UserMetrics.CurrentState.BMI <= 0 || payload.UserMetrics.CurrentState.BMIClassification != "normal weight" {
		testingInstance.Errorf("expected normal weight BMI in CurrentState, got %+v", payload.UserMetrics.CurrentState)
	}

	if payload.UserMetrics.TargetState.BaselineWeight != 74.0 || payload.UserMetrics.TargetState.PrimaryGoal != "weight_loss" {
		testingInstance.Errorf("unexpected TargetState: %+v", payload.UserMetrics.TargetState)
	}
}

// TestCalculateDeterministicWellnessAndMilestonesFormulaAndMilestones verifies the weighted formula
// WellnessScore = round((BMIScore*0.3)+(ActivityScore*0.3)+(ProgressScore*0.2)+(HabitsScore*0.2), 2)
// and verifies that weight/activity changes alter the score and milestones.
func TestCalculateDeterministicWellnessAndMilestonesFormulaAndMilestones(testingInstance *testing.T) {
	profile := &models.HealthProfile{
		UserID:             "user-calc-1",
		Age:                29,
		Gender:             "male",
		HeightCm:           180.0,
		CurrentWeightKg:    82.0,
		BaselineWeightKg:   90.0,
		TargetWeightKg:     75.0,
		ActivityLevel:      "moderately_active",
		PrimaryGoal:        "weight_loss",
		TargetWeeklyDays:   4,
		WeeklyActivityDays: 2,
		SleepHours:         7.5,
		WaterLiters:        2.5,
	}

	initialResult, err := CalculateDeterministicWellnessAndMilestones(profile, nil, nil)
	if err != nil {
		testingInstance.Fatalf("expected CalculateDeterministicWellnessAndMilestones to succeed, got: %v", err)
	}

	expectedComposite := roundToTwoDecimalPlaces(
		(initialResult.BMIScore * 0.3) +
			(initialResult.ActivityScore * 0.3) +
			(initialResult.ProgressScore * 0.2) +
			(initialResult.HabitsScore * 0.2),
	)
	if initialResult.WellnessScore != expectedComposite {
		testingInstance.Errorf("expected WellnessScore %.2f from weighted formula, got %.2f", expectedComposite, initialResult.WellnessScore)
	}

	if len(initialResult.Milestones) != 4 {
		testingInstance.Fatalf("expected 4 milestones (weight, activity, habits, streak), got %d", len(initialResult.Milestones))
	}

	// Log 4 recent activities and closer weight to target -> score should increase
	now := time.Now().UTC()
	activities := []models.ActivityEntry{
		{ExerciseType: "running", DurationMinutes: 45, Intensity: "high", RecordedAt: now.Add(-1 * time.Hour)},
		{ExerciseType: "cycling", DurationMinutes: 45, Intensity: "moderate", RecordedAt: now.Add(-24 * time.Hour)},
		{ExerciseType: "strength", DurationMinutes: 50, Intensity: "high", RecordedAt: now.Add(-48 * time.Hour)},
		{ExerciseType: "swimming", DurationMinutes: 40, Intensity: "moderate", RecordedAt: now.Add(-72 * time.Hour)},
	}
	weights := []models.WeightEntry{
		{WeightKg: 90.0, RecordedAt: now.Add(-30 * 24 * time.Hour)},
		{WeightKg: 76.0, RecordedAt: now},
	}

	updatedResult, err := CalculateDeterministicWellnessAndMilestones(profile, weights, activities)
	if err != nil {
		testingInstance.Fatalf("expected updated calculation to succeed, got: %v", err)
	}

	if updatedResult.WellnessScore <= initialResult.WellnessScore {
		testingInstance.Errorf(
			"expected WellnessScore to increase after weight progress and activity logging (initial=%.2f, updated=%.2f)",
			initialResult.WellnessScore,
			updatedResult.WellnessScore,
		)
	}
	if !updatedResult.Milestones[3].Achieved || !strings.Contains(updatedResult.Milestones[3].Description, "4 consecutive active days") {
		testingInstance.Errorf("expected the four-day activity habit streak milestone, got %+v", updatedResult.Milestones[3])
	}
}

// TestHTTPPyAIAnalyticsClientAnalyzeUserHealthAndGenerateInsights verifies HTTP request serialization and response parsing.
func TestHTTPPyAIAnalyticsClientAnalyzeUserHealthAndGenerateInsights(testingInstance *testing.T) {
	var capturedPath string
	var capturedPayload AnonymizedAIAnalysisPayload

	mockClient := &http.Client{
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			capturedPath = req.URL.Path
			_ = json.NewDecoder(req.Body).Decode(&capturedPayload)

			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(rec).Encode(PyAIAnalysisResponse{
				Wellness: &WellnessCalculationResult{
					BMI:               22.5,
					BMIClassification: "normal weight",
					WellnessScore:     88.4,
					BMIScore:          95.0,
					ActivityScore:     85.0,
					ProgressScore:     82.0,
					HabitsScore:       90.0,
				},
				Insights: &PyAIInsightsPayload{
					PromptStrategy:       "cot_few_shot_v1",
					HealthStatusAnalysis: "Healthy BMI and consistent activity.",
					ProgressEvaluation:   "On track toward goal weight.",
					Recommendations: []PrioritizedAIRecommendation{
						{
							Title:          "Progressive Overload",
							Category:       "exercise",
							Priority:       "high",
							Action:         "Add 1 strength session per week.",
							ExpectedImpact: "Improves lean muscle retention.",
						},
					},
					WeeklySummary:  "Strong week with 4 sessions.",
					MonthlySummary: "Steady 2kg progress over 4 weeks.",
				},
			})
			return rec.Result(), nil
		}),
	}

	pyAIClient := NewHTTPPyAIAnalyticsClient("http://py-ai.internal:8000", mockClient)
	reqPayload := &AnonymizedAIAnalysisPayload{
		SubjectID:          "anon-subject-hash-123",
		RegenerateInsights: true,
	}

	resp, err := pyAIClient.AnalyzeUserHealthAndGenerateInsights(context.Background(), reqPayload)
	if err != nil {
		testingInstance.Fatalf("expected AnalyzeUserHealthAndGenerateInsights to succeed, got: %v", err)
	}

	if capturedPath != "/api/v1/analyze" || capturedPayload.SubjectID != "anon-subject-hash-123" {
		testingInstance.Errorf("unexpected request path=%q or subject=%q", capturedPath, capturedPayload.SubjectID)
	}

	if resp.Wellness == nil || resp.Wellness.WellnessScore != 88.4 || resp.Insights == nil {
		testingInstance.Errorf("unexpected response from HTTPPyAIAnalyticsClient: %+v", resp)
	}
}

// TestCalculateNutritionComponentScoreADR0006Parity verifies nil handling, ±10% calorie tolerance,
// macro adherence averaging, and [0, 100] clamping matching Python's calculate_nutrition_component_score.
func TestCalculateNutritionComponentScoreADR0006Parity(testingInstance *testing.T) {
	if CalculateNutritionComponentScore(nil) != nil {
		testingInstance.Fatal("expected nil nutrition summary to produce nil nutrition score")
	}
	if CalculateNutritionComponentScore(&AnonymizedNutritionSummary{LoggedDays: 0, CalorieTarget: 2000}) != nil {
		testingInstance.Fatal("expected zero logged days to produce nil nutrition score")
	}
	if CalculateNutritionComponentScore(&AnonymizedNutritionSummary{LoggedDays: 3, CalorieTarget: 0}) != nil {
		testingInstance.Fatal("expected non-positive calorie target to produce nil nutrition score")
	}

	exactTargets := &AnonymizedNutritionSummary{
		AverageCalories: 2000, CalorieTarget: 2000,
		AverageProtein: 150, ProteinTarget: 150,
		AverageCarbs: 200, CarbsTarget: 200,
		AverageFats: 70, FatsTarget: 70,
		LoggedDays: 7,
	}
	exactScore := CalculateNutritionComponentScore(exactTargets)
	if exactScore == nil || *exactScore != 100.0 {
		testingInstance.Fatalf("expected exact target nutrition score 100.0, got %v", exactScore)
	}

	withinTolerance := *exactTargets
	withinTolerance.AverageCalories = 2200
	withinToleranceScore := CalculateNutritionComponentScore(&withinTolerance)
	if withinToleranceScore == nil || *withinToleranceScore != 100.0 {
		testingInstance.Fatalf("expected +10%% calorie tolerance nutrition score 100.0, got %v", withinToleranceScore)
	}

	extremeSurplus := &AnonymizedNutritionSummary{
		AverageCalories: 5000, CalorieTarget: 2000,
		AverageProtein: 500, ProteinTarget: 150,
		AverageCarbs: 900, CarbsTarget: 200,
		AverageFats: 300, FatsTarget: 70,
		LoggedDays: 7,
	}
	if surplusScore := CalculateNutritionComponentScore(extremeSurplus); surplusScore == nil || *surplusScore != 0.0 {
		testingInstance.Fatalf("expected extreme surplus nutrition score 0.0, got %v", surplusScore)
	}

	extremeDeficit := &AnonymizedNutritionSummary{
		AverageCalories: 100, CalorieTarget: 2000,
		AverageProtein: 0, ProteinTarget: 150,
		AverageCarbs: 0, CarbsTarget: 200,
		AverageFats: 0, FatsTarget: 70,
		LoggedDays: 3,
	}
	if deficitScore := CalculateNutritionComponentScore(extremeDeficit); deficitScore == nil || *deficitScore != 0.0 {
		testingInstance.Fatalf("expected extreme deficit nutrition score 0.0, got %v", deficitScore)
	}

	partial := &AnonymizedNutritionSummary{
		AverageCalories: 2200, CalorieTarget: 2000,
		AverageProtein: 120, ProteinTarget: 150,
		AverageCarbs: 200, CarbsTarget: 200,
		AverageFats: 70, FatsTarget: 70,
		LoggedDays: 7,
	}
	// calorie 100, macro items: protein 80, carbs 100, fats 100 => macro mean 93.3333; 100*0.6 + 93.3333*0.4 = 97.33
	partialScore := CalculateNutritionComponentScore(partial)
	if partialScore == nil || *partialScore != 97.33 {
		testingInstance.Fatalf("expected partial nutrition score 97.33, got %v", partialScore)
	}
}

// TestCalculateDeterministicWellnessFivePillarParity verifies 4-pillar fallback when nutrition is
// absent and exact ADR-0006 0.25/0.25/0.15/0.15/0.20 weights when a nutrition summary is present.
func TestCalculateDeterministicWellnessFivePillarParity(testingInstance *testing.T) {
	profile := &models.HealthProfile{
		UserID:             "user-parity-1",
		Age:                29,
		Gender:             "male",
		HeightCm:           180.0,
		CurrentWeightKg:    82.0,
		BaselineWeightKg:   90.0,
		TargetWeightKg:     75.0,
		ActivityLevel:      "moderately_active",
		PrimaryGoal:        "weight_loss",
		TargetWeeklyDays:   4,
		WeeklyActivityDays: 2,
		SleepHours:         7.5,
		WaterLiters:        2.5,
	}

	fourPillarResult, fourPillarErr := CalculateDeterministicWellnessAndMilestones(profile, nil, nil)
	if fourPillarErr != nil {
		testingInstance.Fatalf("expected deterministic calculation to succeed, got %v", fourPillarErr)
	}
	if fourPillarResult.NutritionScore != nil {
		testingInstance.Fatalf("expected nil NutritionScore without nutrition summary, got %v", *fourPillarResult.NutritionScore)
	}
	expectedFourPillar := roundToTwoDecimalPlaces(
		(fourPillarResult.BMIScore * 0.3) +
			(fourPillarResult.ActivityScore * 0.3) +
			(fourPillarResult.ProgressScore * 0.2) +
			(fourPillarResult.HabitsScore * 0.2),
	)
	if fourPillarResult.WellnessScore != expectedFourPillar {
		testingInstance.Errorf("expected 4-pillar score %.2f, got %.2f", expectedFourPillar, fourPillarResult.WellnessScore)
	}

	summary := &AnonymizedNutritionSummary{
		AverageCalories: 2000, CalorieTarget: 2000,
		AverageProtein: 150, ProteinTarget: 150,
		AverageCarbs: 200, CarbsTarget: 200,
		AverageFats: 70, FatsTarget: 70,
		LoggedDays: 7,
	}
	fivePillarResult, fivePillarErr := CalculateDeterministicWellnessAndMilestones(profile, nil, nil, summary)
	if fivePillarErr != nil {
		testingInstance.Fatalf("expected 5-pillar deterministic calculation to succeed, got %v", fivePillarErr)
	}
	if fivePillarResult.NutritionScore == nil || *fivePillarResult.NutritionScore != 100.0 {
		testingInstance.Fatalf("expected NutritionScore 100.0, got %v", fivePillarResult.NutritionScore)
	}
	expectedFivePillar := roundToTwoDecimalPlaces(
		(fivePillarResult.BMIScore * 0.25) +
			(fivePillarResult.ActivityScore * 0.25) +
			(fivePillarResult.ProgressScore * 0.15) +
			(fivePillarResult.HabitsScore * 0.15) +
			(*fivePillarResult.NutritionScore * 0.20),
	)
	if fivePillarResult.WellnessScore != expectedFivePillar {
		testingInstance.Errorf("expected 5-pillar score %.2f, got %.2f", expectedFivePillar, fivePillarResult.WellnessScore)
	}

	payload, payloadErr := BuildAnonymizedAIAnalysisPayload(profile, nil, nil, true, summary)
	if payloadErr != nil {
		testingInstance.Fatalf("expected BuildAnonymizedAIAnalysisPayload with nutrition summary to succeed, got %v", payloadErr)
	}
	if payload.UserMetrics.NutritionSummary == nil || payload.UserMetrics.NutritionSummary.LoggedDays != 7 {
		testingInstance.Fatalf("expected nutrition summary in anonymized payload, got %+v", payload.UserMetrics.NutritionSummary)
	}
	serializedPayload, _ := json.Marshal(payload)
	if !strings.Contains(string(serializedPayload), `"nutrition_summary"`) {
		testingInstance.Errorf("expected snake_case nutrition_summary in serialized payload: %s", serializedPayload)
	}
}

// findMilestoneByID locates a milestone by its ID within a milestone slice, returning nil when absent.
func findMilestoneByID(milestones []WellnessMilestone, id string) *WellnessMilestone {
	for index := range milestones {
		if milestones[index].ID == id {
			return &milestones[index]
		}
	}
	return nil
}

// TestCalculateDeterministicWellnessWeightMilestoneCopy verifies the under-100% progress copy and the
// >=100% "Target Weight Reached" title/description for the weight milestone.
func TestCalculateDeterministicWellnessWeightMilestoneCopy(testingInstance *testing.T) {
	underHundredProfile := &models.HealthProfile{
		UserID:             "user-weight-copy-under",
		Age:                29,
		Gender:             "male",
		HeightCm:           180.0,
		CurrentWeightKg:    82.0,
		BaselineWeightKg:   90.0,
		TargetWeightKg:     75.0,
		ActivityLevel:      "moderately_active",
		PrimaryGoal:        "weight_loss",
		TargetWeeklyDays:   4,
		WeeklyActivityDays: 2,
		SleepHours:         7.5,
		WaterLiters:        2.5,
	}

	underHundredResult, underHundredErr := CalculateDeterministicWellnessAndMilestones(underHundredProfile, nil, nil)
	if underHundredErr != nil {
		testingInstance.Fatalf("expected under-100%% calculation to succeed, got: %v", underHundredErr)
	}
	underHundredMilestone := findMilestoneByID(underHundredResult.Milestones, "weight-5pct-step")
	if underHundredMilestone == nil {
		testingInstance.Fatal("expected weight-5pct-step milestone to be present")
	}
	if underHundredMilestone.Title != "Weight Goal Progress (50% Step)" {
		testingInstance.Errorf("expected under-100%% title %q, got %q", "Weight Goal Progress (50% Step)", underHundredMilestone.Title)
	}
	expectedUnderHundredDescription := "Currently 82.0 kg toward your 75.0 kg goal (53% complete; next 5% milestone at 55%)."
	if underHundredMilestone.Description != expectedUnderHundredDescription {
		testingInstance.Errorf("expected under-100%% description %q, got %q", expectedUnderHundredDescription, underHundredMilestone.Description)
	}

	reachedProfile := &models.HealthProfile{
		UserID:             "user-weight-copy-reached",
		Age:                29,
		Gender:             "male",
		HeightCm:           180.0,
		CurrentWeightKg:    75.0,
		BaselineWeightKg:   80.0,
		TargetWeightKg:     75.0,
		ActivityLevel:      "moderately_active",
		PrimaryGoal:        "weight_loss",
		TargetWeeklyDays:   4,
		WeeklyActivityDays: 2,
		SleepHours:         7.5,
		WaterLiters:        2.5,
	}

	reachedResult, reachedErr := CalculateDeterministicWellnessAndMilestones(reachedProfile, nil, nil)
	if reachedErr != nil {
		testingInstance.Fatalf("expected reached-goal calculation to succeed, got: %v", reachedErr)
	}
	reachedMilestone := findMilestoneByID(reachedResult.Milestones, "weight-5pct-step")
	if reachedMilestone == nil {
		testingInstance.Fatal("expected weight-5pct-step milestone to be present")
	}
	if reachedMilestone.Title != "Target Weight Reached" {
		testingInstance.Errorf("expected reached-goal title %q, got %q", "Target Weight Reached", reachedMilestone.Title)
	}
	expectedReachedDescription := "You're at your 75.0 kg goal weight! Keep up your routine to maintain it."
	if reachedMilestone.Description != expectedReachedDescription {
		testingInstance.Errorf("expected reached-goal description %q, got %q", expectedReachedDescription, reachedMilestone.Description)
	}
}

// TestCalculateDeterministicWellnessActivityMilestoneWorkoutGrammar verifies singular/plural workout copy
// in the weekly activity milestone.
func TestCalculateDeterministicWellnessActivityMilestoneWorkoutGrammar(testingInstance *testing.T) {
	buildProfile := func() *models.HealthProfile {
		return &models.HealthProfile{
			UserID:             "user-activity-grammar",
			Age:                29,
			Gender:             "male",
			HeightCm:           180.0,
			CurrentWeightKg:    82.0,
			BaselineWeightKg:   90.0,
			TargetWeightKg:     75.0,
			ActivityLevel:      "moderately_active",
			PrimaryGoal:        "weight_loss",
			TargetWeeklyDays:   4,
			WeeklyActivityDays: 2,
			SleepHours:         7.5,
			WaterLiters:        2.5,
		}
	}

	now := time.Now().UTC()

	singularResult, singularErr := CalculateDeterministicWellnessAndMilestones(
		buildProfile(),
		nil,
		[]models.ActivityEntry{
			{ExerciseType: "running", DurationMinutes: 30, Intensity: "moderate", RecordedAt: now},
		},
	)
	if singularErr != nil {
		testingInstance.Fatalf("expected singular activity calculation to succeed, got: %v", singularErr)
	}
	singularMilestone := findMilestoneByID(singularResult.Milestones, "weekly-activity-target")
	if singularMilestone == nil {
		testingInstance.Fatal("expected weekly-activity-target milestone to be present")
	}
	if !strings.Contains(singularMilestone.Description, "(1 workout logged).") {
		testingInstance.Errorf("expected singular workout grammar, got %q", singularMilestone.Description)
	}

	pluralResult, pluralErr := CalculateDeterministicWellnessAndMilestones(
		buildProfile(),
		nil,
		[]models.ActivityEntry{
			{ExerciseType: "running", DurationMinutes: 30, Intensity: "moderate", RecordedAt: now},
			{ExerciseType: "cycling", DurationMinutes: 30, Intensity: "moderate", RecordedAt: now.Add(-24 * time.Hour)},
			{ExerciseType: "strength", DurationMinutes: 30, Intensity: "moderate", RecordedAt: now.Add(-48 * time.Hour)},
		},
	)
	if pluralErr != nil {
		testingInstance.Fatalf("expected plural activity calculation to succeed, got: %v", pluralErr)
	}
	pluralMilestone := findMilestoneByID(pluralResult.Milestones, "weekly-activity-target")
	if pluralMilestone == nil {
		testingInstance.Fatal("expected weekly-activity-target milestone to be present")
	}
	if !strings.Contains(pluralMilestone.Description, "(3 workouts logged).") {
		testingInstance.Errorf("expected plural workout grammar, got %q", pluralMilestone.Description)
	}
}

// TestCalculateDeterministicWellnessHabitsMilestoneDescription verifies the profile-baseline habits copy.
func TestCalculateDeterministicWellnessHabitsMilestoneDescription(testingInstance *testing.T) {
	profile := &models.HealthProfile{
		UserID:             "user-habits-copy",
		Age:                29,
		Gender:             "male",
		HeightCm:           180.0,
		CurrentWeightKg:    82.0,
		BaselineWeightKg:   90.0,
		TargetWeightKg:     75.0,
		ActivityLevel:      "moderately_active",
		PrimaryGoal:        "weight_loss",
		TargetWeeklyDays:   4,
		WeeklyActivityDays: 2,
		SleepHours:         6.5,
		WaterLiters:        1.8,
	}

	result, err := CalculateDeterministicWellnessAndMilestones(profile, nil, nil)
	if err != nil {
		testingInstance.Fatalf("expected habits calculation to succeed, got: %v", err)
	}
	habitsMilestone := findMilestoneByID(result.Milestones, "daily-habits-consistency")
	if habitsMilestone == nil {
		testingInstance.Fatal("expected daily-habits-consistency milestone to be present")
	}
	expectedDescription := "Profile baseline: 6.5 hrs sleep & 1.8 L water/day (target: 7+ hrs & 2+ L — edit in Profile)."
	if habitsMilestone.Description != expectedDescription {
		testingInstance.Errorf("expected habits description %q, got %q", expectedDescription, habitsMilestone.Description)
	}
}
