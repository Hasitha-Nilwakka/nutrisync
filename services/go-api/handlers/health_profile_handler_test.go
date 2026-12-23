// This file contains unit tests for HealthProfileHandler covering imperial-to-metric unit conversion
// (lbs -> kg, in -> cm), invalid BMI/negative weight rejection, duplicate activity timestamp 409 Conflict,
// historical weight logging with unique timestamps, and full GDPR health data JSON export.
package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nutrysync/go-api/auth"
	"nutrysync/go-api/health"
	"nutrysync/go-api/models"
	"nutrysync/go-api/repositories"
)

type inMemoryHealthProfileRepository struct {
	profilesByUserID map[string]*models.HealthProfile
	weightsByUserID  map[string][]models.WeightEntry
	activityByUserID map[string][]models.ActivityEntry
	wellnessByUserID map[string][]models.WellnessSnapshot
	insightsByUserID map[string][]models.AIInsightRecord
}

func newInMemoryHealthProfileRepository() *inMemoryHealthProfileRepository {
	return &inMemoryHealthProfileRepository{
		profilesByUserID: make(map[string]*models.HealthProfile),
		weightsByUserID:  make(map[string][]models.WeightEntry),
		activityByUserID: make(map[string][]models.ActivityEntry),
		wellnessByUserID: make(map[string][]models.WellnessSnapshot),
		insightsByUserID: make(map[string][]models.AIInsightRecord),
	}
}

func (repo *inMemoryHealthProfileRepository) FindHealthProfileByUserID(ctx context.Context, userID string) (*models.HealthProfile, error) {
	return repo.profilesByUserID[userID], nil
}

func (repo *inMemoryHealthProfileRepository) UpsertHealthProfileWithWeightEntry(
	ctx context.Context,
	profile *models.HealthProfile,
	weightEntry *models.WeightEntry,
) error {
	repo.profilesByUserID[profile.UserID] = profile
	repo.weightsByUserID[profile.UserID] = append(repo.weightsByUserID[profile.UserID], *weightEntry)
	return nil
}

func (repo *inMemoryHealthProfileRepository) UpdateHealthProfileDietaryPreferencesAndRestrictionsForUser(
	ctx context.Context,
	userID string,
	dietaryPreferencesJSON string,
	dietaryRestrictionsJSON string,
) error {
	if profile := repo.profilesByUserID[userID]; profile != nil {
		profile.DietaryPreferencesJSON = dietaryPreferencesJSON
		profile.DietaryRestrictionsJSON = dietaryRestrictionsJSON
	}
	return nil
}

func (repo *inMemoryHealthProfileRepository) CreateWeightEntry(ctx context.Context, entry *models.WeightEntry) error {
	repo.weightsByUserID[entry.UserID] = append(repo.weightsByUserID[entry.UserID], *entry)
	if profile := repo.profilesByUserID[entry.UserID]; profile != nil {
		profile.CurrentWeightKg = entry.WeightKg
	}
	return nil
}

func (repo *inMemoryHealthProfileRepository) ListWeightEntriesByUserID(ctx context.Context, userID string) ([]models.WeightEntry, error) {
	return repo.weightsByUserID[userID], nil
}

func (repo *inMemoryHealthProfileRepository) UpdateWeightEntryForUser(
	ctx context.Context,
	userID string,
	entryID string,
	updated *models.WeightEntry,
) (*models.WeightEntry, error) {
	entries := repo.weightsByUserID[userID]
	for index := range entries {
		if entries[index].ID != entryID {
			continue
		}
		updated.ID = entries[index].ID
		updated.UserID = entries[index].UserID
		updated.CreatedAt = entries[index].CreatedAt
		entries[index] = *updated
		repo.weightsByUserID[userID] = entries
		updatedCopy := *updated
		return &updatedCopy, nil
	}
	return nil, nil
}

func (repo *inMemoryHealthProfileRepository) DeleteWeightEntryForUser(ctx context.Context, userID string, entryID string) (bool, error) {
	entries := repo.weightsByUserID[userID]
	for index := range entries {
		if entries[index].ID != entryID {
			continue
		}
		remaining := append([]models.WeightEntry{}, entries[:index]...)
		remaining = append(remaining, entries[index+1:]...)
		repo.weightsByUserID[userID] = remaining
		return true, nil
	}
	return false, nil
}

func (repo *inMemoryHealthProfileRepository) UpdateHealthProfileCurrentWeightForUser(ctx context.Context, userID string, currentWeightKg float64) error {
	if profile := repo.profilesByUserID[userID]; profile != nil {
		profile.CurrentWeightKg = currentWeightKg
	}
	return nil
}

func (repo *inMemoryHealthProfileRepository) CreateActivityEntry(ctx context.Context, entry *models.ActivityEntry) error {
	for _, existing := range repo.activityByUserID[entry.UserID] {
		if existing.RecordedAt.Equal(entry.RecordedAt) {
			return repositories.ErrDuplicateActivityTimestamp
		}
	}
	repo.activityByUserID[entry.UserID] = append(repo.activityByUserID[entry.UserID], *entry)
	return nil
}

func (repo *inMemoryHealthProfileRepository) ListActivityEntriesByUserID(ctx context.Context, userID string) ([]models.ActivityEntry, error) {
	return repo.activityByUserID[userID], nil
}

func (repo *inMemoryHealthProfileRepository) UpdateActivityEntryForUser(
	ctx context.Context,
	userID string,
	entryID string,
	updated *models.ActivityEntry,
) (*models.ActivityEntry, error) {
	entries := repo.activityByUserID[userID]
	for index := range entries {
		if entries[index].ID != entryID {
			continue
		}
		for otherIndex := range entries {
			if otherIndex != index && entries[otherIndex].RecordedAt.Equal(updated.RecordedAt) {
				return nil, repositories.ErrDuplicateActivityTimestamp
			}
		}
		updated.ID = entries[index].ID
		updated.UserID = entries[index].UserID
		updated.CreatedAt = entries[index].CreatedAt
		entries[index] = *updated
		repo.activityByUserID[userID] = entries
		updatedCopy := *updated
		return &updatedCopy, nil
	}
	return nil, nil
}

func (repo *inMemoryHealthProfileRepository) DeleteActivityEntryForUser(ctx context.Context, userID string, entryID string) (bool, error) {
	entries := repo.activityByUserID[userID]
	for index := range entries {
		if entries[index].ID != entryID {
			continue
		}
		remaining := append([]models.ActivityEntry{}, entries[:index]...)
		remaining = append(remaining, entries[index+1:]...)
		repo.activityByUserID[userID] = remaining
		return true, nil
	}
	return false, nil
}

func (repo *inMemoryHealthProfileRepository) CreateWellnessSnapshot(ctx context.Context, snapshot *models.WellnessSnapshot) error {
	repo.wellnessByUserID[snapshot.UserID] = append(repo.wellnessByUserID[snapshot.UserID], *snapshot)
	return nil
}

