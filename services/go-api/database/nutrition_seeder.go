// This file provides the synchronous idempotent nutrition catalog seeder and the asynchronous
// embedding backfill that populates pgvector embeddings for seeded ingredients and recipes.
// Seed JSON is compiled into the binary via //go:embed so the alpine Docker image needs no extra copies.
package database

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"log"
	"math"
	"strings"
	"time"

	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"nutrysync/go-api/models"
	"nutrysync/go-api/nutrition"
)

//go:embed seed/ingredients.json
var embeddedIngredientSeedJSON []byte

//go:embed seed/recipes.json
var embeddedRecipeSeedJSON []byte

const (
	nutritionEmbeddingBackfillBatchSize     = 64
	nutritionEmbeddingBackfillRetryInterval = 10 * time.Second
	nutritionEmbeddingBackfillIdleInterval  = 5 * time.Minute
	nutritionEmbeddingBatchTimeout          = 60 * time.Second
	nutritionSeedInsertBatchSize            = 200
)

// LoadEmbeddedIngredientSeedRecords unmarshals the embedded ingredients.json seed file into Ingredient models.
func LoadEmbeddedIngredientSeedRecords() ([]models.Ingredient, error) {
	var ingredients []models.Ingredient
	if unmarshalError := json.Unmarshal(embeddedIngredientSeedJSON, &ingredients); unmarshalError != nil {
		return nil, unmarshalError
	}
	return ingredients, nil
}

// LoadEmbeddedRecipeSeedRecords unmarshals the embedded recipes.json seed file into Recipe models and
// deterministically computes each recipe's per-serving Micronutrients from the embedded ingredient catalog.
// Seeded recipes are also marked verified and approved so they rank higher in community RAG retrieval.
func LoadEmbeddedRecipeSeedRecords() ([]models.Recipe, error) {
	var recipes []models.Recipe
	if unmarshalError := json.Unmarshal(embeddedRecipeSeedJSON, &recipes); unmarshalError != nil {
		return nil, unmarshalError
	}

	ingredients, ingredientLoadError := LoadEmbeddedIngredientSeedRecords()
	if ingredientLoadError != nil {
		return nil, ingredientLoadError
	}
	ingredientLookup := BuildIngredientMicronutrientLookup(ingredients)

	for index := range recipes {
		recipes[index].Micronutrients = ComputeRecipeMicronutrientsPerServing(recipes[index], ingredientLookup)
		recipes[index].IsVerified = true
		recipes[index].ModerationStatus = models.RecipeModerationStatusApproved
	}

	return recipes, nil
}

// SeedNutritionCatalogFromEmbeddedJSON idempotently inserts missing ingredients first, then recipes,
// inside a single transaction using OnConflict DoNothing so repeated startups are no-ops.
func SeedNutritionCatalogFromEmbeddedJSON(databaseConnection *gorm.DB) error {
	if databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}

	ingredients, ingredientLoadError := LoadEmbeddedIngredientSeedRecords()
	if ingredientLoadError != nil {
		return ingredientLoadError
	}

	recipes, recipeLoadError := LoadEmbeddedRecipeSeedRecords()
	if recipeLoadError != nil {
		return recipeLoadError
	}

	return databaseConnection.Transaction(func(transaction *gorm.DB) error {
		if ingredientInsertError := InsertIngredientsIdempotently(transaction, ingredients); ingredientInsertError != nil {
			return ingredientInsertError
		}
		if recipeInsertError := InsertRecipesIdempotently(transaction, recipes); recipeInsertError != nil {
			return recipeInsertError
		}
		return BackfillRecipeMicronutrients(transaction)
	})
}

// InsertIngredientsIdempotently inserts ingredient rows, skipping any whose id already exists.
func InsertIngredientsIdempotently(databaseConnection *gorm.DB, ingredients []models.Ingredient) error {
	if databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}
	if len(ingredients) == 0 {
		return nil
	}

	return databaseConnection.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoNothing: true,
	}).CreateInBatches(&ingredients, nutritionSeedInsertBatchSize).Error
}

