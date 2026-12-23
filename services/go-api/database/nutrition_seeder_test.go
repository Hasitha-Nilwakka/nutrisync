// This file contains unit tests for the embedded nutrition catalog seed validation,
// the idempotent seeder helpers, and the asynchronous embedding backfill helpers.
package database

import (
	"context"
	"errors"
	"testing"

	"github.com/pgvector/pgvector-go"
	"nutrysync/go-api/models"
)

// fakeNutritionEmbeddingClient is an in-memory NutritionEmbeddingClient that records batch sizes and can simulate failure.
type fakeNutritionEmbeddingClient struct {
	embedCallCount     int
	receivedBatchSizes []int
	failWithError      error
}

// EmbedTexts records the request and returns one zero-vector per text (or fails when configured).
func (client *fakeNutritionEmbeddingClient) EmbedTexts(_ context.Context, texts []string) ([]pgvector.Vector, error) {
	client.embedCallCount++
	client.receivedBatchSizes = append(client.receivedBatchSizes, len(texts))

	if client.failWithError != nil {
		return nil, client.failWithError
	}

	vectors := make([]pgvector.Vector, 0, len(texts))
	for range texts {
		vectors = append(vectors, pgvector.NewVector(make([]float32, models.NutritionEmbeddingDimensionCount)))
	}
	return vectors, nil
}

// TestEmbeddedIngredientSeedJSONUnmarshalsWithExpectedCountAndSchema verifies the embedded ingredients.json
// has >= 500 unique, schema-valid ingredient records with canonical units and non-negative macros.
func TestEmbeddedIngredientSeedJSONUnmarshalsWithExpectedCountAndSchema(testingInstance *testing.T) {
	ingredients, loadError := LoadEmbeddedIngredientSeedRecords()
	if loadError != nil {
		testingInstance.Fatalf("expected ingredients.json to unmarshal, got: %v", loadError)
	}
	if len(ingredients) < 500 {
		testingInstance.Fatalf("expected >= 500 ingredients, got %d", len(ingredients))
	}

	seenIDs := make(map[string]struct{}, len(ingredients))
	seenLabels := make(map[string]struct{}, len(ingredients))
	for _, ingredient := range ingredients {
		if ingredient.ID == "" || ingredient.Label == "" || ingredient.Category == "" {
			testingInstance.Errorf("ingredient missing required scalar field: %+v", ingredient)
		}
		if ingredient.Unit != "gram" && ingredient.Unit != "milliliter" {
			testingInstance.Errorf("ingredient %s has non-canonical unit %q", ingredient.ID, ingredient.Unit)
		}
		if ingredient.Quantity <= 0 {
			testingInstance.Errorf("ingredient %s has non-positive quantity %v", ingredient.ID, ingredient.Quantity)
		}
		if ingredient.Nutrition.Calories < 0 || ingredient.Nutrition.Carbs < 0 ||
			ingredient.Nutrition.Protein < 0 || ingredient.Nutrition.Fats < 0 {
			testingInstance.Errorf("ingredient %s has negative macro value %+v", ingredient.ID, ingredient.Nutrition)
		}
		if _, duplicate := seenIDs[ingredient.ID]; duplicate {
			testingInstance.Errorf("duplicate ingredient id %q", ingredient.ID)
		}
		if _, duplicate := seenLabels[ingredient.Label]; duplicate {
			testingInstance.Errorf("duplicate ingredient label %q", ingredient.Label)
		}
		seenIDs[ingredient.ID] = struct{}{}
		seenLabels[ingredient.Label] = struct{}{}
	}
}

// TestEmbeddedRecipeSeedJSONUnmarshalsWithExpectedCountAndSchema verifies the embedded recipes.json
// has >= 500 unique, schema-valid recipe records with all four meal types represented.
func TestEmbeddedRecipeSeedJSONUnmarshalsWithExpectedCountAndSchema(testingInstance *testing.T) {
	recipes, loadError := LoadEmbeddedRecipeSeedRecords()
	if loadError != nil {
		testingInstance.Fatalf("expected recipes.json to unmarshal, got: %v", loadError)
	}
	if len(recipes) < 500 {
		testingInstance.Fatalf("expected >= 500 recipes, got %d", len(recipes))
	}

	seenIDs := make(map[string]struct{}, len(recipes))
	seenMeals := make(map[string]struct{})
	for _, recipe := range recipes {
		if recipe.ID == "" || recipe.Title == "" || recipe.Cuisine == "" || recipe.Meal == "" {
			testingInstance.Errorf("recipe missing required scalar field: %+v", recipe)
		}
		if recipe.Servings <= 0 {
			testingInstance.Errorf("recipe %s has non-positive servings %d", recipe.ID, recipe.Servings)
		}
		if len(recipe.Ingredients) == 0 {
			testingInstance.Errorf("recipe %s has no ingredients", recipe.ID)
		}
		if _, duplicate := seenIDs[recipe.ID]; duplicate {
			testingInstance.Errorf("duplicate recipe id %q", recipe.ID)
		}
		seenIDs[recipe.ID] = struct{}{}
		seenMeals[recipe.Meal] = struct{}{}
	}

	for _, requiredMeal := range []string{"breakfast", "lunch", "dinner", "snack"} {
		if _, present := seenMeals[requiredMeal]; !present {
			testingInstance.Errorf("expected meal type %q to be represented", requiredMeal)
		}
	}
}

