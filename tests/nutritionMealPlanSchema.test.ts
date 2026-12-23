// Vitest unit tests for Slice 4B meal-plan & shopping-list schemas, helpers, and category metadata
// (lib/schemas/nutritionMealPlanSchema.ts). Covers valid/invalid request payloads (calendar-date
// validation, NaN/Infinity rejection, servings/quantity bounds, unit enums), scaled-nutrition math,
// the canonical 8-category order/labels, and the entry JSON-string parsing helpers.
import { describe, expect, it } from "vitest"

import {
  SHOPPING_CATEGORY_LABELS,
  SHOPPING_CATEGORY_ORDER,
  addManualMealSchema,
  computeScaledMealNutrition,
  generateMealPlanSchema,
  generateShoppingListSchema,
  parseDailyTotals,
  parseMealPlanAlternatives,
  parseMealPlanAllergens,
  parseMealPlanDietaryTags,
  parseMealPlanIngredients,
  parseMealPlanNutrition,
  parseMealPlanPreparation,
  parsePipelineSteps,
  shoppingListItemUpdateSchema,
  type NutritionValues,
} from "../lib/schemas/nutritionMealPlanSchema"

const VALID_NUTRITION: NutritionValues = { calories: 400, carbs: 50, protein: 30, fats: 12 }

describe("generateMealPlanSchema (Slice 4B)", () => {
  it("accepts a valid weekly plan with structure", () => {
    const result = generateMealPlanSchema.safeParse({
      title: "  High-Protein Week  ",
      duration: "weekly",
      startDate: "2026-12-21",
      mealsPerDay: 3,
      snacksPerDay: 1,
      mealStructure: ["breakfast", "lunch", "snack", "dinner"],
    })
    expect(result.success).toBe(true)
    if (result.success) {
      expect(result.data.title).toBe("High-Protein Week")
      expect(result.data.mealStructure).toHaveLength(4)
    }
  })

  it("accepts a minimal daily plan without optional fields", () => {
    const result = generateMealPlanSchema.safeParse({
      title: "Quick day",
      duration: "daily",
      startDate: "2026-12-21",
    })
    expect(result.success).toBe(true)
  })

  it("rejects a blank or over-long title", () => {
    expect(generateMealPlanSchema.safeParse({ title: "   ", duration: "daily", startDate: "2026-12-21" }).success).toBe(false)
    expect(
      generateMealPlanSchema.safeParse({
        title: "a".repeat(101),
        duration: "daily",
        startDate: "2026-12-21",
      }).success
    ).toBe(false)
  })

  it("rejects an invalid duration enum", () => {
    const result = generateMealPlanSchema.safeParse({
      title: "Week",
      duration: "monthly",
      startDate: "2026-12-21",
    })
    expect(result.success).toBe(false)
  })

  it("rejects malformed and impossible calendar dates", () => {
    expect(generateMealPlanSchema.safeParse({ title: "X", duration: "daily", startDate: "21-12-2026" }).success).toBe(false)
    expect(generateMealPlanSchema.safeParse({ title: "X", duration: "daily", startDate: "2026-02-31" }).success).toBe(false)
    expect(generateMealPlanSchema.safeParse({ title: "X", duration: "daily", startDate: "2026-13-01" }).success).toBe(false)
    expect(generateMealPlanSchema.safeParse({ title: "X", duration: "daily", startDate: "2026-00-10" }).success).toBe(false)
  })

  it("accepts a leap-day date", () => {
    const result = generateMealPlanSchema.safeParse({ title: "X", duration: "daily", startDate: "2028-02-29" })
    expect(result.success).toBe(true)
  })

  it("bounds mealsPerDay (1..6) and snacksPerDay (0..4)", () => {
    const base = { title: "X", duration: "weekly", startDate: "2026-12-21" }
    expect(generateMealPlanSchema.safeParse({ ...base, mealsPerDay: 0 }).success).toBe(false)
    expect(generateMealPlanSchema.safeParse({ ...base, mealsPerDay: 7 }).success).toBe(false)
    expect(generateMealPlanSchema.safeParse({ ...base, mealsPerDay: 3.5 }).success).toBe(false)
    expect(generateMealPlanSchema.safeParse({ ...base, snacksPerDay: -1 }).success).toBe(false)
    expect(generateMealPlanSchema.safeParse({ ...base, snacksPerDay: 5 }).success).toBe(false)
    expect(generateMealPlanSchema.safeParse({ ...base, mealsPerDay: 3, snacksPerDay: 2 }).success).toBe(true)
  })

  it("caps mealStructure at 10 slots and rejects unknown meal types", () => {
    const base = { title: "X", duration: "daily", startDate: "2026-12-21" }
    const elevenSlots = Array.from({ length: 11 }, () => "breakfast")
    expect(generateMealPlanSchema.safeParse({ ...base, mealStructure: elevenSlots }).success).toBe(false)
    expect(
      generateMealPlanSchema.safeParse({ ...base, mealStructure: ["breakfast", "brunch"] }).success
    ).toBe(false)
  })

  it("rejects NaN and Infinity meal/snack counts", () => {
    const base = { title: "X", duration: "daily", startDate: "2026-12-21" }
    expect(generateMealPlanSchema.safeParse({ ...base, mealsPerDay: Number.NaN }).success).toBe(false)
    expect(generateMealPlanSchema.safeParse({ ...base, snacksPerDay: Number.POSITIVE_INFINITY }).success).toBe(false)
  })
})