func (repo *inMemoryHealthProfileRepository) ListWellnessSnapshotsByUserID(ctx context.Context, userID string) ([]models.WellnessSnapshot, error) {
	return repo.wellnessByUserID[userID], nil
}

func (repo *inMemoryHealthProfileRepository) CreateAIInsightRecord(ctx context.Context, record *models.AIInsightRecord) error {
	existing := repo.insightsByUserID[record.UserID]
	repo.insightsByUserID[record.UserID] = append([]models.AIInsightRecord{*record}, existing...)
	return nil
}

func (repo *inMemoryHealthProfileRepository) FindLatestAIInsightRecordByUserID(ctx context.Context, userID string) (*models.AIInsightRecord, error) {
	records := repo.insightsByUserID[userID]
	if len(records) == 0 {
		return nil, nil
	}
	latest := records[0]
	return &latest, nil
}

func (repo *inMemoryHealthProfileRepository) ListAIInsightRecordsByUserID(ctx context.Context, userID string) ([]models.AIInsightRecord, error) {
	return repo.insightsByUserID[userID], nil
}

type mockPyAIAnalyticsClient struct {
	shouldFail       bool
	capturedPayloads []*health.AnonymizedAIAnalysisPayload
}

func TestHealthSummariesIncludeActivityWellnessDeltaAndGoalProgress(testingInstance *testing.T) {
	now := time.Date(2026, time.December, 5, 12, 0, 0, 0, time.UTC)
	insights := &health.PyAIInsightsPayload{WeeklySummary: "Stay consistent.", MonthlySummary: "Maintain the trend."}
	profile := &models.HealthProfile{
		BaselineWeightKg: 80,
		CurrentWeightKg:  75,
		TargetWeightKg:   70,
		PrimaryGoal:      "weight_loss",
	}
	wellness := &health.WellnessCalculationResult{WellnessScore: 82.5}
	activities := []models.ActivityEntry{
		{DurationMinutes: 45, RecordedAt: now.AddDate(0, 0, -2)},
		{DurationMinutes: 30, RecordedAt: now.AddDate(0, 0, -10)},
	}
	prior := []models.WellnessSnapshot{{WellnessScore: 78, RecordedAt: now.AddDate(0, 0, -3)}}

	enrichHealthSummariesWithMeasuredProgress(insights, profile, wellness, activities, prior, now)

	for _, expected := range []string{
		"Over the past 7 days, you completed 1 workout (45 min).",
		"Your wellness score is 82.5 (up 4.5 pts)",
		"50% progress toward your weight loss goal.",
		"Stay consistent.",
	} {
		if !strings.Contains(insights.WeeklySummary, expected) {
			testingInstance.Errorf("expected weekly summary to contain %q, got %q", expected, insights.WeeklySummary)
		}
	}
	for _, expected := range []string{
		"Over the past 30 days, you completed 2 workouts (75 min).",
		"Your wellness score is 82.5 (up 4.5 pts)",
		"50% progress toward your weight loss goal.",
		"Maintain the trend.",
	} {
		if !strings.Contains(insights.MonthlySummary, expected) {
			testingInstance.Errorf("expected monthly summary to contain %q, got %q", expected, insights.MonthlySummary)
		}
	}
	if strings.Contains(insights.WeeklySummary, "AI note:") || strings.Contains(insights.MonthlySummary, "AI note:") {
		testingInstance.Errorf("expected summaries to omit robotic AI note prefix, got weekly=%q monthly=%q", insights.WeeklySummary, insights.MonthlySummary)
	}
}

func TestHealthSummariesHandleSteadyScoreAndRedundantActivityNotes(testingInstance *testing.T) {
	now := time.Date(2026, time.December, 5, 12, 0, 0, 0, time.UTC)
	insights := &health.PyAIInsightsPayload{
		WeeklySummary:  "Logged 1 workout this week.",
		MonthlySummary: "Completed 1 workout over the month.",
	}
	profile := &models.HealthProfile{
		BaselineWeightKg: 80,
		CurrentWeightKg:  75,
		TargetWeightKg:   70,
		PrimaryGoal:      "weight_loss",
	}
	wellness := &health.WellnessCalculationResult{WellnessScore: 80}
	activities := []models.ActivityEntry{
		{DurationMinutes: 45, RecordedAt: now.AddDate(0, 0, -2)},
	}
	prior := []models.WellnessSnapshot{{WellnessScore: 80.02, RecordedAt: now.AddDate(0, 0, -1)}}

	enrichHealthSummariesWithMeasuredProgress(insights, profile, wellness, activities, prior, now)

	expectedWeekly := "Over the past 7 days, you completed 1 workout (45 min). Your wellness score is 80.0 (steady) with 50% progress toward your weight loss goal."
	if insights.WeeklySummary != expectedWeekly {
		testingInstance.Errorf("expected weekly summary %q, got %q", expectedWeekly, insights.WeeklySummary)
	}
	expectedMonthly := "Over the past 30 days, you completed 1 workout (45 min). Your wellness score is 80.0 (steady) with 50% progress toward your weight loss goal."
	if insights.MonthlySummary != expectedMonthly {
		testingInstance.Errorf("expected monthly summary %q, got %q", expectedMonthly, insights.MonthlySummary)
	}
}

func (mock *mockPyAIAnalyticsClient) AnalyzeUserHealthAndGenerateInsights(
	ctx context.Context,
	payload *health.AnonymizedAIAnalysisPayload,
) (*health.PyAIAnalysisResponse, error) {
	mock.capturedPayloads = append(mock.capturedPayloads, payload)
	if mock.shouldFail {
		return nil, errors.New("py-ai service connection refused")
	}

	return &health.PyAIAnalysisResponse{
		Wellness: nil, // let deterministic wellness calculation or py-ai wellness be verified
		Insights: &health.PyAIInsightsPayload{
			PromptStrategy:       "cot_few_shot_v1",
			HealthStatusAnalysis: "Goal-focused analysis for " + payload.UserMetrics.TargetState.PrimaryGoal,
			ProgressEvaluation:   "Progress evaluation toward target weight.",
			Recommendations: []health.PrioritizedAIRecommendation{
				{
					Title:          "Prioritize Protein & Recovery",
					Category:       "nutrition",
					Priority:       "high",
					Action:         "Consume 1.6g/kg protein daily.",
					ExpectedImpact: "Supports lean mass and satiety.",
				},
			},
			WeeklySummary:  "Weekly summary for " + payload.UserMetrics.TargetState.PrimaryGoal,
			MonthlySummary: "Monthly summary for " + payload.UserMetrics.TargetState.PrimaryGoal,
		},
	}, nil
}

