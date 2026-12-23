// This file implements the five authenticated Slice 4A shopping list HTTP handlers:
// list, generate from a meal plan or single meal (merged and scaled by servings into the
// 8 canonical food categories), get, patch item edits/removals, and delete.
package handlers

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"nutrysync/go-api/auth"
	"nutrysync/go-api/models"
	"nutrysync/go-api/nutrition"
	"nutrysync/go-api/repositories"
)

const defaultShoppingListCategory = "pantry-spices"

// canonicalShoppingListCategories is the closed set of 8 canonical food group categories.
var canonicalShoppingListCategories = []string{
	"produce",
	"dairy",
	"meat-seafood",
	"plant-protein",
	"grains-bakery",
	"pantry-spices",
	"oils-condiments",
	"frozen-other",
}

var canonicalShoppingListCategoryLookup = buildShoppingListCategoryLookup()

// buildShoppingListCategoryLookup builds a lookup set of the canonical shopping categories.
func buildShoppingListCategoryLookup() map[string]struct{} {
	lookup := make(map[string]struct{}, len(canonicalShoppingListCategories))
	for _, category := range canonicalShoppingListCategories {
		lookup[category] = struct{}{}
	}
	return lookup
}

// ShoppingListItem represents one merged grocery item with editable quantity/checked/removed state.
type ShoppingListItem struct {
	ID               string  `json:"id"`
	IngredientID     string  `json:"ingredientId"`
	Name             string  `json:"name"`
	Quantity         float64 `json:"quantity"`
	AdjustedQuantity float64 `json:"adjustedQuantity"`
	Unit             string  `json:"unit"`
	Category         string  `json:"category"`
	IsRemoved        bool    `json:"isRemoved"`
	IsChecked        bool    `json:"isChecked"`
}

// ShoppingListResponse is the camelCase API response for a shopping list.
type ShoppingListResponse struct {
	ID             string             `json:"id"`
	Title          string             `json:"title"`
	SourceType     string             `json:"sourceType"`
	SourceID       string             `json:"sourceId"`
	Items          []ShoppingListItem `json:"items"`
	CategoryCounts map[string]int     `json:"categoryCounts"`
	CreatedAt      time.Time          `json:"createdAt"`
	UpdatedAt      time.Time          `json:"updatedAt"`
}

// GenerateShoppingListRequestPayload is the request body for POST /api/nutrition/shopping-lists/generate.
type GenerateShoppingListRequestPayload struct {
	SourceType string `json:"sourceType"`
	SourceID   string `json:"sourceId"`
	Title      string `json:"title"`
}

// ShoppingListPatchItemUpdate describes one item edit inside PATCH /api/nutrition/shopping-lists/{id}.
type ShoppingListPatchItemUpdate struct {
	ItemID           string   `json:"itemId"`
	AdjustedQuantity *float64 `json:"adjustedQuantity,omitempty"`
	IsChecked        *bool    `json:"isChecked,omitempty"`
	IsRemoved        *bool    `json:"isRemoved,omitempty"`
}

// PatchShoppingListRequestPayload is the request body for PATCH /api/nutrition/shopping-lists/{id}.
type PatchShoppingListRequestPayload struct {
	Title   *string                       `json:"title,omitempty"`
	Updates []ShoppingListPatchItemUpdate `json:"updates"`
}

// NutritionShoppingListHandler coordinates authenticated shopping list endpoints.
type NutritionShoppingListHandler struct {
	shoppingListRepository     repositories.ShoppingListRepository
	mealPlanRepository         repositories.MealPlanRepository
	nutritionCatalogRepository repositories.NutritionCatalogRepository
	sessionRepository          repositories.UserSessionRepository
	jwtSecret                  string
}