describe("addManualMealSchema (Slice 4B)", () => {
  const validMeal = {
    dayDate: "2026-12-21",
    mealType: "dinner",
    scheduledTime: "2026-12-21T19:00:00Z",
    title: "Greek yogurt bowl",
    servings: 1.5,
    ingredients: [{ name: "greek yogurt", quantity: 200, unit: "gram" }],
  }

  it("accepts a valid manual meal", () => {
    const result = addManualMealSchema.safeParse(validMeal)
    expect(result.success).toBe(true)
  })

  it("bounds servings between 0.5 and 24", () => {
    expect(addManualMealSchema.safeParse({ ...validMeal, servings: 0.25 }).success).toBe(false)
    expect(addManualMealSchema.safeParse({ ...validMeal, servings: 25 }).success).toBe(false)
    expect(addManualMealSchema.safeParse({ ...validMeal, servings: 0.5 }).success).toBe(true)
    expect(addManualMealSchema.safeParse({ ...validMeal, servings: 24 }).success).toBe(true)
  })

  it("rejects NaN servings", () => {
    expect(addManualMealSchema.safeParse({ ...validMeal, servings: Number.NaN }).success).toBe(false)
  })

  it("rejects ingredient quantities that are zero, negative, NaN, or infinite", () => {
    const ingredient = (quantity: number) => [{ name: "rice", quantity, unit: "gram" }]
    expect(addManualMealSchema.safeParse({ ...validMeal, ingredients: ingredient(0) }).success).toBe(false)
    expect(addManualMealSchema.safeParse({ ...validMeal, ingredients: ingredient(-5) }).success).toBe(false)
    expect(addManualMealSchema.safeParse({ ...validMeal, ingredients: ingredient(Number.NaN) }).success).toBe(false)
    expect(
      addManualMealSchema.safeParse({ ...validMeal, ingredients: ingredient(Number.POSITIVE_INFINITY) }).success
    ).toBe(false)
  })

  it("rejects an invalid ingredient unit", () => {
    expect(
      addManualMealSchema.safeParse({
        ...validMeal,
        ingredients: [{ name: "rice", quantity: 100, unit: "cup" }],
      }).success
    ).toBe(false)
  })

  it("requires at least one ingredient and a nonblank name", () => {
    expect(addManualMealSchema.safeParse({ ...validMeal, ingredients: [] }).success).toBe(false)
    expect(
      addManualMealSchema.safeParse({
        ...validMeal,
        ingredients: [{ name: "  ", quantity: 100, unit: "gram" }],
      }).success
    ).toBe(false)
  })

  it("rejects a scheduledTime without a timezone", () => {
    expect(
      addManualMealSchema.safeParse({ ...validMeal, scheduledTime: "2026-12-21T19:00:00" }).success
    ).toBe(false)
  })

  it("rejects an invalid dayDate", () => {
    expect(addManualMealSchema.safeParse({ ...validMeal, dayDate: "2026-02-30" }).success).toBe(false)
  })
})

