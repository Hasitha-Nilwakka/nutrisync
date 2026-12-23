// This file contains unit tests for NutritionShoppingListHandler covering:
// - 401 Unauthorized on all 5 shopping list routes
// - 404 user isolation for meal plans and shopping lists
// - 400 validation for sourceType/sourceId and PATCH quantity/item validation
// - generating from a meal plan (merge duplicates, scale by servings, all 8 categories)
// - generating from a single meal, list/get, PATCH edits/removal, and delete
package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nutrysync/go-api/auth"
	"nutrysync/go-api/models"
	"nutrysync/go-api/repositories"
)

// inMemoryShoppingListRepository is a user-scoped in-memory ShoppingListRepository fake.
type inMemoryShoppingListRepository struct {
	listsByID map[string]models.ShoppingList
}

func newInMemoryShoppingListRepository() *inMemoryShoppingListRepository {
	return &inMemoryShoppingListRepository{listsByID: make(map[string]models.ShoppingList)}
}

func (repository *inMemoryShoppingListRepository) ListShoppingListsByUserID(_ context.Context, userID string) ([]models.ShoppingList, error) {
	lists := make([]models.ShoppingList, 0)
	for _, list := range repository.listsByID {
		if list.UserID == userID {
			lists = append(lists, list)
		}
	}
	return lists, nil
}

func (repository *inMemoryShoppingListRepository) FindShoppingListByIDForUser(_ context.Context, shoppingListID string, userID string) (*models.ShoppingList, error) {
	listRecord, exists := repository.listsByID[shoppingListID]
	if !exists || listRecord.UserID != userID {
		return nil, nil
	}
	listCopy := listRecord
	return &listCopy, nil
}

func (repository *inMemoryShoppingListRepository) CreateShoppingListForUser(_ context.Context, shoppingList *models.ShoppingList) (*models.ShoppingList, error) {
	listCopy := *shoppingList
	now := time.Now().UTC()
	if listCopy.CreatedAt.IsZero() {
		listCopy.CreatedAt = now
	}
	listCopy.UpdatedAt = now
	repository.listsByID[listCopy.ID] = listCopy
	return &listCopy, nil
}

func (repository *inMemoryShoppingListRepository) UpdateShoppingListForUser(_ context.Context, userID string, shoppingList *models.ShoppingList) (*models.ShoppingList, error) {
	existingList, exists := repository.listsByID[shoppingList.ID]
	if !exists || existingList.UserID != userID {
		return nil, repositories.ErrShoppingListNotFound
	}
	updatedList := *shoppingList
	updatedList.UserID = existingList.UserID
	updatedList.CreatedAt = existingList.CreatedAt
	updatedList.UpdatedAt = time.Now().UTC()
	repository.listsByID[updatedList.ID] = updatedList
	return &updatedList, nil
}

func (repository *inMemoryShoppingListRepository) DeleteShoppingListForUser(_ context.Context, userID string, shoppingListID string) (bool, error) {
	existingList, exists := repository.listsByID[shoppingListID]
	if !exists || existingList.UserID != userID {
		return false, nil
	}
	delete(repository.listsByID, shoppingListID)
	return true, nil
}

func createShoppingListHandlerTestHarness(
	testingInstance *testing.T,
) (
	*NutritionShoppingListHandler,
	*inMemoryMealPlanRepository,
	*inMemoryShoppingListRepository,
	*inMemoryNutritionCatalogRepository,
	string,
	string,
) {
	testingInstance.Helper()
	jwtSecret := "test-shopping-list-handler-jwt-secret"
	userID := "550e8400-e29b-41d4-a716-446655440001"
	sessionID := "session-shopping-list-1"

	mealPlanRepository := newInMemoryMealPlanRepository()
	shoppingListRepository := newInMemoryShoppingListRepository()
	catalogRepository := newInMemoryNutritionCatalogRepository()
	sessionRepository := &mockUserSessionRepository{
		activeSessionByID: &models.Session{
			ID: sessionID, UserID: userID, Revoked: false, ExpiresAt: time.Now().UTC().Add(time.Hour),
		},
	}
	handler, initError := NewNutritionShoppingListHandler(
		shoppingListRepository, mealPlanRepository, catalogRepository, sessionRepository, jwtSecret,
	)
	if initError != nil {
		testingInstance.Fatalf("expected NewNutritionShoppingListHandler to succeed, got: %v", initError)
	}
	accessToken, tokenError := auth.GenerateSignedAccessToken(userID, sessionID, jwtSecret, 15*time.Minute)
	if tokenError != nil {
		testingInstance.Fatalf("failed to generate signed access token: %v", tokenError)
	}
	return handler, mealPlanRepository, shoppingListRepository, catalogRepository, userID, accessToken
}