// NewNutritionShoppingListHandler constructs a NutritionShoppingListHandler after validating dependencies.
func NewNutritionShoppingListHandler(
	shoppingListRepository repositories.ShoppingListRepository,
	mealPlanRepository repositories.MealPlanRepository,
	nutritionCatalogRepository repositories.NutritionCatalogRepository,
	sessionRepository repositories.UserSessionRepository,
	jwtSecret string,
) (*NutritionShoppingListHandler, error) {
	if shoppingListRepository == nil {
		return nil, errors.New("shopping list repository must not be nil")
	}
	if mealPlanRepository == nil {
		return nil, errors.New("meal plan repository must not be nil")
	}
	if nutritionCatalogRepository == nil {
		return nil, errors.New("nutrition catalog repository must not be nil")
	}
	if sessionRepository == nil {
		return nil, errors.New("session repository must not be nil")
	}
	trimmedJWTSecret := strings.TrimSpace(jwtSecret)
	if trimmedJWTSecret == "" {
		return nil, errors.New("JWT secret must not be empty")
	}

	return &NutritionShoppingListHandler{
		shoppingListRepository:     shoppingListRepository,
		mealPlanRepository:         mealPlanRepository,
		nutritionCatalogRepository: nutritionCatalogRepository,
		sessionRepository:          sessionRepository,
		jwtSecret:                  trimmedJWTSecret,
	}, nil
}

// authenticateSessionFromRequest validates the access_token cookie and returns the active session.
func (handler *NutritionShoppingListHandler) authenticateSessionFromRequest(request *http.Request) (*models.Session, error) {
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

// HandleListShoppingLists handles GET /api/nutrition/shopping-lists.
func (handler *NutritionShoppingListHandler) HandleListShoppingLists(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	lists, listError := handler.shoppingListRepository.ListShoppingListsByUserID(request.Context(), sessionRecord.UserID)
	if listError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to list shopping lists")
		return
	}
	responses := make([]ShoppingListResponse, 0, len(lists))
	for _, list := range lists {
		responses = append(responses, buildShoppingListResponse(list))
	}
	WriteJSONResponse(responseWriter, http.StatusOK, responses)
}

// HandleGenerateShoppingList handles POST /api/nutrition/shopping-lists/generate.
func (handler *NutritionShoppingListHandler) HandleGenerateShoppingList(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumMealPlanRequestBodyBytes)
	var payload GenerateShoppingListRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}
	sourceType := strings.ToLower(strings.TrimSpace(payload.SourceType))
	sourceID := strings.TrimSpace(payload.SourceID)
	if sourceType != "meal_plan" && sourceType != "meal" {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "sourceType must be meal_plan or meal")
		return
	}
	if sourceID == "" {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "sourceId is required")
		return
	}

	var entries []models.MealPlanEntry
	var sourceTitle string
	if sourceType == "meal_plan" {
		planRecord, planEntries, lookupError := handler.mealPlanRepository.FindMealPlanWithEntriesByIDForUser(
			request.Context(), sourceID, sessionRecord.UserID,
		)
		if lookupError != nil {
			writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal plan")
			return
		}
		if planRecord == nil {
			writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal plan not found")
			return
		}
		entries = planEntries
		sourceTitle = planRecord.Title
	} else {
		entryRecord, lookupError := handler.mealPlanRepository.FindMealPlanEntryByIDForUser(
			request.Context(), sessionRecord.UserID, "", sourceID,
		)
		if lookupError != nil {
			writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load meal entry")
			return
		}
		if entryRecord == nil {
			writeNutritionJSONError(responseWriter, http.StatusNotFound, "Meal entry not found")
			return
		}
		entries = []models.MealPlanEntry{*entryRecord}
		sourceTitle = entryRecord.Title
	}
	if len(entries) == 0 {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "No meal entries available for shopping list generation")
		return
	}

	items, aggregateError := handler.aggregateShoppingListItems(request, entries)
	if aggregateError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to aggregate shopping list items")
		return
	}
	if len(items) == 0 {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "No ingredients available for shopping list generation")
		return
	}

	title := strings.TrimSpace(payload.Title)
	if title == "" {
		trimmedSourceTitle := strings.TrimSpace(sourceTitle)
		if trimmedSourceTitle != "" {
			title = trimmedSourceTitle + " - Shopping List"
		} else if sourceType == "meal_plan" {
			title = "Meal Plan - Shopping List"
		} else {
			title = "Meal - Shopping List"
		}
	}
	listID, uuidError := generateRandomUUIDv4()
	if uuidError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to create shopping list identifier")
		return
	}
	createdList := &models.ShoppingList{
		ID:         listID,
		UserID:     sessionRecord.UserID,
		Title:      title,
		SourceType: sourceType,
		SourceID:   sourceID,
		ItemsJSON:  marshalMealPlanJSONValue(items, "[]"),
	}
	savedList, createError := handler.shoppingListRepository.CreateShoppingListForUser(request.Context(), createdList)
	if createError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to save shopping list")
		return
	}
	if savedList == nil {
		savedList = createdList
	}
	WriteJSONResponse(responseWriter, http.StatusCreated, buildShoppingListResponse(*savedList))
}