// TestHealthProfileHandlerImperialConversionInvalidBMIAndDuplicateActivityConflict verifies:
// 1. Saving a health profile with imperial units (70 in -> 177.80 cm, 154.32 lbs -> 70.00 kg)
// 2. Rejecting negative/unrealistic weights and heights with 400 Bad Request
// 3. Rejecting duplicate activity timestamps with 409 Conflict
// 4. Exporting all user health data (profile + weight entries + activity entries) via GET /api/health/export
func TestHealthProfileHandlerImperialConversionInvalidBMIAndDuplicateActivityConflict(testingInstance *testing.T) {
	jwtSecret := "test-health-profile-jwt-secret"
	userID := "user-health-1"
	sessionID := "session-health-1"

	healthRepo := newInMemoryHealthProfileRepository()
	sessionRepo := &mockUserSessionRepository{
		activeSessionByID: &models.Session{
			ID:        sessionID,
			UserID:    userID,
			Revoked:   false,
			ExpiresAt: time.Now().UTC().Add(time.Hour),
			User: models.User{
				ID:        userID,
				Email:     "athlete@example.com",
				Consented: true,
			},
		},
	}

	handler, initErr := NewHealthProfileHandler(healthRepo, sessionRepo, jwtSecret)
	if initErr != nil {
		testingInstance.Fatalf("expected NewHealthProfileHandler to succeed, got: %v", initErr)
	}

	accessToken, _ := auth.GenerateSignedAccessToken(userID, sessionID, jwtSecret, 15*time.Minute)

	// 1. Save profile with imperial units (in & lbs)
	savePayload := SaveHealthProfileRequestPayload{
		Age:                  28,
		Gender:               "male",
		Height:               70.0,
		HeightUnit:           "in",
		CurrentWeight:        154.32,
		TargetWeight:         145.0,
		WeightUnit:           "lbs",
		OccupationType:       "desk",
		ActivityLevel:        "moderately_active",
		PrimaryGoal:          "general_fitness",
		TargetActivityLevel:  "very_active",
		TargetWeeklyDays:     4,
		WeeklyActivityDays:   3,
		ExerciseTypes:        []string{"cardio", "strength"},
		SessionDuration:      "30-60m",
		FitnessLevel:         "intermediate",
		PreferredEnvironment: "gym",
		PreferredTimeOfDay:   "morning",
		EnduranceMinutes:     30,
		PushupsCount:         25,
		SquatsCount:          40,
		DietaryPreferences:   []string{"high-protein"},
		DietaryRestrictions:  []string{"lactose-intolerant"},
		SleepHours:           7.5,
		WaterLiters:          2.5,
	}
	saveBody, _ := json.Marshal(savePayload)
	saveReq := httptest.NewRequest(http.MethodPost, "/api/health/profile", bytes.NewReader(saveBody))
	saveReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	saveRec := httptest.NewRecorder()
	handler.HandleSaveHealthProfile(saveRec, saveReq)

	if saveRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK saving imperial health profile, got %d (%s)", saveRec.Code, saveRec.Body.String())
	}

	var savedProfile HealthProfileResponsePayload
	if decodeErr := json.Unmarshal(saveRec.Body.Bytes(), &savedProfile); decodeErr != nil {
		testingInstance.Fatalf("failed to decode saved profile response: %v", decodeErr)
	}

	if savedProfile.HeightCm != 177.8 || savedProfile.CurrentWeightKg != 70.0 {
		testingInstance.Errorf("expected HeightCm=177.80 and CurrentWeightKg=70.00, got height=%.2f weight=%.2f", savedProfile.HeightCm, savedProfile.CurrentWeightKg)
	}

	if savedProfile.BMIClassification != "normal weight" {
		testingInstance.Errorf("expected normal weight BMI classification, got %q", savedProfile.BMIClassification)
	}

	// 2. Reject negative weight on POST /api/health/weight with 400 Bad Request
	negWeightBody, _ := json.Marshal(LogWeightEntryRequestPayload{Weight: -50, Unit: "kg"})
	negWeightReq := httptest.NewRequest(http.MethodPost, "/api/health/weight", bytes.NewReader(negWeightBody))
	negWeightReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	negWeightRec := httptest.NewRecorder()
	handler.HandleLogWeightEntry(negWeightRec, negWeightReq)

	if negWeightRec.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 Bad Request for negative weight, got %d", negWeightRec.Code)
	}

	// 3. Log activity entry and verify duplicate timestamp returns 409 Conflict
	activityTimestamp := time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)
	actPayload := LogActivityEntryRequestPayload{
		ExerciseType:    "running",
		DurationMinutes: 40,
		Intensity:       "high",
		RecordedAt:      activityTimestamp,
	}
	actBody, _ := json.Marshal(actPayload)
	actReq1 := httptest.NewRequest(http.MethodPost, "/api/health/activity", bytes.NewReader(actBody))
	actReq1.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	actRec1 := httptest.NewRecorder()
	handler.HandleLogActivityEntry(actRec1, actReq1)

	if actRec1.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created for first activity entry, got %d (%s)", actRec1.Code, actRec1.Body.String())
	}

	actReq2 := httptest.NewRequest(http.MethodPost, "/api/health/activity", bytes.NewReader(actBody))
	actReq2.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	actRec2 := httptest.NewRecorder()
	handler.HandleLogActivityEntry(actRec2, actReq2)

	if actRec2.Code != http.StatusConflict {
		testingInstance.Fatalf("expected 409 Conflict for duplicate activity timestamp, got %d (%s)", actRec2.Code, actRec2.Body.String())
	}

	// 4. Verify GDPR Export (GET /api/health/export)
	exportReq := httptest.NewRequest(http.MethodGet, "/api/health/export", nil)
	exportReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	exportRec := httptest.NewRecorder()
	handler.HandleExportUserHealthData(exportRec, exportReq)

	if exportRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK from GET /api/health/export, got %d", exportRec.Code)
	}

	var exportData GDPRHealthDataExportResponsePayload
	if decodeErr := json.Unmarshal(exportRec.Body.Bytes(), &exportData); decodeErr != nil {
		testingInstance.Fatalf("failed to decode GDPR export payload: %v", decodeErr)
	}

	if exportData.User.Email != "athlete@example.com" || exportData.HealthProfile == nil {
		testingInstance.Fatalf("expected user metadata and healthProfile in GDPR export, got %+v", exportData)
	}

	if len(exportData.WeightEntries) != 1 || len(exportData.ActivityEntries) != 1 {
		testingInstance.Fatalf("expected 1 weightEntry and 1 activityEntry in GDPR export, got weights=%d activities=%d", len(exportData.WeightEntries), len(exportData.ActivityEntries))
	}

	if len(exportData.WellnessHistory) < 1 || exportData.WellnessHistory[0].RecordedAt.IsZero() {
		testingInstance.Fatalf("expected wellnessHistory with recordedAt timestamps in GDPR export, got %d entries", len(exportData.WellnessHistory))
	}
}