// InsertRecipesIdempotently inserts recipe rows, skipping any whose id already exists.
func InsertRecipesIdempotently(databaseConnection *gorm.DB, recipes []models.Recipe) error {
	if databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}
	if len(recipes) == 0 {
		return nil
	}

	return databaseConnection.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoNothing: true,
	}).CreateInBatches(&recipes, nutritionSeedInsertBatchSize).Error
}

// BuildIngredientMicronutrientLookup indexes ingredients by both lowercase ID and lowercase label so recipe
// ingredient references can be resolved deterministically when computing per-serving micronutrients.
func BuildIngredientMicronutrientLookup(ingredients []models.Ingredient) map[string]models.Ingredient {
	lookup := make(map[string]models.Ingredient, len(ingredients)*2)
	for _, ingredient := range ingredients {
		lookup["id:"+strings.ToLower(strings.TrimSpace(ingredient.ID))] = ingredient
		lookup["label:"+strings.ToLower(strings.TrimSpace(ingredient.Label))] = ingredient
	}
	return lookup
}

// resolveIngredientFromLookup finds the catalog ingredient matching a recipe ingredient reference by ID first,
// then by case-insensitive label, returning the ingredient and whether it was found.
func resolveIngredientFromLookup(
	recipeIngredient models.RecipeIngredient,
	lookup map[string]models.Ingredient,
) (models.Ingredient, bool) {
	if trimmedID := strings.ToLower(strings.TrimSpace(recipeIngredient.ID)); trimmedID != "" {
		if ingredient, exists := lookup["id:"+trimmedID]; exists {
			return ingredient, true
		}
	}
	if trimmedLabel := strings.ToLower(strings.TrimSpace(recipeIngredient.Name)); trimmedLabel != "" {
		if ingredient, exists := lookup["label:"+trimmedLabel]; exists {
			return ingredient, true
		}
	}
	return models.Ingredient{}, false
}

// ComputeRecipeMicronutrientsPerServing sums each ingredient's micronutrients scaled by its quantity relative
// to the ingredient reference quantity (per-100 gram/milliliter), then divides by the recipe's serving count.
func ComputeRecipeMicronutrientsPerServing(
	recipe models.Recipe,
	ingredientLookup map[string]models.Ingredient,
) models.Micronutrients {
	var totals models.Micronutrients
	for _, recipeIngredient := range recipe.Ingredients {
		ingredient, found := resolveIngredientFromLookup(recipeIngredient, ingredientLookup)
		if !found || ingredient.Quantity <= 0 {
			continue
		}
		scale := recipeIngredient.Quantity / ingredient.Quantity
		totals.VitaminDMcg += ingredient.Micronutrients.VitaminDMcg * scale
		totals.VitaminB12Mcg += ingredient.Micronutrients.VitaminB12Mcg * scale
		totals.VitaminCMg += ingredient.Micronutrients.VitaminCMg * scale
		totals.IronMg += ingredient.Micronutrients.IronMg * scale
		totals.CalciumMg += ingredient.Micronutrients.CalciumMg * scale
		totals.MagnesiumMg += ingredient.Micronutrients.MagnesiumMg * scale
		totals.PotassiumMg += ingredient.Micronutrients.PotassiumMg * scale
		totals.SodiumMg += ingredient.Micronutrients.SodiumMg * scale
		totals.FiberG += ingredient.Micronutrients.FiberG * scale
	}

	servings := recipe.Servings
	if servings <= 0 {
		servings = 1
	}
	totals.VitaminDMcg = roundSeedMicronutrient(totals.VitaminDMcg / float64(servings))
	totals.VitaminB12Mcg = roundSeedMicronutrient(totals.VitaminB12Mcg / float64(servings))
	totals.VitaminCMg = roundSeedMicronutrient(totals.VitaminCMg / float64(servings))
	totals.IronMg = roundSeedMicronutrient(totals.IronMg / float64(servings))
	totals.CalciumMg = roundSeedMicronutrient(totals.CalciumMg / float64(servings))
	totals.MagnesiumMg = roundSeedMicronutrient(totals.MagnesiumMg / float64(servings))
	totals.PotassiumMg = roundSeedMicronutrient(totals.PotassiumMg / float64(servings))
	totals.SodiumMg = roundSeedMicronutrient(totals.SodiumMg / float64(servings))
	totals.FiberG = roundSeedMicronutrient(totals.FiberG / float64(servings))
	return totals
}