// HandleGetShoppingList handles GET /api/nutrition/shopping-lists/{id}.
func (handler *NutritionShoppingListHandler) HandleGetShoppingList(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	listRecord, lookupError := handler.shoppingListRepository.FindShoppingListByIDForUser(
		request.Context(), request.PathValue("id"), sessionRecord.UserID,
	)
	if lookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load shopping list")
		return
	}
	if listRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Shopping list not found")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusOK, buildShoppingListResponse(*listRecord))
}

// HandlePatchShoppingList handles PATCH /api/nutrition/shopping-lists/{id}.
func (handler *NutritionShoppingListHandler) HandlePatchShoppingList(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPatch {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maximumMealPlanRequestBodyBytes)
	var payload PatchShoppingListRequestPayload
	if decodeError := json.NewDecoder(request.Body).Decode(&payload); decodeError != nil {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Invalid JSON request body")
		return
	}
	for _, update := range payload.Updates {
		if strings.TrimSpace(update.ItemID) == "" {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, "every update requires a non-blank itemId")
			return
		}
		if update.AdjustedQuantity != nil {
			if math.IsNaN(*update.AdjustedQuantity) || math.IsInf(*update.AdjustedQuantity, 0) || *update.AdjustedQuantity <= 0 {
				writeNutritionJSONError(responseWriter, http.StatusBadRequest, "adjustedQuantity must be a finite number greater than 0")
				return
			}
		}
	}
	if payload.Title != nil && strings.TrimSpace(*payload.Title) == "" {
		writeNutritionJSONError(responseWriter, http.StatusBadRequest, "title must not be blank when provided")
		return
	}

	listRecord, lookupError := handler.shoppingListRepository.FindShoppingListByIDForUser(
		request.Context(), request.PathValue("id"), sessionRecord.UserID,
	)
	if lookupError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to load shopping list")
		return
	}
	if listRecord == nil {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Shopping list not found")
		return
	}

	items := parseShoppingListItemsJSON(listRecord.ItemsJSON)
	itemIndexByID := make(map[string]int, len(items))
	for index, item := range items {
		itemIndexByID[item.ID] = index
	}
	for _, update := range payload.Updates {
		itemIndex, exists := itemIndexByID[strings.TrimSpace(update.ItemID)]
		if !exists {
			writeNutritionJSONError(responseWriter, http.StatusBadRequest, "Shopping list item not found")
			return
		}
		if update.AdjustedQuantity != nil {
			items[itemIndex].AdjustedQuantity = roundToTwoDecimalPlaces(*update.AdjustedQuantity)
		}
		if update.IsChecked != nil {
			items[itemIndex].IsChecked = *update.IsChecked
		}
		if update.IsRemoved != nil {
			items[itemIndex].IsRemoved = *update.IsRemoved
		}
	}
	if payload.Title != nil {
		listRecord.Title = strings.TrimSpace(*payload.Title)
	}
	listRecord.ItemsJSON = marshalMealPlanJSONValue(items, "[]")

	updatedList, updateError := handler.shoppingListRepository.UpdateShoppingListForUser(
		request.Context(), sessionRecord.UserID, listRecord,
	)
	if updateError != nil {
		if errors.Is(updateError, repositories.ErrShoppingListNotFound) {
			writeNutritionJSONError(responseWriter, http.StatusNotFound, "Shopping list not found")
			return
		}
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to update shopping list")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusOK, buildShoppingListResponse(*updatedList))
}