// TestHealthProfileHandlerWellnessRecalculationGoalChangeVersioningAndCachedFallback verifies:
//  1. Outbound py-ai payloads strip PII (email, raw user ID, session ID)
//  2. Saving a profile, logging activity, and logging weight each append a recalculated WellnessSnapshot
//  3. Updating PrimaryGoal triggers a new versioned AIInsightRecord (Version = prevVersion + 1)
//  4. When py-ai returns an error, GET /api/health/dashboard and POST /api/health/insights/regenerate
//     gracefully serve the latest cached AIInsightRecord with isCachedFallback: true and 200 OK
func TestHealthProfileHandlerWellnessRecalculationGoalChangeVersioningAndCachedFallback(testingInstance *testing.T) {
	jwtSecret := "test-orchestrator-jwt-secret"
	userID := "secret-raw-user-uuid-999"
	sessionID := "secret-session-uuid-888"
	userEmail := "sensitive-pii-user@example.com"

	healthRepo := newInMemoryHealthProfileRepository()
	sessionRepo := &mockUserSessionRepository{
		activeSessionByID: &models.Session{
			ID:        sessionID,
			UserID:    userID,
			Revoked:   false,
			ExpiresAt: time.Now().UTC().Add(time.Hour),
			User: models.User{
				ID:        userID,
				Email:     userEmail,
				Consented: true,
			},
		},
	}

	mockAIClient := &mockPyAIAnalyticsClient{}
	handler, initErr := NewHealthProfileHandler(healthRepo, sessionRepo, jwtSecret, mockAIClient)
	if initErr != nil {
		testingInstance.Fatalf("expected NewHealthProfileHandler to succeed, got: %v", initErr)
	}

	accessToken, _ := auth.GenerateSignedAccessToken(userID, sessionID, jwtSecret, 15*time.Minute)

	// Step 1: Save initial profile (PrimaryGoal = "weight_loss")
	initialProfile := SaveHealthProfileRequestPayload{
		Age:                 30,
		Gender:              "female",
		Height:              165.0,
		HeightUnit:          "cm",
		CurrentWeight:       75.0,
		TargetWeight:        63.0,
		WeightUnit:          "kg",
		ActivityLevel:       "lightly_active",
		PrimaryGoal:         "weight_loss",
		TargetActivityLevel: "moderately_active",
		TargetWeeklyDays:    4,
		WeeklyActivityDays:  1,
		SleepHours:          7.0,
		WaterLiters:         2.0,
	}
	profileBody, _ := json.Marshal(initialProfile)
	profileReq := httptest.NewRequest(http.MethodPost, "/api/health/profile", bytes.NewReader(profileBody))
	profileReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	profileRec := httptest.NewRecorder()
	handler.HandleSaveHealthProfile(profileRec, profileReq)

	if profileRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK saving profile, got %d (%s)", profileRec.Code, profileRec.Body.String())
	}

	if len(mockAIClient.capturedPayloads) != 1 {
		testingInstance.Fatalf("expected 1 outbound py-ai call on profile save, got %d", len(mockAIClient.capturedPayloads))
	}

	serializedOutbound, _ := json.Marshal(mockAIClient.capturedPayloads[0])
	if strings.Contains(string(serializedOutbound), userID) ||
		strings.Contains(string(serializedOutbound), userEmail) ||
		strings.Contains(string(serializedOutbound), sessionID) {
		testingInstance.Fatalf("outbound py-ai payload leaked PII: %s", string(serializedOutbound))
	}

	// Step 2: Log activity and weight entries -> verify wellness history grows and score updates
	now := time.Now().UTC()
	for i := 0; i < 3; i++ {
		actBody, _ := json.Marshal(LogActivityEntryRequestPayload{
			ExerciseType:    "running",
			DurationMinutes: 45,
			Intensity:       "high",
			RecordedAt:      now.Add(time.Duration(i+1) * time.Minute),
		})
		actReq := httptest.NewRequest(http.MethodPost, "/api/health/activity", bytes.NewReader(actBody))
		actReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		actRec := httptest.NewRecorder()
		handler.HandleLogActivityEntry(actRec, actReq)
		if actRec.Code != http.StatusCreated {
			testingInstance.Fatalf("expected 201 Created logging activity, got %d", actRec.Code)
		}
	}

	weightBody, _ := json.Marshal(LogWeightEntryRequestPayload{Weight: 71.0, Unit: "kg"})
	weightReq := httptest.NewRequest(http.MethodPost, "/api/health/weight", bytes.NewReader(weightBody))
	weightReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	weightRec := httptest.NewRecorder()
	handler.HandleLogWeightEntry(weightRec, weightReq)
	if weightRec.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created logging weight, got %d", weightRec.Code)
	}

	snapshots, _ := healthRepo.ListWellnessSnapshotsByUserID(context.Background(), userID)
	if len(snapshots) != 5 {
		testingInstance.Fatalf("expected 5 WellnessSnapshots (1 profile + 3 activities + 1 weight), got %d", len(snapshots))
	}
	if snapshots[len(snapshots)-1].WellnessScore <= snapshots[0].WellnessScore {
		testingInstance.Errorf(
			"expected latest WellnessScore (%.2f) to exceed initial WellnessScore (%.2f) after activity + weight progress",
			snapshots[len(snapshots)-1].WellnessScore,
			snapshots[0].WellnessScore,
		)
	}

	// Step 3: Update PrimaryGoal -> creates Version 2 AIInsightRecord
	updatedProfile := initialProfile
	updatedProfile.CurrentWeight = 71.0
	updatedProfile.PrimaryGoal = "muscle_gain"
	updatedBody, _ := json.Marshal(updatedProfile)
	updateReq := httptest.NewRequest(http.MethodPut, "/api/health/profile", bytes.NewReader(updatedBody))
	updateReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	updateRec := httptest.NewRecorder()
	handler.HandleSaveHealthProfile(updateRec, updateReq)
	if updateRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK updating profile goal, got %d", updateRec.Code)
	}

	latestInsight, _ := healthRepo.FindLatestAIInsightRecordByUserID(context.Background(), userID)
	if latestInsight == nil || latestInsight.Version != 2 || latestInsight.PrimaryGoalSnapshot != "muscle_gain" {
		testingInstance.Fatalf("expected Version 2 AIInsightRecord for muscle_gain, got %+v", latestInsight)
	}

	// Step 4: Simulate py-ai outage and verifyPOST /api/health/insights/regenerate and GET /api/health/dashboard serve cached fallback
	mockAIClient.shouldFail = true

	regenReq := httptest.NewRequest(http.MethodPost, "/api/health/insights/regenerate", nil)
	regenReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	regenRec := httptest.NewRecorder()
	handler.HandleRegenerateAIInsights(regenRec, regenReq)

	if regenRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK on regenerate fallback when py-ai is down, got %d", regenRec.Code)
	}

	var regenResp RegenerateAIInsightsResponsePayload
	if err := json.Unmarshal(regenRec.Body.Bytes(), &regenResp); err != nil {
		testingInstance.Fatalf("failed to decode RegenerateAIInsightsResponsePayload: %v", err)
	}

	if regenResp.AIServiceAvailable || !regenResp.IsCachedFallback || regenResp.LatestInsights == nil || regenResp.LatestInsights.Version != 2 {
		testingInstance.Errorf("expected cached fallback insight Version 2 when py-ai fails, got %+v", regenResp)
	}

	dashReq := httptest.NewRequest(http.MethodGet, "/api/health/dashboard", nil)
	dashReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	dashRec := httptest.NewRecorder()
	handler.HandleGetHealthDashboard(dashRec, dashReq)

	if dashRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK from GET /api/health/dashboard, got %d", dashRec.Code)
	}

	var dashResp HealthDashboardResponsePayload
	if err := json.Unmarshal(dashRec.Body.Bytes(), &dashResp); err != nil {
		testingInstance.Fatalf("failed to decode HealthDashboardResponsePayload: %v", err)
	}

	if dashResp.HealthProfile == nil || dashResp.LatestWellness == nil || dashResp.LatestInsights == nil || len(dashResp.InsightHistory) != 2 {
		testingInstance.Errorf("unexpected dashboard payload: %+v", dashResp)
	}
}