describe("generateShoppingListSchema (Slice 4B)", () => {
  it("accepts meal_plan and meal source types", () => {
    expect(generateShoppingListSchema.safeParse({ sourceType: "meal_plan", sourceId: "mp-1" }).success).toBe(true)
    expect(generateShoppingListSchema.safeParse({ sourceType: "meal", sourceId: "entry-1" }).success).toBe(true)
  })

  it("accepts an optional title", () => {
    const result = generateShoppingListSchema.safeParse({
      sourceType: "meal_plan",
      sourceId: "mp-1",
      title: "My list",
    })
    expect(result.success).toBe(true)
  })

  it("rejects an invalid source type and a blank source ID", () => {
    expect(generateShoppingListSchema.safeParse({ sourceType: "recipe", sourceId: "mp-1" }).success).toBe(false)
    expect(generateShoppingListSchema.safeParse({ sourceType: "meal", sourceId: "  " }).success).toBe(false)
  })
})

describe("shoppingListItemUpdateSchema (Slice 4B)", () => {
  it("accepts a fully-specified update", () => {
    const result = shoppingListItemUpdateSchema.safeParse({
      itemId: "item-1",
      adjustedQuantity: 2.5,
      isChecked: true,
      isRemoved: false,
    })
    expect(result.success).toBe(true)
  })

  it("accepts partial updates with only one field", () => {
    expect(shoppingListItemUpdateSchema.safeParse({ itemId: "item-1", isChecked: true }).success).toBe(true)
    expect(shoppingListItemUpdateSchema.safeParse({ itemId: "item-1", isRemoved: true }).success).toBe(true)
    expect(shoppingListItemUpdateSchema.safeParse({ itemId: "item-1", adjustedQuantity: 3 }).success).toBe(true)
  })

  it("rejects a blank itemId and non-positive/NaN quantity", () => {
    expect(shoppingListItemUpdateSchema.safeParse({ itemId: "  " }).success).toBe(false)
    expect(shoppingListItemUpdateSchema.safeParse({ itemId: "item-1", adjustedQuantity: 0 }).success).toBe(false)
    expect(shoppingListItemUpdateSchema.safeParse({ itemId: "item-1", adjustedQuantity: -1 }).success).toBe(false)
    expect(shoppingListItemUpdateSchema.safeParse({ itemId: "item-1", adjustedQuantity: Number.NaN }).success).toBe(false)
  })
})

describe("computeScaledMealNutrition (Slice 4B)", () => {
  it("scales by 1.5x and rounds to 2 decimals", () => {
    const scaled = computeScaledMealNutrition(VALID_NUTRITION, 1.5)
    expect(scaled).toEqual({ calories: 600, carbs: 75, protein: 45, fats: 18 })
  })

  it("rounds fractional products to 2 decimals", () => {
    const scaled = computeScaledMealNutrition({ calories: 100, carbs: 33.3333, protein: 10.005, fats: 2 }, 1)
    expect(scaled.carbs).toBe(33.33)
    expect(scaled.protein).toBe(10.01)
  })

  it("falls back to a 1x multiplier for zero, negative, NaN, and Infinity servings", () => {
    expect(computeScaledMealNutrition(VALID_NUTRITION, 0)).toEqual(VALID_NUTRITION)
    expect(computeScaledMealNutrition(VALID_NUTRITION, -2)).toEqual(VALID_NUTRITION)
    expect(computeScaledMealNutrition(VALID_NUTRITION, Number.NaN)).toEqual(VALID_NUTRITION)
    expect(computeScaledMealNutrition(VALID_NUTRITION, Number.POSITIVE_INFINITY)).toEqual(VALID_NUTRITION)
  })
})

describe("shopping category metadata (Slice 4B)", () => {
  it("exposes the canonical 8 categories in exact order", () => {
    expect(SHOPPING_CATEGORY_ORDER).toEqual([
      "produce",
      "dairy",
      "meat-seafood",
      "plant-protein",
      "grains-bakery",
      "pantry-spices",
      "oils-condiments",
      "frozen-other",
    ])
  })

  it("exposes exact labels for every category", () => {
    expect(SHOPPING_CATEGORY_LABELS).toEqual({
      produce: "Produce",
      dairy: "Dairy & Eggs",
      "meat-seafood": "Meat & Seafood",
      "plant-protein": "Plant Protein",
      "grains-bakery": "Grains & Bakery",
      "pantry-spices": "Pantry & Spices",
      "oils-condiments": "Oils & Condiments",
      "frozen-other": "Frozen & Other",
    })
  })
})