// roundSeedMicronutrient rounds a micronutrient value to 2 decimal places for deterministic, compact storage.
func roundSeedMicronutrient(value float64) float64 {
	return math.Round(value*100) / 100
}

// BackfillRecipeMicronutrients idempotently recomputes per-serving Micronutrients for existing recipe rows whose
// micronutrients_json column is still NULL, empty, or the default "{}" (i.e. rows seeded before this feature).
func BackfillRecipeMicronutrients(databaseConnection *gorm.DB) error {
	if databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}

	var ingredients []models.Ingredient
	if lookupError := databaseConnection.Find(&ingredients).Error; lookupError != nil {
		return lookupError
	}
	ingredientLookup := BuildIngredientMicronutrientLookup(ingredients)

	var recipesNeedingBackfill []models.Recipe
	if queryError := databaseConnection.
		Where("micronutrients_json IS NULL OR micronutrients_json = '' OR micronutrients_json = '{}'").
		Find(&recipesNeedingBackfill).Error; queryError != nil {
		return queryError
	}

	for _, recipe := range recipesNeedingBackfill {
		microJSON, marshalError := json.Marshal(ComputeRecipeMicronutrientsPerServing(recipe, ingredientLookup))
		if marshalError != nil {
			return marshalError
		}
		if updateError := databaseConnection.Model(&models.Recipe{}).
			Where("id = ?", recipe.ID).
			Update("micronutrients_json", string(microJSON)).Error; updateError != nil {
			return updateError
		}
	}

	return nil
}

// StartNutritionEmbeddingBackfill launches a background goroutine that polls py-ai until reachable and
// embeds catalog rows where embedding IS NULL. It never blocks or crashes startup when py-ai is unavailable.
func StartNutritionEmbeddingBackfill(
	databaseConnection *gorm.DB,
	embeddingClient nutrition.NutritionEmbeddingClient,
) {
	if databaseConnection == nil || embeddingClient == nil {
		log.Println("nutrition embedding backfill skipped: database connection and embedding client are required")
		return
	}

	go runNutritionEmbeddingBackfillLoop(databaseConnection, embeddingClient)
}

// runNutritionEmbeddingBackfillLoop runs incremental backfill passes, retrying quickly on error
// and backing off to nutritionEmbeddingBackfillIdleInterval once all catalog rows are embedded.
func runNutritionEmbeddingBackfillLoop(
	databaseConnection *gorm.DB,
	embeddingClient nutrition.NutritionEmbeddingClient,
) {
	for {
		backfillError := RunNutritionEmbeddingBackfillOnce(context.Background(), databaseConnection, embeddingClient)
		if backfillError != nil {
			log.Printf("nutrition embedding backfill pass failed (will retry): %v", backfillError)
			time.Sleep(nutritionEmbeddingBackfillRetryInterval)
			continue
		}

		time.Sleep(nutritionEmbeddingBackfillIdleInterval)
	}
}

// RunNutritionEmbeddingBackfillOnce performs one full backfill pass over ingredients and then recipes.
// It returns an error on the first unreachable/failed py-ai call or database write.
func RunNutritionEmbeddingBackfillOnce(
	ctx context.Context,
	databaseConnection *gorm.DB,
	embeddingClient nutrition.NutritionEmbeddingClient,
) error {
	if databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}
	if embeddingClient == nil {
		return errors.New("embedding client must not be nil")
	}

	if ingredientError := backfillIngredientEmbeddings(ctx, databaseConnection, embeddingClient); ingredientError != nil {
		return ingredientError
	}
	if recipeError := backfillRecipeEmbeddings(ctx, databaseConnection, embeddingClient); recipeError != nil {
		return recipeError
	}
	return nil
}