// buildAuthenticatedHealthProfileTestHandler constructs a HealthProfileHandler with a single active session.
func buildAuthenticatedHealthProfileTestHandler(
	testingInstance *testing.T,
	healthRepo *inMemoryHealthProfileRepository,
	userID string,
	sessionID string,
	jwtSecret string,
) (*HealthProfileHandler, string) {
	testingInstance.Helper()

	sessionRepo := &mockUserSessionRepository{
		activeSessionByID: &models.Session{
			ID:        sessionID,
			UserID:    userID,
			Revoked:   false,
			ExpiresAt: time.Now().UTC().Add(time.Hour),
			User: models.User{
				ID:        userID,
				Email:     "entries-user@example.com",
				Consented: true,
			},
		},
	}
	handler, initError := NewHealthProfileHandler(healthRepo, sessionRepo, jwtSecret)
	if initError != nil {
		testingInstance.Fatalf("expected NewHealthProfileHandler to succeed, got: %v", initError)
	}
	accessToken, _ := auth.GenerateSignedAccessToken(userID, sessionID, jwtSecret, 15*time.Minute)
	return handler, accessToken
}

// TestHealthProfileHandlerUpdateAndDeleteWeightEntries verifies weight entry update/delete,
// profile current weight synchronization, cross-user 404 isolation, and unauthenticated 401 rejection.
func TestHealthProfileHandlerUpdateAndDeleteWeightEntries(testingInstance *testing.T) {
	jwtSecret := "test-weight-edit-jwt-secret"
	userID := "weight-owner-user"
	otherUserID := "weight-other-user"
	healthRepo := newInMemoryHealthProfileRepository()

	firstTimestamp := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	secondTimestamp := firstTimestamp.Add(24 * time.Hour)
	healthRepo.profilesByUserID[userID] = &models.HealthProfile{
		ID:                "profile-weight-1",
		UserID:            userID,
		HeightCm:          175,
		CurrentWeightKg:   70,
		BaselineWeightKg:  80,
		TargetWeightKg:    68,
		PrimaryGoal:       "weight_loss",
		AllowAIProcessing: false,
	}
	healthRepo.weightsByUserID[userID] = []models.WeightEntry{
		{ID: "weight-old", UserID: userID, WeightKg: 75, RawValue: 75, RawUnit: "kg", RecordedAt: firstTimestamp},
		{ID: "weight-new", UserID: userID, WeightKg: 70, RawValue: 70, RawUnit: "kg", RecordedAt: secondTimestamp},
	}
	healthRepo.weightsByUserID[otherUserID] = []models.WeightEntry{
		{ID: "weight-other", UserID: otherUserID, WeightKg: 82, RawValue: 82, RawUnit: "kg", RecordedAt: firstTimestamp},
	}

	handler, accessToken := buildAuthenticatedHealthProfileTestHandler(testingInstance, healthRepo, userID, "session-weight-1", jwtSecret)

	// Unauthenticated PUT and DELETE are rejected with 401.
	unauthenticatedUpdateReq := httptest.NewRequest(http.MethodPut, "/api/health/weight/weight-old", bytes.NewReader([]byte(`{"weight":76,"unit":"kg"}`)))
	unauthenticatedUpdateReq.SetPathValue("id", "weight-old")
	unauthenticatedUpdateRec := httptest.NewRecorder()
	handler.HandleUpdateWeightEntry(unauthenticatedUpdateRec, unauthenticatedUpdateReq)
	if unauthenticatedUpdateRec.Code != http.StatusUnauthorized {
		testingInstance.Fatalf("expected 401 for unauthenticated weight update, got %d", unauthenticatedUpdateRec.Code)
	}

	unauthenticatedDeleteReq := httptest.NewRequest(http.MethodDelete, "/api/health/weight/weight-old", nil)
	unauthenticatedDeleteReq.SetPathValue("id", "weight-old")
	unauthenticatedDeleteRec := httptest.NewRecorder()
	handler.HandleDeleteWeightEntry(unauthenticatedDeleteRec, unauthenticatedDeleteReq)
	if unauthenticatedDeleteRec.Code != http.StatusUnauthorized {
		testingInstance.Fatalf("expected 401 for unauthenticated weight delete, got %d", unauthenticatedDeleteRec.Code)
	}

	// Update the older entry; latest entry remains weight-new (70 kg).
	updateBody, _ := json.Marshal(LogWeightEntryRequestPayload{Weight: 76, Unit: "kg", RecordedAt: &firstTimestamp})
	updateReq := httptest.NewRequest(http.MethodPut, "/api/health/weight/weight-old", bytes.NewReader(updateBody))
	updateReq.SetPathValue("id", "weight-old")
	updateReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	updateRec := httptest.NewRecorder()
	handler.HandleUpdateWeightEntry(updateRec, updateReq)
	if updateRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 updating weight entry, got %d (%s)", updateRec.Code, updateRec.Body.String())
	}
	var updatedWeight models.WeightEntry
	if decodeError := json.Unmarshal(updateRec.Body.Bytes(), &updatedWeight); decodeError != nil {
		testingInstance.Fatalf("failed to decode updated weight entry: %v", decodeError)
	}
	if updatedWeight.ID != "weight-old" || updatedWeight.WeightKg != 76 {
		testingInstance.Errorf("expected updated weight-old with 76 kg, got %+v", updatedWeight)
	}
	if healthRepo.profilesByUserID[userID].CurrentWeightKg != 70 {
		testingInstance.Errorf("expected CurrentWeightKg to stay at latest entry 70, got %.2f", healthRepo.profilesByUserID[userID].CurrentWeightKg)
	}

	// Invalid bounds are rejected with 400.
	invalidWeightBody, _ := json.Marshal(LogWeightEntryRequestPayload{Weight: 500, Unit: "kg", RecordedAt: &firstTimestamp})
	invalidWeightReq := httptest.NewRequest(http.MethodPut, "/api/health/weight/weight-old", bytes.NewReader(invalidWeightBody))
	invalidWeightReq.SetPathValue("id", "weight-old")
	invalidWeightReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	invalidWeightRec := httptest.NewRecorder()
	handler.HandleUpdateWeightEntry(invalidWeightRec, invalidWeightReq)
	if invalidWeightRec.Code != http.StatusBadRequest {
		testingInstance.Fatalf("expected 400 for out-of-range weight, got %d", invalidWeightRec.Code)
	}

	// Updating another user's entry returns 404 and leaves it intact.
	otherUpdateBody, _ := json.Marshal(LogWeightEntryRequestPayload{Weight: 60, Unit: "kg", RecordedAt: &firstTimestamp})
	otherUpdateReq := httptest.NewRequest(http.MethodPut, "/api/health/weight/weight-other", bytes.NewReader(otherUpdateBody))
	otherUpdateReq.SetPathValue("id", "weight-other")
	otherUpdateReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	otherUpdateRec := httptest.NewRecorder()
	handler.HandleUpdateWeightEntry(otherUpdateRec, otherUpdateReq)
	if otherUpdateRec.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 updating another user's weight entry, got %d", otherUpdateRec.Code)
	}
	if healthRepo.weightsByUserID[otherUserID][0].WeightKg != 82 {
		testingInstance.Fatalf("expected other user's weight entry to remain unchanged")
	}

	// Deleting another user's entry returns 404 and leaves it intact.
	otherDeleteReq := httptest.NewRequest(http.MethodDelete, "/api/health/weight/weight-other", nil)
	otherDeleteReq.SetPathValue("id", "weight-other")
	otherDeleteReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	otherDeleteRec := httptest.NewRecorder()
	handler.HandleDeleteWeightEntry(otherDeleteRec, otherDeleteReq)
	if otherDeleteRec.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 deleting another user's weight entry, got %d", otherDeleteRec.Code)
	}
	if len(healthRepo.weightsByUserID[otherUserID]) != 1 {
		testingInstance.Fatalf("expected other user's weight entry to remain after cross-user delete attempt")
	}

	// Deleting the latest entry syncs CurrentWeightKg to the latest remaining entry (76 kg).
	deleteLatestReq := httptest.NewRequest(http.MethodDelete, "/api/health/weight/weight-new", nil)
	deleteLatestReq.SetPathValue("id", "weight-new")
	deleteLatestReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	deleteLatestRec := httptest.NewRecorder()
	handler.HandleDeleteWeightEntry(deleteLatestRec, deleteLatestReq)
	if deleteLatestRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 deleting weight entry, got %d (%s)", deleteLatestRec.Code, deleteLatestRec.Body.String())
	}
	if healthRepo.profilesByUserID[userID].CurrentWeightKg != 76 {
		testingInstance.Errorf("expected CurrentWeightKg to sync to 76 after deleting latest entry, got %.2f", healthRepo.profilesByUserID[userID].CurrentWeightKg)
	}

	// Deleting the last remaining entry keeps CurrentWeightKg unchanged and removes the entry.
	deleteLastReq := httptest.NewRequest(http.MethodDelete, "/api/health/weight/weight-old", nil)
	deleteLastReq.SetPathValue("id", "weight-old")
	deleteLastReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	deleteLastRec := httptest.NewRecorder()
	handler.HandleDeleteWeightEntry(deleteLastRec, deleteLastReq)
	if deleteLastRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 deleting final weight entry, got %d", deleteLastRec.Code)
	}
	if len(healthRepo.weightsByUserID[userID]) != 0 {
		testingInstance.Errorf("expected all weight entries removed, got %d", len(healthRepo.weightsByUserID[userID]))
	}
	if healthRepo.profilesByUserID[userID].CurrentWeightKg != 76 {
		testingInstance.Errorf("expected CurrentWeightKg to remain 76 when no entries remain, got %.2f", healthRepo.profilesByUserID[userID].CurrentWeightKg)
	}

	// Deleting a missing entry returns 404.
	missingDeleteReq := httptest.NewRequest(http.MethodDelete, "/api/health/weight/missing-weight", nil)
	missingDeleteReq.SetPathValue("id", "missing-weight")
	missingDeleteReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	missingDeleteRec := httptest.NewRecorder()
	handler.HandleDeleteWeightEntry(missingDeleteRec, missingDeleteReq)
	if missingDeleteRec.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 deleting missing weight entry, got %d", missingDeleteRec.Code)
	}

	// WellnessSnapshots were recalculated on mutations (2 updates/deletes succeeded before final check).
	if len(healthRepo.wellnessByUserID[userID]) < 3 {
		testingInstance.Errorf("expected wellness snapshots recalculated after weight mutations, got %d", len(healthRepo.wellnessByUserID[userID]))
	}
}