describe("JSON parsing helpers (Slice 4B)", () => {
  it("parses daily totals keyed by day date", () => {
    const parsed = parseDailyTotals(
      JSON.stringify({ "2026-12-21": { calories: 1800, carbs: 200, protein: 120, fats: 55 } })
    )
    expect(parsed["2026-12-21"]).toEqual({ calories: 1800, carbs: 200, protein: 120, fats: 55 })
  })

  it("returns an empty object for invalid daily totals", () => {
    expect(parseDailyTotals("not json")).toEqual({})
    expect(parseDailyTotals(null)).toEqual({})
  })

  it("parses and orders pipeline steps", () => {
    const raw = JSON.stringify([
      { stepNumber: 2, stepName: "Validate", modelUsed: "llama", temperature: 0.7, topP: 0.9, promptCacheHitTokens: 5, promptCacheMissTokens: 1, fallbackUsed: false, summary: "ok" },
      { stepNumber: 1, stepName: "Extract", modelUsed: "", temperature: 0, topP: 0, promptCacheHitTokens: 0, promptCacheMissTokens: 0, fallbackUsed: false, summary: "" },
    ])
    const parsed = parsePipelineSteps(raw)
    expect(parsed.map((step) => step.stepNumber)).toEqual([1, 2])
    expect(parsed[0].stepName).toBe("Extract")
  })

  it("parses entry ingredients", () => {
    const parsed = parseMealPlanIngredients(
      JSON.stringify([{ id: "i1", name: "chicken", quantity: 200, unit: "gram" }])
    )
    expect(parsed).toHaveLength(1)
    expect(parsed[0].name).toBe("chicken")
    expect(parsed[0].unit).toBe("gram")
  })

  it("parses per-serving nutrition with a zero fallback", () => {
    expect(parseMealPlanNutrition(JSON.stringify(VALID_NUTRITION))).toEqual(VALID_NUTRITION)
    expect(parseMealPlanNutrition("bad")).toEqual({ calories: 0, carbs: 0, protein: 0, fats: 0 })
  })

  it("parses alternatives including their nutrition", () => {
    const parsed = parseMealPlanAlternatives(
      JSON.stringify([
        {
          recipeId: "r-9",
          title: "Tofu stir-fry",
          cuisine: "asian",
          servings: 2,
          timeMinutes: 20,
          difficultyLevel: "easy",
          summary: "Light",
          dietaryTags: ["vegan"],
          allergens: ["soy"],
          img: "/images/recipes/asian.svg",
          ingredients: [{ name: "tofu", quantity: 150, unit: "gram" }],
          preparation: ["Stir fry"],
          nutrition: { calories: 300, carbs: 25, protein: 20, fats: 10 },
          micronutrients: { iron: 2 },
        },
      ])
    )
    expect(parsed).toHaveLength(1)
    expect(parsed[0].title).toBe("Tofu stir-fry")
    expect(parsed[0].nutrition?.calories).toBe(300)
  })

  it("preserves alternatives whose preparation contains step objects", () => {
    const parsed = parseMealPlanAlternatives(
      JSON.stringify([
        {
          recipeId: "r-10",
          title: "Lentil bowl",
          preparation: [
            { step: "1", description: "Rinse lentils", ingredients: ["lentils"] },
            { step: "2", description: "Simmer until tender", ingredients: ["lentils", "water"] },
          ],
          nutrition: { calories: 320, carbs: 40, protein: 18, fats: 6 },
        },
      ])
    )
    expect(parsed).toHaveLength(1)
    expect(parsed[0].title).toBe("Lentil bowl")
    expect(parsed[0].preparation).toEqual([
      { step: "1", description: "Rinse lentils", ingredients: ["lentils"] },
      { step: "2", description: "Simmer until tender", ingredients: ["lentils", "water"] },
    ])
  })

  it("parses string-array JSON fields (preparation, dietary tags, allergens)", () => {
    expect(parseMealPlanPreparation(JSON.stringify(["Step one", "Step two"]))).toEqual(["Step one", "Step two"])
    expect(parseMealPlanDietaryTags(JSON.stringify(["vegan", "high-protein"]))).toEqual(["vegan", "high-protein"])
    expect(parseMealPlanAllergens(JSON.stringify(["soy"]))).toEqual(["soy"])
    expect(parseMealPlanPreparation("bad")).toEqual([])
    expect(parseMealPlanDietaryTags(null)).toEqual([])
  })
})