// backfillIngredientEmbeddings loads ingredient rows with a NULL embedding in fixed-size batches,
// embeds each batch under its own timeout, and persists it immediately so partial progress is never lost.
func backfillIngredientEmbeddings(
	ctx context.Context,
	databaseConnection *gorm.DB,
	embeddingClient nutrition.NutritionEmbeddingClient,
) error {
	for {
		var batch []models.Ingredient
		queryError := databaseConnection.WithContext(ctx).
			Where("embedding IS NULL").
			Order("id ASC").
			Limit(nutritionEmbeddingBackfillBatchSize).
			Find(&batch).Error
		if queryError != nil {
			return queryError
		}
		if len(batch) == 0 {
			return nil
		}

		batchContext, cancelBatchContext := context.WithTimeout(ctx, nutritionEmbeddingBatchTimeout)
		embeddedBatch, embeddingError := embedIngredientBatches(
			batchContext,
			batch,
			nutritionEmbeddingBackfillBatchSize,
			embeddingClient,
		)
		if embeddingError == nil {
			embeddingError = updateIngredientEmbeddings(batchContext, databaseConnection, embeddedBatch)
		}
		cancelBatchContext()
		if embeddingError != nil {
			return embeddingError
		}
	}
}

// backfillRecipeEmbeddings loads recipe rows with a NULL embedding in fixed-size batches,
// embeds each batch under its own timeout, and persists it immediately so partial progress is never lost.
func backfillRecipeEmbeddings(
	ctx context.Context,
	databaseConnection *gorm.DB,
	embeddingClient nutrition.NutritionEmbeddingClient,
) error {
	for {
		var batch []models.Recipe
		queryError := databaseConnection.WithContext(ctx).
			Where("embedding IS NULL").
			Order("id ASC").
			Limit(nutritionEmbeddingBackfillBatchSize).
			Find(&batch).Error
		if queryError != nil {
			return queryError
		}
		if len(batch) == 0 {
			return nil
		}

		batchContext, cancelBatchContext := context.WithTimeout(ctx, nutritionEmbeddingBatchTimeout)
		embeddedBatch, embeddingError := embedRecipeBatches(
			batchContext,
			batch,
			nutritionEmbeddingBackfillBatchSize,
			embeddingClient,
		)
		if embeddingError == nil {
			embeddingError = updateRecipeEmbeddings(batchContext, databaseConnection, embeddedBatch)
		}
		cancelBatchContext()
		if embeddingError != nil {
			return embeddingError
		}
	}
}

// embedIngredientBatches splits ingredients into fixed-size batches, embeds each batch's canonical text,
// and assigns the returned vectors back onto the ingredient records.
func embedIngredientBatches(
	ctx context.Context,
	ingredients []models.Ingredient,
	batchSize int,
	embeddingClient nutrition.NutritionEmbeddingClient,
) ([]models.Ingredient, error) {
	if len(ingredients) == 0 {
		return ingredients, nil
	}
	if embeddingClient == nil {
		return nil, errors.New("embedding client must not be nil")
	}

	resolvedBatchSize := resolveEmbeddingBatchSize(batchSize)
	embeddedIngredients := append([]models.Ingredient(nil), ingredients...)

	for batchStart := 0; batchStart < len(embeddedIngredients); batchStart += resolvedBatchSize {
		batchEnd := batchStart + resolvedBatchSize
		if batchEnd > len(embeddedIngredients) {
			batchEnd = len(embeddedIngredients)
		}
		batch := embeddedIngredients[batchStart:batchEnd]

		vectors, embeddingError := embeddingClient.EmbedTexts(ctx, buildIngredientEmbeddingTexts(batch))
		if embeddingError != nil {
			return nil, embeddingError
		}
		if assignmentError := assignIngredientEmbeddings(batch, vectors); assignmentError != nil {
			return nil, assignmentError
		}
	}

	return embeddedIngredients, nil
}