// TestHealthProfileHandlerUpdateAndDeleteActivityEntries verifies activity entry update/delete,
// duplicate timestamp 409, validation errors, cross-user 404 isolation, and unauthenticated 401 rejection.
func TestHealthProfileHandlerUpdateAndDeleteActivityEntries(testingInstance *testing.T) {
	jwtSecret := "test-activity-edit-jwt-secret"
	userID := "activity-owner-user"
	otherUserID := "activity-other-user"
	healthRepo := newInMemoryHealthProfileRepository()

	firstTimestamp := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	secondTimestamp := firstTimestamp.Add(2 * time.Hour)
	otherTimestamp := firstTimestamp.Add(4 * time.Hour)
	healthRepo.profilesByUserID[userID] = &models.HealthProfile{
		ID:                "profile-activity-1",
		UserID:            userID,
		HeightCm:          170,
		CurrentWeightKg:   65,
		BaselineWeightKg:  70,
		TargetWeightKg:    62,
		PrimaryGoal:       "general_fitness",
		AllowAIProcessing: false,
	}
	healthRepo.activityByUserID[userID] = []models.ActivityEntry{
		{ID: "activity-one", UserID: userID, ExerciseType: "running", DurationMinutes: 30, Intensity: "moderate", Notes: "easy", RecordedAt: firstTimestamp},
		{ID: "activity-two", UserID: userID, ExerciseType: "cycling", DurationMinutes: 45, Intensity: "high", Notes: "hills", RecordedAt: secondTimestamp},
	}
	healthRepo.activityByUserID[otherUserID] = []models.ActivityEntry{
		{ID: "activity-other", UserID: otherUserID, ExerciseType: "swimming", DurationMinutes: 60, Intensity: "high", RecordedAt: otherTimestamp},
	}

	handler, accessToken := buildAuthenticatedHealthProfileTestHandler(testingInstance, healthRepo, userID, "session-activity-1", jwtSecret)

	// Unauthenticated PUT and DELETE are rejected with 401.
	unauthenticatedUpdateReq := httptest.NewRequest(http.MethodPut, "/api/health/activity/activity-one", bytes.NewReader([]byte(`{"exerciseType":"running","durationMinutes":30,"intensity":"moderate","recordedAt":"2026-12-01T09:00:00Z"}`)))
	unauthenticatedUpdateReq.SetPathValue("id", "activity-one")
	unauthenticatedUpdateRec := httptest.NewRecorder()
	handler.HandleUpdateActivityEntry(unauthenticatedUpdateRec, unauthenticatedUpdateReq)
	if unauthenticatedUpdateRec.Code != http.StatusUnauthorized {
		testingInstance.Fatalf("expected 401 for unauthenticated activity update, got %d", unauthenticatedUpdateRec.Code)
	}

	unauthenticatedDeleteReq := httptest.NewRequest(http.MethodDelete, "/api/health/activity/activity-one", nil)
	unauthenticatedDeleteReq.SetPathValue("id", "activity-one")
	unauthenticatedDeleteRec := httptest.NewRecorder()
	handler.HandleDeleteActivityEntry(unauthenticatedDeleteRec, unauthenticatedDeleteReq)
	if unauthenticatedDeleteRec.Code != http.StatusUnauthorized {
		testingInstance.Fatalf("expected 401 for unauthenticated activity delete, got %d", unauthenticatedDeleteRec.Code)
	}

	// Valid update succeeds.
	updatePayload := LogActivityEntryRequestPayload{
		ExerciseType:    "trail running",
		DurationMinutes: 50,
		Intensity:       "high",
		Notes:           "updated session",
		RecordedAt:      firstTimestamp,
	}
	updateBody, _ := json.Marshal(updatePayload)
	updateReq := httptest.NewRequest(http.MethodPut, "/api/health/activity/activity-one", bytes.NewReader(updateBody))
	updateReq.SetPathValue("id", "activity-one")
	updateReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	updateRec := httptest.NewRecorder()
	handler.HandleUpdateActivityEntry(updateRec, updateReq)
	if updateRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 updating activity entry, got %d (%s)", updateRec.Code, updateRec.Body.String())
	}
	var updatedActivity models.ActivityEntry
	if decodeError := json.Unmarshal(updateRec.Body.Bytes(), &updatedActivity); decodeError != nil {
		testingInstance.Fatalf("failed to decode updated activity entry: %v", decodeError)
	}
	if updatedActivity.ID != "activity-one" || updatedActivity.ExerciseType != "trail running" || updatedActivity.DurationMinutes != 50 || updatedActivity.Intensity != "high" {
		testingInstance.Errorf("unexpected updated activity entry: %+v", updatedActivity)
	}

	// Duplicate timestamp on update returns 409 Conflict.
	duplicatePayload := updatePayload
	duplicatePayload.RecordedAt = secondTimestamp
	duplicateBody, _ := json.Marshal(duplicatePayload)
	duplicateReq := httptest.NewRequest(http.MethodPut, "/api/health/activity/activity-one", bytes.NewReader(duplicateBody))
	duplicateReq.SetPathValue("id", "activity-one")
	duplicateReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	duplicateRec := httptest.NewRecorder()
	handler.HandleUpdateActivityEntry(duplicateRec, duplicateReq)
	if duplicateRec.Code != http.StatusConflict {
		testingInstance.Fatalf("expected 409 for duplicate activity timestamp on update, got %d", duplicateRec.Code)
	}

	// Validation failures return 400.
	invalidPayloads := []LogActivityEntryRequestPayload{
		{ExerciseType: "", DurationMinutes: 30, Intensity: "moderate", RecordedAt: firstTimestamp},
		{ExerciseType: "running", DurationMinutes: 0, Intensity: "moderate", RecordedAt: firstTimestamp},
		{ExerciseType: "running", DurationMinutes: 1441, Intensity: "moderate", RecordedAt: firstTimestamp},
		{ExerciseType: "running", DurationMinutes: 30, Intensity: "", RecordedAt: firstTimestamp},
		{ExerciseType: "running", DurationMinutes: 30, Intensity: "moderate", RecordedAt: time.Time{}},
	}
	for _, invalidPayload := range invalidPayloads {
		invalidBody, _ := json.Marshal(invalidPayload)
		invalidReq := httptest.NewRequest(http.MethodPut, "/api/health/activity/activity-one", bytes.NewReader(invalidBody))
		invalidReq.SetPathValue("id", "activity-one")
		invalidReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		invalidRec := httptest.NewRecorder()
		handler.HandleUpdateActivityEntry(invalidRec, invalidReq)
		if invalidRec.Code != http.StatusBadRequest {
			testingInstance.Fatalf("expected 400 for invalid activity update payload %+v, got %d", invalidPayload, invalidRec.Code)
		}
	}

	// Updating or deleting another user's entry returns 404 and leaves it intact.
	otherUpdateReq := httptest.NewRequest(http.MethodPut, "/api/health/activity/activity-other", bytes.NewReader(updateBody))
	otherUpdateReq.SetPathValue("id", "activity-other")
	otherUpdateReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	otherUpdateRec := httptest.NewRecorder()
	handler.HandleUpdateActivityEntry(otherUpdateRec, otherUpdateReq)
	if otherUpdateRec.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 updating another user's activity entry, got %d", otherUpdateRec.Code)
	}

	otherDeleteReq := httptest.NewRequest(http.MethodDelete, "/api/health/activity/activity-other", nil)
	otherDeleteReq.SetPathValue("id", "activity-other")
	otherDeleteReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	otherDeleteRec := httptest.NewRecorder()
	handler.HandleDeleteActivityEntry(otherDeleteRec, otherDeleteReq)
	if otherDeleteRec.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 deleting another user's activity entry, got %d", otherDeleteRec.Code)
	}
	if len(healthRepo.activityByUserID[otherUserID]) != 1 {
		testingInstance.Fatalf("expected other user's activity entry to remain after cross-user delete attempt")
	}

	// Deleting the user's entry succeeds and removes only that entry.
	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/health/activity/activity-two", nil)
	deleteReq.SetPathValue("id", "activity-two")
	deleteReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	deleteRec := httptest.NewRecorder()
	handler.HandleDeleteActivityEntry(deleteRec, deleteReq)
	if deleteRec.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 deleting activity entry, got %d (%s)", deleteRec.Code, deleteRec.Body.String())
	}
	if len(healthRepo.activityByUserID[userID]) != 1 || healthRepo.activityByUserID[userID][0].ID != "activity-one" {
		testingInstance.Errorf("expected only activity-one to remain, got %+v", healthRepo.activityByUserID[userID])
	}

	// Deleting again returns 404.
	missingDeleteReq := httptest.NewRequest(http.MethodDelete, "/api/health/activity/activity-two", nil)
	missingDeleteReq.SetPathValue("id", "activity-two")
	missingDeleteReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	missingDeleteRec := httptest.NewRecorder()
	handler.HandleDeleteActivityEntry(missingDeleteRec, missingDeleteReq)
	if missingDeleteRec.Code != http.StatusNotFound {
		testingInstance.Fatalf("expected 404 deleting missing activity entry, got %d", missingDeleteRec.Code)
	}

	if len(healthRepo.wellnessByUserID[userID]) < 2 {
		testingInstance.Errorf("expected wellness snapshots recalculated after activity mutations, got %d", len(healthRepo.wellnessByUserID[userID]))
	}
}