// HandleDeleteShoppingList handles DELETE /api/nutrition/shopping-lists/{id}.
func (handler *NutritionShoppingListHandler) HandleDeleteShoppingList(responseWriter http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodDelete {
		writeNutritionJSONError(responseWriter, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	sessionRecord, authError := handler.authenticateSessionFromRequest(request)
	if authError != nil {
		writeNutritionJSONError(responseWriter, http.StatusUnauthorized, "Authentication required")
		return
	}
	deleted, deleteError := handler.shoppingListRepository.DeleteShoppingListForUser(
		request.Context(), sessionRecord.UserID, request.PathValue("id"),
	)
	if deleteError != nil {
		writeNutritionJSONError(responseWriter, http.StatusInternalServerError, "Failed to delete shopping list")
		return
	}
	if !deleted {
		writeNutritionJSONError(responseWriter, http.StatusNotFound, "Shopping list not found")
		return
	}
	WriteJSONResponse(responseWriter, http.StatusOK, map[string]string{"message": "Shopping list deleted"})
}

// aggregateShoppingListItems merges duplicate scaled ingredients across entries into canonical categories.
func (handler *NutritionShoppingListHandler) aggregateShoppingListItems(
	request *http.Request,
	entries []models.MealPlanEntry,
) ([]ShoppingListItem, error) {
	parsedIngredientsByEntry := make([][]models.MealPlanIngredient, len(entries))
	ids := make([]string, 0)
	labels := make([]string, 0)
	for entryIndex, entry := range entries {
		var ingredients []models.MealPlanIngredient
		if strings.TrimSpace(entry.IngredientsJSON) != "" {
			_ = json.Unmarshal([]byte(entry.IngredientsJSON), &ingredients)
		}
		parsedIngredientsByEntry[entryIndex] = ingredients
		for _, ingredient := range ingredients {
			if trimmedID := strings.TrimSpace(ingredient.ID); trimmedID != "" {
				ids = append(ids, trimmedID)
			}
			if trimmedName := strings.TrimSpace(ingredient.Name); trimmedName != "" {
				labels = append(labels, trimmedName)
			}
		}
	}

	catalogIngredients, lookupError := handler.nutritionCatalogRepository.FindIngredientsByIDsOrLabels(
		request.Context(), ids, labels, 200,
	)
	if lookupError != nil {
		return nil, lookupError
	}
	catalogByID := make(map[string]models.Ingredient, len(catalogIngredients))
	catalogByLabel := make(map[string]models.Ingredient, len(catalogIngredients))
	for _, catalogIngredient := range catalogIngredients {
		catalogByID[catalogIngredient.ID] = catalogIngredient
		catalogByLabel[strings.ToLower(strings.TrimSpace(catalogIngredient.Label))] = catalogIngredient
	}

	type mergedShoppingItemKey struct {
		Identity string
		Unit     string
	}
	mergedIndexByKey := make(map[mergedShoppingItemKey]int)
	mergedItems := make([]ShoppingListItem, 0)

	for entryIndex, entry := range entries {
		servings := entry.Servings
		if servings <= 0 {
			servings = 1
		}
		for _, ingredient := range parsedIngredientsByEntry[entryIndex] {
			name := strings.TrimSpace(ingredient.Name)
			if name == "" {
				continue
			}
			ingredientID := strings.TrimSpace(ingredient.ID)
			catalogIngredient, catalogExists := catalogByID[ingredientID]
			if !catalogExists {
				normalizedName := strings.ToLower(name)
				if matchedByLabel, foundByLabel := catalogByLabel[normalizedName]; foundByLabel {
					catalogIngredient = matchedByLabel
					catalogExists = true
					if ingredientID == "" {
						ingredientID = matchedByLabel.ID
					}
				}
			}

			unit := resolveShoppingListIngredientUnit(ingredient.Unit, catalogIngredient, catalogExists)
			category := resolveShoppingListCategory(catalogIngredient, catalogExists)
			identity := ingredientID
			if identity == "" {
				identity = "name:" + strings.ToLower(name)
			}
			mergeKey := mergedShoppingItemKey{Identity: identity, Unit: unit}
			scaledQuantity := roundToTwoDecimalPlaces(ingredient.Quantity * servings)
			if existingIndex, alreadyMerged := mergedIndexByKey[mergeKey]; alreadyMerged {
				mergedItems[existingIndex].Quantity = roundToTwoDecimalPlaces(mergedItems[existingIndex].Quantity + scaledQuantity)
				mergedItems[existingIndex].AdjustedQuantity = mergedItems[existingIndex].Quantity
				continue
			}
			mergedIndexByKey[mergeKey] = len(mergedItems)
			mergedItems = append(mergedItems, ShoppingListItem{
				IngredientID:     ingredientID,
				Name:             name,
				Quantity:         scaledQuantity,
				AdjustedQuantity: scaledQuantity,
				Unit:             unit,
				Category:         category,
			})
		}
	}

	for index := range mergedItems {
		mergedItems[index].ID = "item-" + strconv.Itoa(index+1)
	}
	return mergedItems, nil
}

// resolveShoppingListIngredientUnit prefers the canonical catalog unit, then the ingredient's normalized unit.
func resolveShoppingListIngredientUnit(
	ingredientUnit string,
	catalogIngredient models.Ingredient,
	catalogExists bool,
) string {
	if catalogExists {
		if normalizedUnit, valid := nutrition.NormalizeCanonicalMealPlanUnit(catalogIngredient.Unit); valid {
			return normalizedUnit
		}
	}
	if normalizedUnit, valid := nutrition.NormalizeCanonicalMealPlanUnit(ingredientUnit); valid {
		return normalizedUnit
	}
	return "gram"
}

// resolveShoppingListCategory maps a catalog category into one of the 8 canonical food groups.
func resolveShoppingListCategory(catalogIngredient models.Ingredient, catalogExists bool) string {
	if catalogExists {
		normalizedCategory := strings.ToLower(strings.TrimSpace(catalogIngredient.Category))
		if _, valid := canonicalShoppingListCategoryLookup[normalizedCategory]; valid {
			return normalizedCategory
		}
	}
	return defaultShoppingListCategory
}

// parseShoppingListItemsJSON decodes ItemsJSON into a non-nil slice.
func parseShoppingListItemsJSON(rawJSON string) []ShoppingListItem {
	if strings.TrimSpace(rawJSON) == "" {
		return []ShoppingListItem{}
	}
	var items []ShoppingListItem
	if unmarshalError := json.Unmarshal([]byte(rawJSON), &items); unmarshalError != nil || items == nil {
		return []ShoppingListItem{}
	}
	return items
}

// buildShoppingListResponse parses ItemsJSON and computes category counts excluding removed items.
func buildShoppingListResponse(list models.ShoppingList) ShoppingListResponse {
	items := parseShoppingListItemsJSON(list.ItemsJSON)
	categoryCounts := make(map[string]int)
	for _, item := range items {
		if item.IsRemoved {
			continue
		}
		categoryCounts[item.Category]++
	}
	return ShoppingListResponse{
		ID:             list.ID,
		Title:          list.Title,
		SourceType:     list.SourceType,
		SourceID:       list.SourceID,
		Items:          items,
		CategoryCounts: categoryCounts,
		CreatedAt:      list.CreatedAt,
		UpdatedAt:      list.UpdatedAt,
	}
}
