// Vitest unit tests for Slice 3B recipe schemas, helpers, and the friendly unit formatter
// (lib/schemas/nutritionRecipeSchema.ts). Covers valid/invalid payloads for portion adjustment,
// ingredient substitution, AI generation, cookbook filter ranges, NaN/Infinity rejection, and
// presentation-only helpers.
import { describe, expect, it } from "vitest"

import {
  adjustRecipePortionsRequestSchema,
  formatFriendlyIngredientQuantity,
  generateRecipeRequestSchema,
  inferRecipeIngredientUnit,
  nutritionValuesSchema,
  recipeFilterSchema,
  recipeSchema,
  resolveRecipeImagePath,
  substituteIngredientRequestSchema,
  type Recipe,
} from "../lib/schemas/nutritionRecipeSchema"

const validCatalogRecipe: Recipe = {
  id: "rec-123",
  ownerUserId: null,
  title: "Grilled Chicken Bowl",
  cuisine: "Mediterranean",
  meal: "lunch",
  servings: 2,
  ingredients: [{ id: "ing-1", name: "chicken breast", quantity: 200 }],
  summary: "A light high-protein bowl.",
  time: 30,
  difficulty_level: "easy",
  dietary_tags: ["high-protein", "gluten-free"],
  allergens: [],
  source: "seed",
  img: "/images/recipes/lunch.svg",
  preparation: [{ step: "Grill", description: "Grill the chicken.", ingredients: ["ing-1"] }],
  nutrition: { calories: 350, carbs: 20, protein: 40, fats: 12 },
  enhanced_nutrition: {},
  createdAt: "2026-12-19T10:00:00Z",
  updatedAt: "2026-12-19T10:00:00Z",
}

describe("formatFriendlyIngredientQuantity (Slice 3B)", () => {
  it("matches the exact spec examples", () => {
    expect(formatFriendlyIngredientQuantity(240, "milliliter")).toBe("~1 cup (240 ml)")
    expect(formatFriendlyIngredientQuantity(360, "milliliter")).toBe("~1.5 cups (360 ml)")
    expect(formatFriendlyIngredientQuantity(15, "milliliter")).toBe("~1 tbsp (15 ml)")
    expect(formatFriendlyIngredientQuantity(100, "gram")).toBe("~3.5 oz (100 g)")
  })

  it("converts teaspoon, tablespoon, kilogram, and pound quantities sensibly", () => {
    expect(formatFriendlyIngredientQuantity(5, "milliliter")).toBe("~1 tsp (5 ml)")
    expect(formatFriendlyIngredientQuantity(30, "milliliter")).toBe("~2 tbsp (30 ml)")
    expect(formatFriendlyIngredientQuantity(1000, "gram")).toBe("~1.00 kg (1000 g)")
    expect(formatFriendlyIngredientQuantity(454, "gram")).toBe("~1.0 lb (454 g)")
  })

  it("rounds everyday amounts to the nearest kitchen measure or kitchen unit", () => {
    expect(formatFriendlyIngredientQuantity(120, "gram")).toBe("~4.2 oz (120 g)")
    expect(formatFriendlyIngredientQuantity(37, "milliliter")).toBe("~2.5 tbsp (37 ml)")
    expect(formatFriendlyIngredientQuantity(3, "milliliter")).toBe("3 ml")
  })
})

describe("inferRecipeIngredientUnit (presentation-only heuristic)", () => {
  it("classifies liquid ingredient names as milliliters", () => {
    expect(inferRecipeIngredientUnit("Milk")).toBe("milliliter")
    expect(inferRecipeIngredientUnit("olive oil")).toBe("milliliter")
    expect(inferRecipeIngredientUnit("Coconut Milk")).toBe("milliliter")
  })

  it("defaults solid ingredient names to grams", () => {
    expect(inferRecipeIngredientUnit("chicken breast")).toBe("gram")
    expect(inferRecipeIngredientUnit("Rolled Oats")).toBe("gram")
  })
})

describe("resolveRecipeImagePath", () => {
  it("returns the provided image when non-empty", () => {
    expect(resolveRecipeImagePath("/custom.png", "dinner", "Italian")).toBe("/custom.png")
  })

  it("rewrites legacy seeded .svg recipe image paths to .jpg", () => {
    expect(resolveRecipeImagePath("/images/recipes/lunch.svg", "lunch", "Italian")).toBe(
      "/images/recipes/lunch.jpg"
    )
    expect(resolveRecipeImagePath("/images/recipes/italian.svg", "dinner", "Italian")).toBe(
      "/images/recipes/italian.jpg"
    )
    expect(resolveRecipeImagePath("/custom/lunch.svg", "lunch", "Italian")).toBe(
      "/custom/lunch.svg"
    )
  })

  it("falls back by meal, then cuisine, then default", () => {
    expect(resolveRecipeImagePath("", "breakfast", "Italian")).toBe("/images/recipes/breakfast.jpg")
    expect(resolveRecipeImagePath("", "snack", "Indian")).toBe("/images/recipes/snack.jpg")
    expect(resolveRecipeImagePath("", "dessert", "Indian")).toBe("/images/recipes/indian.jpg")
    expect(resolveRecipeImagePath("", "dessert", "Unknown")).toBe("/images/recipes/default.jpg")
  })
})