// TestSeedNutritionCatalogFromEmbeddedJSONRejectsNilDatabase verifies nil-database guard.
func TestSeedNutritionCatalogFromEmbeddedJSONRejectsNilDatabase(testingInstance *testing.T) {
	if seedError := SeedNutritionCatalogFromEmbeddedJSON(nil); seedError == nil {
		testingInstance.Fatal("expected error when database connection is nil")
	}
}

// TestInsertIngredientAndRecipeHelpersRejectNilDatabase verifies nil-database guards on the idempotent insert helpers.
func TestInsertIngredientAndRecipeHelpersRejectNilDatabase(testingInstance *testing.T) {
	if insertError := InsertIngredientsIdempotently(nil, []models.Ingredient{{ID: "ing-0001"}}); insertError == nil {
		testingInstance.Fatal("expected error when inserting ingredients with nil database")
	}
	if insertError := InsertRecipesIdempotently(nil, []models.Recipe{{ID: "rec-0001"}}); insertError == nil {
		testingInstance.Fatal("expected error when inserting recipes with nil database")
	}
}

// TestEmbedIngredientBatchesChunksIntoBatchesOfSixtyFour verifies batching and vector assignment.
func TestEmbedIngredientBatchesChunksIntoBatchesOfSixtyFour(testingInstance *testing.T) {
	ingredients := make([]models.Ingredient, 130)
	for index := range ingredients {
		ingredients[index] = models.Ingredient{
			ID:       "ing-0001",
			Label:    "test ingredient",
			Category: "produce",
		}
	}

	client := &fakeNutritionEmbeddingClient{}
	embedded, embeddingError := embedIngredientBatches(context.Background(), ingredients, 64, client)
	if embeddingError != nil {
		testingInstance.Fatalf("expected embedIngredientBatches to succeed, got: %v", embeddingError)
	}
	if client.embedCallCount != 3 {
		testingInstance.Fatalf("expected 3 embedding calls for 130 ingredients, got %d", client.embedCallCount)
	}
	if len(client.receivedBatchSizes) != 3 || client.receivedBatchSizes[0] != 64 ||
		client.receivedBatchSizes[1] != 64 || client.receivedBatchSizes[2] != 2 {
		testingInstance.Fatalf("expected batch sizes [64 64 2], got %v", client.receivedBatchSizes)
	}
	if len(embedded) != 130 {
		testingInstance.Fatalf("expected 130 embedded ingredients, got %d", len(embedded))
	}
	for _, ingredient := range embedded {
		if ingredient.Embedding == nil || len(ingredient.Embedding.Slice()) != models.NutritionEmbeddingDimensionCount {
			testingInstance.Errorf("expected non-nil %d-dim embedding, got %+v", models.NutritionEmbeddingDimensionCount, ingredient.Embedding)
		}
	}
}

// TestEmbedIngredientBatchesHandlesClientFailureWithoutPanic verifies py-ai unavailability surfaces an error cleanly.
func TestEmbedIngredientBatchesHandlesClientFailureWithoutPanic(testingInstance *testing.T) {
	ingredients := []models.Ingredient{{ID: "ing-0001", Label: "test"}}

	client := &fakeNutritionEmbeddingClient{failWithError: errors.New("py-ai unavailable")}
	if _, embeddingError := embedIngredientBatches(context.Background(), ingredients, 64, client); embeddingError == nil {
		testingInstance.Fatal("expected error when embedding client fails")
	}
}

// TestAssignIngredientEmbeddingsRejectsCountMismatch verifies vector count validation.
func TestAssignIngredientEmbeddingsRejectsCountMismatch(testingInstance *testing.T) {
	ingredients := []models.Ingredient{{ID: "ing-0001"}, {ID: "ing-0002"}}
	vectors := []pgvector.Vector{pgvector.NewVector(make([]float32, models.NutritionEmbeddingDimensionCount))}

	if assignmentError := assignIngredientEmbeddings(ingredients, vectors); assignmentError == nil {
		testingInstance.Fatal("expected error when embedding count does not match ingredient count")
	}
}

// TestRunNutritionEmbeddingBackfillOnceRejectsNilDependencies verifies nil guards before any work begins.
func TestRunNutritionEmbeddingBackfillOnceRejectsNilDependencies(testingInstance *testing.T) {
	if backfillError := RunNutritionEmbeddingBackfillOnce(context.Background(), nil, &fakeNutritionEmbeddingClient{}); backfillError == nil {
		testingInstance.Fatal("expected error when database connection is nil")
	}
	if backfillError := RunNutritionEmbeddingBackfillOnce(context.Background(), nil, nil); backfillError == nil {
		testingInstance.Fatal("expected error when embedding client is nil")
	}
}

// TestBuildIngredientEmbeddingTextsUsesCanonicalFormat verifies Section 2.4 ingredient text rendering.
func TestBuildIngredientEmbeddingTextsUsesCanonicalFormat(testingInstance *testing.T) {
	ingredient := models.Ingredient{
		Label:    "white rice",
		Category: "grains-bakery",
		Nutrition: models.NutritionFacts{
			Calories: 365,
			Protein:  7.1,
			Carbs:    80.0,
			Fats:     0.7,
		},
	}

	texts := buildIngredientEmbeddingTexts([]models.Ingredient{ingredient})
	expectedText := "white rice (grains-bakery): 365 kcal, 7.1g protein, 80g carbs, 0.7g fats"
	if len(texts) != 1 || texts[0] != expectedText {
		testingInstance.Fatalf("expected canonical ingredient text %q, got %v", expectedText, texts)
	}
}