func seedShoppingListPlan(
	testingInstance *testing.T,
	mealPlanRepository *inMemoryMealPlanRepository,
	catalogRepository *inMemoryNutritionCatalogRepository,
	userID string,
) {
	testingInstance.Helper()
	repository := catalogRepository
	repository.ingredients = []models.Ingredient{
		{ID: "ing-banana", Label: "banana", Unit: "gram", Quantity: 100, Category: "produce"},
		{ID: "ing-milk", Label: "milk", Unit: "milliliter", Quantity: 1000, Category: "dairy"},
		{ID: "ing-oat", Label: "oats", Unit: "gram", Quantity: 100, Category: "grains-bakery"},
		{ID: "ing-tofu", Label: "tofu", Unit: "gram", Quantity: 100, Category: "plant-protein"},
		{ID: "ing-chicken", Label: "chicken breast", Unit: "gram", Quantity: 100, Category: "meat-seafood"},
		{ID: "ing-oliveoil", Label: "olive oil", Unit: "milliliter", Quantity: 100, Category: "oils-condiments"},
		{ID: "ing-berries", Label: "frozen berries", Unit: "gram", Quantity: 100, Category: "frozen-other"},
		{ID: "ing-salt", Label: "salt", Unit: "gram", Quantity: 100, Category: "pantry-spices"},
	}
	breakfastEntry := models.MealPlanEntry{
		ID: "entry-breakfast", DayDate: "2026-12-20", SlotIndex: 0, MealType: "breakfast",
		ScheduledTime: "2026-12-20T08:00:00Z", Title: "Breakfast", Servings: 2,
		IngredientsJSON: `[` +
			`{"id":"ing-banana","name":"banana","quantity":100,"unit":"gram"},` +
			`{"id":"ing-milk","name":"milk","quantity":250,"unit":"milliliter"},` +
			`{"id":"ing-oat","name":"oats","quantity":80,"unit":"gram"},` +
			`{"id":"ing-tofu","name":"tofu","quantity":100,"unit":"gram"},` +
			`{"id":"ing-oliveoil","name":"olive oil","quantity":10,"unit":"milliliter"}` +
			`]`,
		NutritionJSON: `{"calories":400,"carbs":40,"protein":20,"fats":10}`,
	}
	dinnerEntry := models.MealPlanEntry{
		ID: "entry-dinner", DayDate: "2026-12-20", SlotIndex: 1, MealType: "dinner",
		ScheduledTime: "2026-12-20T19:00:00Z", Title: "Dinner", Servings: 1,
		IngredientsJSON: `[` +
			`{"id":"ing-chicken","name":"chicken breast","quantity":200,"unit":"gram"},` +
			`{"id":"ing-oliveoil","name":"olive oil","quantity":15,"unit":"milliliter"},` +
			`{"id":"ing-berries","name":"frozen berries","quantity":100,"unit":"gram"},` +
			`{"id":"ing-salt","name":"salt","quantity":5,"unit":"gram"},` +
			`{"id":"ing-banana","name":"banana","quantity":50,"unit":"gram"}` +
			`]`,
		NutritionJSON: `{"calories":600,"carbs":50,"protein":45,"fats":20}`,
	}
	if _, createError := mealPlanRepository.CreateMealPlanWithInitialVersion(context.Background(), &models.MealPlan{
		ID: "plan-shopping", UserID: userID, Title: "Shopping Plan", Duration: "daily",
		StartDate: "2026-12-20", EndDate: "2026-12-20",
	}, []models.MealPlanEntry{breakfastEntry, dinnerEntry}, "Initial"); createError != nil {
		testingInstance.Fatalf("failed to seed meal plan for shopping tests: %v", createError)
	}
}