// TestHealthProfileSaveSyncsOverlappingSelectionsToNutritionPreference verifies saving Part 1 HealthProfile
// merges overlapping dietary preferences/restrictions into an existing Part 2 NutritionPreference while
// preserving Part 2-only slugs, custom tags, calorie/macronutrient targets, and meal settings.
func TestHealthProfileSaveSyncsOverlappingSelectionsToNutritionPreference(testingInstance *testing.T) {
	testingInstance.Setenv("DATA_ENCRYPTION_KEY_FILE", "")
	testingInstance.Setenv("DATA_ENCRYPTION_KEY", "")

	jwtSecret := "test-health-profile-sync-jwt-secret"
	userID := "health-profile-sync-user"
	healthRepo := newInMemoryHealthProfileRepository()
	nutritionPreferenceRepo := newInMemoryNutritionPreferenceRepository()
	handler, accessToken := buildAuthenticatedHealthProfileTestHandler(
		testingInstance,
		healthRepo,
		userID,
		"session-health-sync-1",
		jwtSecret,
	)
	handler.SetNutritionAnalyticsDependencies(nil, nutritionPreferenceRepo, nil)

	if _, seedError := nutritionPreferenceRepo.UpsertNutritionPreferenceForUser(context.Background(), &models.NutritionPreference{
		ID:                      "preference-sync-1",
		UserID:                  userID,
		Timezone:                "Europe/Helsinki",
		DietaryPreferencesJSON:  `["omnivore","flexitarian","tomato"]`,
		AllergiesJSON:           `["peanuts","tree-nuts","milk-dairy","tomato"]`,
		DislikedIngredientsJSON: `["mushrooms"]`,
		CuisinePreferencesJSON:  `["Italian","Mediterranean"]`,
		CalorieTargetKcal:       2345,
		ProteinTargetG:          150,
		CarbsTargetG:            240,
		FatsTargetG:             75,
		MealsPerDay:             4,
		SnacksPerDay:            2,
		MealStructureJSON:       `["breakfast","lunch","snack","dinner"]`,
		PreferredMealTimesJSON:  `{"breakfast":"2026-01-01T08:00:00+02:00"}`,
	}); seedError != nil {
		testingInstance.Fatalf("failed to seed existing nutrition preference: %v", seedError)
	}

	allowAIProcessing := false
	savePayload := SaveHealthProfileRequestPayload{
		Age:                  32,
		Gender:               "female",
		Height:               172.0,
		HeightUnit:           "cm",
		CurrentWeight:        66.0,
		TargetWeight:         62.0,
		WeightUnit:           "kg",
		OccupationType:       "sedentary_desk",
		ActivityLevel:        "moderate",
		PrimaryGoal:          "weight_loss",
		TargetActivityLevel:  "active",
		TargetWeeklyDays:     5,
		WeeklyActivityDays:   4,
		ExerciseTypes:        []string{"cardio"},
		SessionDuration:      "30_60_min",
		FitnessLevel:         "intermediate",
		PreferredEnvironment: "gym",
		PreferredTimeOfDay:   "morning",
		EnduranceMinutes:     20,
		PushupsCount:         10,
		SquatsCount:          20,
		DietaryPreferences:   []string{"vegetarian", "high_protein", "intermittent_fasting"},
		DietaryRestrictions:  []string{"gluten_free", "low_sodium", "soy_free"},
		SleepHours:           7.5,
		WaterLiters:          2.2,
		AllowAIProcessing:    &allowAIProcessing,
	}

	encodedBody, _ := json.Marshal(savePayload)
	saveRequest := httptest.NewRequest(http.MethodPut, "/api/health/profile", bytes.NewReader(encodedBody))
	saveRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	saveRecorder := httptest.NewRecorder()
	handler.HandleSaveHealthProfile(saveRecorder, saveRequest)

	if saveRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK saving health profile, got %d (%s)", saveRecorder.Code, saveRecorder.Body.String())
	}

	syncedPreference, lookupError := nutritionPreferenceRepo.FindNutritionPreferenceByUserID(context.Background(), userID)
	if lookupError != nil || syncedPreference == nil {
		testingInstance.Fatalf("expected existing nutrition preference to remain saved, got preference=%+v err=%v", syncedPreference, lookupError)
	}

	syncedDiets := unmarshalStringSliceJSON(syncedPreference.DietaryPreferencesJSON)
	for _, expectedDiet := range []string{"flexitarian", "tomato", "vegetarian", "high-protein", "gluten-free"} {
		if !sliceContainsExactValue(syncedDiets, expectedDiet) {
			testingInstance.Errorf("expected synced nutrition dietary preferences to include %q, got %v", expectedDiet, syncedDiets)
		}
	}
	if sliceContainsExactValue(syncedDiets, "omnivore") {
		testingInstance.Errorf("expected overlapping omnivore preference to be replaced, got %v", syncedDiets)
	}

	syncedAllergies := unmarshalStringSliceJSON(syncedPreference.AllergiesJSON)
	for _, expectedAllergy := range []string{"peanuts", "tomato", "soy"} {
		if !sliceContainsExactValue(syncedAllergies, expectedAllergy) {
			testingInstance.Errorf("expected synced nutrition allergies to include %q, got %v", expectedAllergy, syncedAllergies)
		}
	}
	for _, replacedAllergy := range []string{"tree-nuts", "milk-dairy"} {
		if sliceContainsExactValue(syncedAllergies, replacedAllergy) {
			testingInstance.Errorf("expected overlapping allergy %q to be replaced by updated Part 1 restrictions, got %v", replacedAllergy, syncedAllergies)
		}
	}

	if syncedPreference.CalorieTargetKcal != 2345 ||
		syncedPreference.ProteinTargetG != 150 ||
		syncedPreference.CarbsTargetG != 240 ||
		syncedPreference.FatsTargetG != 75 ||
		syncedPreference.MealsPerDay != 4 ||
		syncedPreference.SnacksPerDay != 2 ||
		syncedPreference.Timezone != "Europe/Helsinki" {
		testingInstance.Errorf("expected calorie, macro, meal, and timezone settings to be preserved, got %+v", syncedPreference)
	}
}
