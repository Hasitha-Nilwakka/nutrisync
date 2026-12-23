// This file contains unit tests for the Ingredient and Recipe catalog models,
// including the canonical Section 2.4 embedding text rendering.
package models

import "testing"

// TestIngredientBuildEmbeddingTextMatchesCanonicalFormat verifies Section 2.4 ingredient text rendering.
func TestIngredientBuildEmbeddingTextMatchesCanonicalFormat(testingInstance *testing.T) {
	ingredient := Ingredient{
		Label:    "white rice",
		Category: "grains-bakery",
		Nutrition: NutritionFacts{
			Calories: 365,
			Protein:  7.1,
			Carbs:    80.0,
			Fats:     0.7,
		},
	}

	expectedText := "white rice (grains-bakery): 365 kcal, 7.1g protein, 80g carbs, 0.7g fats"
	if actualText := ingredient.BuildEmbeddingText(); actualText != expectedText {
		testingInstance.Fatalf("expected %q, got %q", expectedText, actualText)
	}
}

// TestRecipeBuildEmbeddingTextMatchesCanonicalFormat verifies Section 2.4 recipe text rendering.
func TestRecipeBuildEmbeddingTextMatchesCanonicalFormat(testingInstance *testing.T) {
	recipe := Recipe{
		Title:       "Mediterranean Quinoa Bowl",
		Meal:        "lunch",
		Cuisine:     "Mediterranean",
		Summary:     "A refreshing Mediterranean-style quinoa bowl packed with vegetables and protein.",
		DietaryTags: []string{"vegetarian", "gluten-free", "high-protein", "mediterranean"},
		Ingredients: []RecipeIngredient{
			{ID: "ing-0010", Name: "quinoa", Quantity: 180},
			{ID: "ing-0003", Name: "carrot", Quantity: 100},
		},
	}

	expectedText := "Mediterranean Quinoa Bowl — lunch, Mediterranean cuisine. " +
		"A refreshing Mediterranean-style quinoa bowl packed with vegetables and protein. " +
		"Tags: vegetarian, gluten-free, high-protein, mediterranean. Ingredients: quinoa, carrot."
	if actualText := recipe.BuildEmbeddingText(); actualText != expectedText {
		testingInstance.Fatalf("expected %q, got %q", expectedText, actualText)
	}
}

// TestNutritionCatalogModelsDeclareExpectedTableNames verifies explicit table names.
func TestNutritionCatalogModelsDeclareExpectedTableNames(testingInstance *testing.T) {
	if (Ingredient{}).TableName() != "ingredients" {
		testingInstance.Fatalf("expected ingredients table name, got %q", (Ingredient{}).TableName())
	}
	if (Recipe{}).TableName() != "recipes" {
		testingInstance.Fatalf("expected recipes table name, got %q", (Recipe{}).TableName())
	}
}