// embedRecipeBatches splits recipes into fixed-size batches, embeds each batch's canonical text,
// and assigns the returned vectors back onto the recipe records.
func embedRecipeBatches(
	ctx context.Context,
	recipes []models.Recipe,
	batchSize int,
	embeddingClient nutrition.NutritionEmbeddingClient,
) ([]models.Recipe, error) {
	if len(recipes) == 0 {
		return recipes, nil
	}
	if embeddingClient == nil {
		return nil, errors.New("embedding client must not be nil")
	}

	resolvedBatchSize := resolveEmbeddingBatchSize(batchSize)
	embeddedRecipes := append([]models.Recipe(nil), recipes...)

	for batchStart := 0; batchStart < len(embeddedRecipes); batchStart += resolvedBatchSize {
		batchEnd := batchStart + resolvedBatchSize
		if batchEnd > len(embeddedRecipes) {
			batchEnd = len(embeddedRecipes)
		}
		batch := embeddedRecipes[batchStart:batchEnd]

		vectors, embeddingError := embeddingClient.EmbedTexts(ctx, buildRecipeEmbeddingTexts(batch))
		if embeddingError != nil {
			return nil, embeddingError
		}
		if assignmentError := assignRecipeEmbeddings(batch, vectors); assignmentError != nil {
			return nil, assignmentError
		}
	}

	return embeddedRecipes, nil
}

// buildIngredientEmbeddingTexts renders the canonical embedding text for each ingredient.
func buildIngredientEmbeddingTexts(ingredients []models.Ingredient) []string {
	texts := make([]string, 0, len(ingredients))
	for _, ingredient := range ingredients {
		texts = append(texts, ingredient.BuildEmbeddingText())
	}
	return texts
}

// buildRecipeEmbeddingTexts renders the canonical embedding text for each recipe.
func buildRecipeEmbeddingTexts(recipes []models.Recipe) []string {
	texts := make([]string, 0, len(recipes))
	for _, recipe := range recipes {
		texts = append(texts, recipe.BuildEmbeddingText())
	}
	return texts
}

// assignIngredientEmbeddings validates that one vector exists per ingredient and assigns them in order.
func assignIngredientEmbeddings(ingredients []models.Ingredient, vectors []pgvector.Vector) error {
	if len(vectors) != len(ingredients) {
		return errors.New("embedding count does not match ingredient count")
	}
	for index := range ingredients {
		vectorCopy := vectors[index]
		ingredients[index].Embedding = &vectorCopy
	}
	return nil
}

// assignRecipeEmbeddings validates that one vector exists per recipe and assigns them in order.
func assignRecipeEmbeddings(recipes []models.Recipe, vectors []pgvector.Vector) error {
	if len(vectors) != len(recipes) {
		return errors.New("embedding count does not match recipe count")
	}
	for index := range recipes {
		vectorCopy := vectors[index]
		recipes[index].Embedding = &vectorCopy
	}
	return nil
}

// updateIngredientEmbeddings persists each ingredient's embedding inside a single transaction.
func updateIngredientEmbeddings(
	ctx context.Context,
	databaseConnection *gorm.DB,
	ingredients []models.Ingredient,
) error {
	return databaseConnection.WithContext(ctx).Transaction(func(transaction *gorm.DB) error {
		for _, ingredient := range ingredients {
			if ingredient.Embedding == nil {
				continue
			}
			if updateError := transaction.Model(&models.Ingredient{}).
				Where("id = ?", ingredient.ID).
				Update("embedding", *ingredient.Embedding).Error; updateError != nil {
				return updateError
			}
		}
		return nil
	})
}

// updateRecipeEmbeddings persists each recipe's embedding inside a single transaction.
func updateRecipeEmbeddings(
	ctx context.Context,
	databaseConnection *gorm.DB,
	recipes []models.Recipe,
) error {
	return databaseConnection.WithContext(ctx).Transaction(func(transaction *gorm.DB) error {
		for _, recipe := range recipes {
			if recipe.Embedding == nil {
				continue
			}
			if updateError := transaction.Model(&models.Recipe{}).
				Where("id = ?", recipe.ID).
				Update("embedding", *recipe.Embedding).Error; updateError != nil {
				return updateError
			}
		}
		return nil
	})
}

// resolveEmbeddingBatchSize returns batchSize when positive, otherwise the default backfill batch size.
func resolveEmbeddingBatchSize(batchSize int) int {
	if batchSize <= 0 {
		return nutritionEmbeddingBackfillBatchSize
	}
	return batchSize
}