func TestShoppingListEndpointsRejectUnauthenticatedRequestsWith401(testingInstance *testing.T) {
	handler, _, _, _, _, _ := createShoppingListHandlerTestHarness(testingInstance)
	testCases := []struct {
		name       string
		method     string
		targetPath string
		handlerFn  http.HandlerFunc
	}{
		{"list shopping lists", http.MethodGet, "/api/nutrition/shopping-lists", handler.HandleListShoppingLists},
		{"generate shopping list", http.MethodPost, "/api/nutrition/shopping-lists/generate", handler.HandleGenerateShoppingList},
		{"get shopping list", http.MethodGet, "/api/nutrition/shopping-lists/list-1", handler.HandleGetShoppingList},
		{"patch shopping list", http.MethodPatch, "/api/nutrition/shopping-lists/list-1", handler.HandlePatchShoppingList},
		{"delete shopping list", http.MethodDelete, "/api/nutrition/shopping-lists/list-1", handler.HandleDeleteShoppingList},
	}
	for _, testCase := range testCases {
		testingInstance.Run(testCase.name, func(subTest *testing.T) {
			request := httptest.NewRequest(testCase.method, testCase.targetPath, nil)
			recorder := httptest.NewRecorder()
			testCase.handlerFn(recorder, request)
			if recorder.Code != http.StatusUnauthorized {
				subTest.Fatalf("expected 401 Unauthorized, got %d (%s)", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestGenerateShoppingListFromMealPlanMergesScalesAndCategorizesAllEightGroups(testingInstance *testing.T) {
	handler, mealPlanRepository, _, catalogRepository, userID, accessToken := createShoppingListHandlerTestHarness(testingInstance)
	seedShoppingListPlan(testingInstance, mealPlanRepository, catalogRepository, userID)

	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/shopping-lists/generate", bytes.NewReader([]byte(`{"sourceType":"meal_plan","sourceId":"plan-shopping","title":"Weekly Groceries"}`)))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGenerateShoppingList(recorder, request)
	if recorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	var response ShoppingListResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode shopping list response: %v", decodeError)
	}
	if response.Title != "Weekly Groceries" || response.SourceType != "meal_plan" || response.SourceID != "plan-shopping" {
		testingInstance.Errorf("unexpected response metadata: %+v", response)
	}
	if len(response.Items) != 8 {
		testingInstance.Fatalf("expected 8 merged items, got %d: %+v", len(response.Items), response.Items)
	}
	itemByName := make(map[string]ShoppingListItem)
	for _, item := range response.Items {
		itemByName[item.Name] = item
	}
	banana := itemByName["banana"]
	if banana.Quantity != 250 || banana.Unit != "gram" || banana.Category != "produce" {
		testingInstance.Errorf("expected banana merged to 250 gram produce (100*2 + 50*1), got %+v", banana)
	}
	milk := itemByName["milk"]
	if milk.Quantity != 500 || milk.Unit != "milliliter" || milk.Category != "dairy" {
		testingInstance.Errorf("expected milk scaled to 500 milliliter dairy, got %+v", milk)
	}
	oliveOil := itemByName["olive oil"]
	if oliveOil.Quantity != 35 || oliveOil.Unit != "milliliter" || oliveOil.Category != "oils-condiments" {
		testingInstance.Errorf("expected olive oil merged to 35 milliliter (10*2 + 15), got %+v", oliveOil)
	}
	if banana.AdjustedQuantity != 250 || banana.IsRemoved || banana.IsChecked {
		testingInstance.Errorf("unexpected initial item edit state: %+v", banana)
	}
	expectedCategories := []string{"produce", "dairy", "meat-seafood", "plant-protein", "grains-bakery", "pantry-spices", "oils-condiments", "frozen-other"}
	for _, category := range expectedCategories {
		if response.CategoryCounts[category] != 1 {
			testingInstance.Errorf("expected category %q count 1, got counts %+v", category, response.CategoryCounts)
		}
	}
	if len(response.CategoryCounts) != 8 {
		testingInstance.Errorf("expected all 8 canonical categories present, got %+v", response.CategoryCounts)
	}
	if response.ID == "" || response.CreatedAt.IsZero() || response.UpdatedAt.IsZero() {
		testingInstance.Errorf("expected generated id and timestamps, got %+v", response)
	}
}

func TestGenerateShoppingListFromSingleMealAndValidateRequests(testingInstance *testing.T) {
	handler, mealPlanRepository, _, catalogRepository, userID, accessToken := createShoppingListHandlerTestHarness(testingInstance)
	seedShoppingListPlan(testingInstance, mealPlanRepository, catalogRepository, userID)

	request := httptest.NewRequest(http.MethodPost, "/api/nutrition/shopping-lists/generate", bytes.NewReader([]byte(`{"sourceType":"meal","sourceId":"entry-dinner"}`)))
	request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	recorder := httptest.NewRecorder()
	handler.HandleGenerateShoppingList(recorder, request)
	if recorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created for single meal, got %d (%s)", recorder.Code, recorder.Body.String())
	}
	var response ShoppingListResponse
	if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
		testingInstance.Fatalf("failed to decode single-meal shopping list: %v", decodeError)
	}
	if response.SourceType != "meal" || response.SourceID != "entry-dinner" || response.Title == "" {
		testingInstance.Errorf("unexpected single-meal metadata: %+v", response)
	}
	if len(response.Items) != 5 {
		testingInstance.Fatalf("expected 5 items from dinner entry, got %d: %+v", len(response.Items), response.Items)
	}
	itemByName := make(map[string]ShoppingListItem)
	for _, item := range response.Items {
		itemByName[item.Name] = item
	}
	if itemByName["chicken breast"].Quantity != 200 || itemByName["banana"].Quantity != 50 {
		testingInstance.Errorf("unexpected single-meal quantities: %+v", response.Items)
	}
	if _, hasMilk := itemByName["milk"]; hasMilk {
		testingInstance.Error("expected single-meal shopping list not to include other entries")
	}
	if len(response.CategoryCounts) != 5 {
		testingInstance.Errorf("expected 5 categories for dinner entry, got %+v", response.CategoryCounts)
	}

	invalidBodies := []string{
		`{"sourceType":"recipe","sourceId":"entry-dinner"}`,
		`{"sourceType":"meal_plan","sourceId":" "}`,
	}
	for _, body := range invalidBodies {
		invalidRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/shopping-lists/generate", bytes.NewReader([]byte(body)))
		invalidRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		invalidRecorder := httptest.NewRecorder()
		handler.HandleGenerateShoppingList(invalidRecorder, invalidRequest)
		if invalidRecorder.Code != http.StatusBadRequest {
			testingInstance.Errorf("expected 400 for body %s, got %d (%s)", body, invalidRecorder.Code, invalidRecorder.Body.String())
		}
	}

	// Missing meal entry returns 404.
	missingRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/shopping-lists/generate", bytes.NewReader([]byte(`{"sourceType":"meal","sourceId":"entry-missing"}`)))
	missingRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	missingRecorder := httptest.NewRecorder()
	handler.HandleGenerateShoppingList(missingRecorder, missingRequest)
	if missingRecorder.Code != http.StatusNotFound {
		testingInstance.Errorf("expected 404 for missing meal entry, got %d", missingRecorder.Code)
	}
}

func TestShoppingListUserIsolation404AndPatchEditsAndDelete(testingInstance *testing.T) {
	handler, mealPlanRepository, shoppingListRepository, catalogRepository, userID, accessToken := createShoppingListHandlerTestHarness(testingInstance)
	seedShoppingListPlan(testingInstance, mealPlanRepository, catalogRepository, userID)

	// Another user's plan cannot be used to generate a shopping list.
	seedPlanWithEntries(testingInstance, mealPlanRepository, "99999999-9999-9999-9999-999999999999", "other-plan", []models.MealPlanEntry{
		makeMealPlanTestEntry("other-entry", "2026-12-20", "lunch", "2026-12-20T12:30:00Z", "rec-bowl", "Other", 1, 400),
	})
	otherPlanRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/shopping-lists/generate", bytes.NewReader([]byte(`{"sourceType":"meal_plan","sourceId":"other-plan"}`)))
	otherPlanRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	otherPlanRecorder := httptest.NewRecorder()
	handler.HandleGenerateShoppingList(otherPlanRecorder, otherPlanRequest)
	if otherPlanRecorder.Code != http.StatusNotFound {
		testingInstance.Errorf("expected 404 generating from another user's plan, got %d", otherPlanRecorder.Code)
	}

	// Generate a valid list owned by the authenticated user.
	generateRequest := httptest.NewRequest(http.MethodPost, "/api/nutrition/shopping-lists/generate", bytes.NewReader([]byte(`{"sourceType":"meal_plan","sourceId":"plan-shopping"}`)))
	generateRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	generateRecorder := httptest.NewRecorder()
	handler.HandleGenerateShoppingList(generateRecorder, generateRequest)
	if generateRecorder.Code != http.StatusCreated {
		testingInstance.Fatalf("expected 201 Created, got %d (%s)", generateRecorder.Code, generateRecorder.Body.String())
	}
	var generatedList ShoppingListResponse
	if decodeError := json.Unmarshal(generateRecorder.Body.Bytes(), &generatedList); decodeError != nil {
		testingInstance.Fatalf("failed to decode generated list: %v", decodeError)
	}

	// Seed another user's shopping list and ensure GET/PATCH/DELETE all return 404.
	shoppingListRepository.listsByID["other-list"] = models.ShoppingList{
		ID: "other-list", UserID: "99999999-9999-9999-9999-999999999999", Title: "Other",
		SourceType: "meal_plan", SourceID: "other-plan", ItemsJSON: "[]",
	}
	for _, requestCase := range []struct {
		method    string
		body      string
		handlerFn http.HandlerFunc
	}{
		{http.MethodGet, "", handler.HandleGetShoppingList},
		{http.MethodPatch, `{"title":"Hack"}`, handler.HandlePatchShoppingList},
		{http.MethodDelete, "", handler.HandleDeleteShoppingList},
	} {
		otherRequest := httptest.NewRequest(requestCase.method, "/api/nutrition/shopping-lists/other-list", bytes.NewReader([]byte(requestCase.body)))
		otherRequest.SetPathValue("id", "other-list")
		otherRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		otherRecorder := httptest.NewRecorder()
		requestCase.handlerFn(otherRecorder, otherRequest)
		if otherRecorder.Code != http.StatusNotFound {
			testingInstance.Errorf("expected 404 for other user's list on %s, got %d (%s)", requestCase.method, otherRecorder.Code, otherRecorder.Body.String())
		}
	}

	// GET list and GET by ID return the authenticated user's generated list.
	listRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/shopping-lists", nil)
	listRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	listRecorder := httptest.NewRecorder()
	handler.HandleListShoppingLists(listRecorder, listRequest)
	if listRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 listing shopping lists, got %d", listRecorder.Code)
	}
	var lists []ShoppingListResponse
	if decodeError := json.Unmarshal(listRecorder.Body.Bytes(), &lists); decodeError != nil {
		testingInstance.Fatalf("failed to decode shopping lists: %v", decodeError)
	}
	if len(lists) != 1 || lists[0].ID != generatedList.ID {
		testingInstance.Errorf("expected only own generated list, got %+v", lists)
	}

	// PATCH adjusts quantity, checks an item, and marks another item removed.
	firstItem := generatedList.Items[0]
	secondItem := generatedList.Items[1]
	patchBody := `{"title":"Updated Groceries","updates":[` +
		`{"itemId":"` + firstItem.ID + `","adjustedQuantity":500,"isChecked":true},` +
		`{"itemId":"` + secondItem.ID + `","isRemoved":true}` +
		`]}`
	patchRequest := httptest.NewRequest(http.MethodPatch, "/api/nutrition/shopping-lists/"+generatedList.ID, bytes.NewReader([]byte(patchBody)))
	patchRequest.SetPathValue("id", generatedList.ID)
	patchRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	patchRecorder := httptest.NewRecorder()
	handler.HandlePatchShoppingList(patchRecorder, patchRequest)
	if patchRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 OK patch, got %d (%s)", patchRecorder.Code, patchRecorder.Body.String())
	}
	var patchedList ShoppingListResponse
	if decodeError := json.Unmarshal(patchRecorder.Body.Bytes(), &patchedList); decodeError != nil {
		testingInstance.Fatalf("failed to decode patched list: %v", decodeError)
	}
	if patchedList.Title != "Updated Groceries" {
		testingInstance.Errorf("expected updated title, got %q", patchedList.Title)
	}
	patchedByID := make(map[string]ShoppingListItem)
	for _, item := range patchedList.Items {
		patchedByID[item.ID] = item
	}
	if patchedByID[firstItem.ID].AdjustedQuantity != 500 || !patchedByID[firstItem.ID].IsChecked {
		testingInstance.Errorf("expected first item adjusted/checked, got %+v", patchedByID[firstItem.ID])
	}
	if !patchedByID[secondItem.ID].IsRemoved {
		testingInstance.Errorf("expected second item marked removed, got %+v", patchedByID[secondItem.ID])
	}
	if patchedList.CategoryCounts[secondItem.Category] == generatedList.CategoryCounts[secondItem.Category] {
		testingInstance.Errorf("expected removed item excluded from category counts, before=%+v after=%+v", generatedList.CategoryCounts, patchedList.CategoryCounts)
	}

	// Invalid PATCH bodies return 400.
	invalidPatchBodies := []string{
		`{"updates":[{"itemId":"` + firstItem.ID + `","adjustedQuantity":0}]}`,
		`{"updates":[{"itemId":"` + firstItem.ID + `","adjustedQuantity":-5}]}`,
		`{"updates":[{"itemId":" ","isChecked":true}]}`,
		`{"updates":[{"itemId":"item-unknown","isChecked":true}]}`,
		`{"title":"  "}`,
	}
	for _, body := range invalidPatchBodies {
		invalidRequest := httptest.NewRequest(http.MethodPatch, "/api/nutrition/shopping-lists/"+generatedList.ID, bytes.NewReader([]byte(body)))
		invalidRequest.SetPathValue("id", generatedList.ID)
		invalidRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		invalidRecorder := httptest.NewRecorder()
		handler.HandlePatchShoppingList(invalidRecorder, invalidRequest)
		if invalidRecorder.Code != http.StatusBadRequest {
			testingInstance.Errorf("expected 400 for patch body %s, got %d (%s)", body, invalidRecorder.Code, invalidRecorder.Body.String())
		}
	}

	// GET by ID returns the patched list.
	getRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/shopping-lists/"+generatedList.ID, nil)
	getRequest.SetPathValue("id", generatedList.ID)
	getRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	getRecorder := httptest.NewRecorder()
	handler.HandleGetShoppingList(getRecorder, getRequest)
	if getRecorder.Code != http.StatusOK || !strings.Contains(getRecorder.Body.String(), "Updated Groceries") {
		testingInstance.Errorf("expected 200 with updated title, got %d (%s)", getRecorder.Code, getRecorder.Body.String())
	}

	// DELETE removes the list and subsequent GET is 404; deleting missing list is 404.
	deleteRequest := httptest.NewRequest(http.MethodDelete, "/api/nutrition/shopping-lists/"+generatedList.ID, nil)
	deleteRequest.SetPathValue("id", generatedList.ID)
	deleteRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	deleteRecorder := httptest.NewRecorder()
	handler.HandleDeleteShoppingList(deleteRecorder, deleteRequest)
	if deleteRecorder.Code != http.StatusOK {
		testingInstance.Fatalf("expected 200 deleting shopping list, got %d (%s)", deleteRecorder.Code, deleteRecorder.Body.String())
	}
	afterDeleteRequest := httptest.NewRequest(http.MethodGet, "/api/nutrition/shopping-lists/"+generatedList.ID, nil)
	afterDeleteRequest.SetPathValue("id", generatedList.ID)
	afterDeleteRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	afterDeleteRecorder := httptest.NewRecorder()
	handler.HandleGetShoppingList(afterDeleteRecorder, afterDeleteRequest)
	if afterDeleteRecorder.Code != http.StatusNotFound {
		testingInstance.Errorf("expected 404 after delete, got %d", afterDeleteRecorder.Code)
	}
	missingDeleteRequest := httptest.NewRequest(http.MethodDelete, "/api/nutrition/shopping-lists/list-missing", nil)
	missingDeleteRequest.SetPathValue("id", "list-missing")
	missingDeleteRequest.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
	missingDeleteRecorder := httptest.NewRecorder()
	handler.HandleDeleteShoppingList(missingDeleteRecorder, missingDeleteRequest)
	if missingDeleteRecorder.Code != http.StatusNotFound {
		testingInstance.Errorf("expected 404 deleting missing list, got %d", missingDeleteRecorder.Code)
	}
}

func TestNutritionShoppingListAutoNamingFromSourceTitleAndFallback(testingInstance *testing.T) {
	handler, mealPlanRepository, _, catalogRepository, userID, accessToken := createShoppingListHandlerTestHarness(testingInstance)
	seedShoppingListPlan(testingInstance, mealPlanRepository, catalogRepository, userID)

	// Seed a plan and a meal entry with blank titles to verify fallback naming.
	blankTitleEntries := []models.MealPlanEntry{
		makeMealPlanTestEntry("blank-title-entry", "2026-12-20", "lunch", "2026-12-20T12:00:00Z", "rec-blank", "   ", 1, 300),
	}
	if _, createError := mealPlanRepository.CreateMealPlanWithInitialVersion(context.Background(), &models.MealPlan{
		ID: "plan-blank-title", UserID: userID, Title: "   ", Duration: "daily",
		StartDate: "2026-12-20", EndDate: "2026-12-20",
	}, blankTitleEntries, "Initial"); createError != nil {
		testingInstance.Fatalf("failed to seed blank-title meal plan: %v", createError)
	}

	generateTitleForBody := func(requestBody string) string {
		request := httptest.NewRequest(http.MethodPost, "/api/nutrition/shopping-lists/generate", bytes.NewReader([]byte(requestBody)))
		request.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: accessToken})
		recorder := httptest.NewRecorder()
		handler.HandleGenerateShoppingList(recorder, request)
		if recorder.Code != http.StatusCreated {
			testingInstance.Fatalf("expected 201 Created for body %s, got %d (%s)", requestBody, recorder.Code, recorder.Body.String())
		}
		var response ShoppingListResponse
		if decodeError := json.Unmarshal(recorder.Body.Bytes(), &response); decodeError != nil {
			testingInstance.Fatalf("failed to decode response for body %s: %v", requestBody, decodeError)
		}
		return response.Title
	}

	titleCases := []struct {
		name        string
		requestBody string
		expected    string
	}{
		{"meal plan uses plan title", `{"sourceType":"meal_plan","sourceId":"plan-shopping"}`, "Shopping Plan - Shopping List"},
		{"single meal uses entry title", `{"sourceType":"meal","sourceId":"entry-breakfast"}`, "Breakfast - Shopping List"},
		{"explicit title is preserved", `{"sourceType":"meal_plan","sourceId":"plan-shopping","title":"Weekly Groceries"}`, "Weekly Groceries"},
		{"blank plan title falls back", `{"sourceType":"meal_plan","sourceId":"plan-blank-title"}`, "Meal Plan - Shopping List"},
		{"blank meal entry title falls back", `{"sourceType":"meal","sourceId":"blank-title-entry"}`, "Meal - Shopping List"},
	}
	for _, testCase := range titleCases {
		testingInstance.Run(testCase.name, func(subTest *testing.T) {
			actualTitle := generateTitleForBody(testCase.requestBody)
			if actualTitle != testCase.expected {
				subTest.Errorf("expected title %q, got %q", testCase.expected, actualTitle)
			}
		})
	}
}