describe("adjustRecipePortionsRequestSchema", () => {
  it("accepts the inclusive 0.5..24 range including fractional servings", () => {
    expect(adjustRecipePortionsRequestSchema.safeParse({ servings: 0.5 }).success).toBe(true)
    expect(adjustRecipePortionsRequestSchema.safeParse({ servings: 1.5 }).success).toBe(true)
    expect(adjustRecipePortionsRequestSchema.safeParse({ servings: 24 }).success).toBe(true)
  })

  it("rejects out-of-range and non-finite servings", () => {
    expect(adjustRecipePortionsRequestSchema.safeParse({ servings: 0 }).success).toBe(false)
    expect(adjustRecipePortionsRequestSchema.safeParse({ servings: 25 }).success).toBe(false)
    expect(adjustRecipePortionsRequestSchema.safeParse({ servings: Number.NaN }).success).toBe(false)
    expect(adjustRecipePortionsRequestSchema.safeParse({ servings: Number.POSITIVE_INFINITY }).success).toBe(false)
  })
})

describe("substituteIngredientRequestSchema", () => {
  it("accepts a non-blank target with available ingredients", () => {
    expect(
      substituteIngredientRequestSchema.safeParse({
        targetIngredientName: "chicken breast",
        availableIngredients: ["tofu", "chickpeas"],
      }).success
    ).toBe(true)
  })

  it("rejects a blank target ingredient name", () => {
    expect(
      substituteIngredientRequestSchema.safeParse({
        targetIngredientName: "   ",
        availableIngredients: [],
      }).success
    ).toBe(false)
  })
})

describe("generateRecipeRequestSchema", () => {
  const validPayload = {
    meal: "dinner",
    cuisine: "Mediterranean",
    maxTimeMinutes: 30,
    themePrompt: "high protein",
    variationCount: 1,
    save: true,
  }

  it("accepts a valid payload and the 0 / 5 / 240 maxTimeMinutes boundaries", () => {
    expect(generateRecipeRequestSchema.safeParse(validPayload).success).toBe(true)
    expect(generateRecipeRequestSchema.safeParse({ ...validPayload, maxTimeMinutes: 0 }).success).toBe(true)
    expect(generateRecipeRequestSchema.safeParse({ ...validPayload, maxTimeMinutes: 5 }).success).toBe(true)
    expect(generateRecipeRequestSchema.safeParse({ ...validPayload, maxTimeMinutes: 240 }).success).toBe(true)
  })

  it("rejects an invalid meal", () => {
    expect(generateRecipeRequestSchema.safeParse({ ...validPayload, meal: "brunch" }).success).toBe(false)
  })

  it("rejects variationCount outside 0..3", () => {
    expect(generateRecipeRequestSchema.safeParse({ ...validPayload, variationCount: -1 }).success).toBe(false)
    expect(generateRecipeRequestSchema.safeParse({ ...validPayload, variationCount: 4 }).success).toBe(false)
  })

  it("rejects maxTimeMinutes nonzero values outside 5..240", () => {
    expect(generateRecipeRequestSchema.safeParse({ ...validPayload, maxTimeMinutes: 3 }).success).toBe(false)
    expect(generateRecipeRequestSchema.safeParse({ ...validPayload, maxTimeMinutes: 241 }).success).toBe(false)
  })
})

describe("recipeFilterSchema", () => {
  it("accepts a valid filter with numeric ranges and canonical taxonomies", () => {
    expect(
      recipeFilterSchema.safeParse({
        meal: "dinner",
        minCalories: 200,
        maxCalories: 600,
        minProtein: 20,
        maxProtein: 50,
        dietaryTags: ["vegan", "gluten-free"],
        excludeAllergens: ["peanuts"],
        applyProfileRestrictions: true,
      }).success
    ).toBe(true)
  })

  it("rejects negative filter bounds", () => {
    expect(recipeFilterSchema.safeParse({ minCalories: -1 }).success).toBe(false)
    expect(recipeFilterSchema.safeParse({ maxFats: -5 }).success).toBe(false)
  })

  it("rejects inverted min > max filter ranges", () => {
    expect(
      recipeFilterSchema.safeParse({ minProtein: 50, maxProtein: 20 }).success
    ).toBe(false)
    expect(
      recipeFilterSchema.safeParse({ minCalories: 700, maxCalories: 600 }).success
    ).toBe(false)
  })
})

describe("nutritionValuesSchema & recipeSchema", () => {
  it("rejects NaN and Infinity nutrition values", () => {
    expect(
      nutritionValuesSchema.safeParse({ calories: Number.NaN, carbs: 10, protein: 20, fats: 5 }).success
    ).toBe(false)
    expect(
      nutritionValuesSchema.safeParse({ calories: 100, carbs: 10, protein: Number.POSITIVE_INFINITY, fats: 5 })
        .success
    ).toBe(false)
  })

  it("accepts a valid catalog recipe payload", () => {
    expect(recipeSchema.safeParse(validCatalogRecipe).success).toBe(true)
  })

  it("rejects a catalog recipe with non-finite nutrition", () => {
    const invalid = {
      ...validCatalogRecipe,
      nutrition: { calories: Number.NaN, carbs: 20, protein: 40, fats: 12 },
    }
    expect(recipeSchema.safeParse(invalid).success).toBe(false)
  })
})
