import { describe, expect, it } from "vitest"
import {
  NUTRITION_ALLERGY_OPTIONS,
  NUTRITION_DIETARY_PREFERENCE_OPTIONS,
  buildDefaultMealStructure,
  buildIso8601MealTimeFromHHMM,
  calculateMacroCalorieSummary,
  extractTimeHHMMFromIso8601,
  isValidIanaTimezone,
  isValidIso8601TimestampWithTimezone,
  nutritionPreferencesInputSchema,
  nutritionPreferencesResponseSchema,
  nutritionSuggestedDefaultsResponseSchema,
  type NutritionPreferencesInput,
} from "../lib/schemas/nutritionPreferencesSchema"

const baseValidPreferences: NutritionPreferencesInput = {
  timezone: "Europe/Helsinki",
  dietaryPreferences: ["vegetarian", "gluten-free"],
  allergies: ["peanuts"],
  dislikedIngredients: ["mushrooms", "cilantro"],
  cuisinePreferences: ["Italian", "Mediterranean"],
  calorieTarget: 2000,
  macronutrientTargets: {
    protein: 110,
    carbs: 225,
    fats: 67,
  },
  mealsPerDay: 3,
  snacksPerDay: 1,
  mealStructure: ["breakfast", "lunch", "snack", "dinner"],
  preferredMealTimes: {
    breakfast: "2026-01-01T08:00:00Z",
    lunch: "2026-01-01T12:30:00+02:00",
    snack: "2026-01-01T16:00:00+02:00",
    dinner: "2026-01-01T19:00:00-05:00",
  },
}

describe("nutritionPreferencesSchema & helpers (Slice 1A)", () => {
  it("exports all 16 canonical dietary preferences and all 12 canonical allergies", () => {
    expect(NUTRITION_DIETARY_PREFERENCE_OPTIONS).toEqual([
      "omnivore",
      "vegetarian",
      "vegan",
      "pescatarian",
      "flexitarian",
      "keto",
      "paleo",
      "mediterranean",
      "low-carb",
      "low-fat",
      "high-protein",
      "gluten-free",
      "dairy-free",
      "halal",
      "kosher",
      "whole30",
    ])
    expect(NUTRITION_DIETARY_PREFERENCE_OPTIONS).toHaveLength(16)

    expect(NUTRITION_ALLERGY_OPTIONS).toEqual([
      "peanuts",
      "tree-nuts",
      "milk-dairy",
      "eggs",
      "wheat-gluten",
      "soy",
      "fish",
      "shellfish",
      "sesame",
      "mustard",
      "sulfites",
      "celery",
    ])
    expect(NUTRITION_ALLERGY_OPTIONS).toHaveLength(12)
  })

  it("accepts a valid payload containing all 16 dietary preferences, all 12 allergies, IANA timezone, and Z/+offset ISO 8601 meal times", () => {
    const fullTaxonomyPayload: NutritionPreferencesInput = {
      ...baseValidPreferences,
      timezone: "America/New_York",
      dietaryPreferences: [...NUTRITION_DIETARY_PREFERENCE_OPTIONS],
      allergies: [...NUTRITION_ALLERGY_OPTIONS],
    }

    const result = nutritionPreferencesInputSchema.safeParse(fullTaxonomyPayload)
    expect(result.success).toBe(true)
  })

  it("accepts exact inclusive lower and upper numeric boundaries for calories, macros, meals, and snacks", () => {
    const lowerBoundary = nutritionPreferencesInputSchema.safeParse({
      ...baseValidPreferences,
      timezone: "UTC",
      dietaryPreferences: [],
      allergies: [],
      calorieTarget: 1000,
      macronutrientTargets: { protein: 20, carbs: 0, fats: 15 },
      mealsPerDay: 1,
      snacksPerDay: 0,
      mealStructure: ["dinner"],
      preferredMealTimes: { dinner: "2026-01-01T19:00:00Z" },
    })
    expect(lowerBoundary.success).toBe(true)

    const upperBoundary = nutritionPreferencesInputSchema.safeParse({
      ...baseValidPreferences,
      calorieTarget: 6000,
      macronutrientTargets: { protein: 400, carbs: 800, fats: 300 },
      mealsPerDay: 6,
      snacksPerDay: 4,
    })
    expect(upperBoundary.success).toBe(true)
  })

  it("rejects out-of-range or non-integer calorieTarget (<1000, >6000, float, NaN)", () => {
    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        calorieTarget: 999,
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        calorieTarget: 6001,
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        calorieTarget: 2150.5,
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        calorieTarget: Number.NaN,
      }).success
    ).toBe(false)
  })

  it("rejects out-of-range macronutrientTargets for protein (20..400), carbs (0..800), and fats (15..300)", () => {
    const invalidMacros = [
      { protein: 19, carbs: 200, fats: 60 },
      { protein: 401, carbs: 200, fats: 60 },
      { protein: 120, carbs: -1, fats: 60 },
      { protein: 120, carbs: 801, fats: 60 },
      { protein: 120, carbs: 200, fats: 14 },
      { protein: 120, carbs: 200, fats: 301 },
    ]

    for (const macronutrientTargets of invalidMacros) {
      const result = nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        macronutrientTargets,
      })
      expect(result.success).toBe(false)
    }
  })

  it("rejects invalid mealsPerDay (outside 1..6) and snacksPerDay (outside 0..4) or empty/oversized mealStructure", () => {
    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        mealsPerDay: 0,
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        mealsPerDay: 7,
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        snacksPerDay: -1,
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        snacksPerDay: 5,
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        mealStructure: [],
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        mealStructure: Array.from({ length: 11 }, (_, idx) => `slot-${idx + 1}`),
      }).success
    ).toBe(false)
  })

  it("accepts canonical and custom dietary preference and allergy tags and rejects invalid strings", () => {
    const withCustom = nutritionPreferencesInputSchema.safeParse({
      ...baseValidPreferences,
      dietaryPreferences: ["vegetarian", "low-fodmap", "Raw Vegan"],
      allergies: ["peanuts", "tomato", "  kiwi  "],
    })
    expect(withCustom.success).toBe(true)
    if (withCustom.success) {
      expect(withCustom.data.dietaryPreferences).toEqual(["vegetarian", "low-fodmap", "Raw Vegan"])
      expect(withCustom.data.allergies).toEqual(["peanuts", "tomato", "kiwi"])
    }

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        dietaryPreferences: ["vegetarian", "bad<script>!"],
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        allergies: ["peanuts", "bad<script>!"],
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        dietaryPreferences: ["-leading-hyphen"],
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        dietaryPreferences: ["a".repeat(65)],
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        dietaryPreferences: Array.from({ length: 31 }, (_, idx) => `custom-${idx}`),
        allergies: Array.from({ length: 31 }, (_, idx) => `allergy-${idx}`),
      }).success
    ).toBe(false)
  })

  it("rejects blank ingredient/cuisine entries", () => {
    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        dislikedIngredients: ["   "],
      }).success
    ).toBe(false)

    expect(
      nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        cuisinePreferences: [""],
      }).success
    ).toBe(false)
  })

  it("validates IANA timezones accurately and rejects invalid or raw numeric offset timezones", () => {
    expect(isValidIanaTimezone("UTC")).toBe(true)
    expect(isValidIanaTimezone("Europe/Helsinki")).toBe(true)
    expect(isValidIanaTimezone("Asia/Tokyo")).toBe(true)

    expect(isValidIanaTimezone("")).toBe(false)
    expect(isValidIanaTimezone("   ")).toBe(false)
    expect(isValidIanaTimezone("Mars/Olympus_Mons")).toBe(false)
    expect(isValidIanaTimezone("+02:00")).toBe(false)
    expect(isValidIanaTimezone(" Europe/Helsinki ")).toBe(false)

    const badTimezonePayload = nutritionPreferencesInputSchema.safeParse({
      ...baseValidPreferences,
      timezone: "Invalid/Timezone",
    })
    expect(badTimezonePayload.success).toBe(false)
  })

  it("rejects non-ISO-8601 or timezone-less preferredMealTimes timestamps", () => {
    expect(isValidIso8601TimestampWithTimezone("2026-01-01T08:00:00Z")).toBe(true)
    expect(isValidIso8601TimestampWithTimezone("2026-01-01T12:30:00+02:00")).toBe(true)
    expect(isValidIso8601TimestampWithTimezone("2026-06-15T18:45:30.500-04:00")).toBe(true)

    const invalidTimestamps = [
      "08:00",
      "2026-01-01 08:00:00Z",
      "2026-01-01T08:00:00",
      "2026-02-30T08:00:00Z",
      "2026-13-01T08:00:00Z",
      "2026-01-01T24:00:00Z",
      "not-a-timestamp",
    ]

    for (const invalidTimestamp of invalidTimestamps) {
      expect(isValidIso8601TimestampWithTimezone(invalidTimestamp)).toBe(false)
      const parsed = nutritionPreferencesInputSchema.safeParse({
        ...baseValidPreferences,
        preferredMealTimes: {
          breakfast: invalidTimestamp,
        },
      })
      expect(parsed.success).toBe(false)
    }
  })

  it("converts HH:MM times cleanly to/from valid ISO 8601 timestamps and computes macro calorie summaries", () => {
    const helsinkiBreakfast = buildIso8601MealTimeFromHHMM("08:15", "Europe/Helsinki", "2026-01-01")
    expect(helsinkiBreakfast).toBe("2026-01-01T08:15:00+02:00")
    expect(isValidIso8601TimestampWithTimezone(helsinkiBreakfast)).toBe(true)
    expect(extractTimeHHMMFromIso8601(helsinkiBreakfast)).toBe("08:15")

    const utcDinner = buildIso8601MealTimeFromHHMM("19:30", "UTC", "2026-01-01")
    expect(utcDinner).toBe("2026-01-01T19:30:00Z")
    expect(extractTimeHHMMFromIso8601(utcDinner)).toBe("19:30")

    expect(buildDefaultMealStructure(3, 1)).toEqual(["breakfast", "lunch", "snack", "dinner"])

    const macroSummary = calculateMacroCalorieSummary(
      { protein: 125, carbs: 225, fats: 67 },
      2000
    )
    expect(macroSummary.proteinCalories).toBe(500)
    expect(macroSummary.carbsCalories).toBe(900)
    expect(macroSummary.fatsCalories).toBe(603)
    expect(macroSummary.totalMacroCalories).toBe(2003)
    expect(macroSummary.calorieDelta).toBe(3)
    expect(macroSummary.proteinPct + macroSummary.carbsPct + macroSummary.fatsPct).toBe(100)
  })

  it("narrows GET /api/nutrition/preferences and POST /api/nutrition/preferences/suggest-defaults payloads cleanly", () => {
    const getResponse = nutritionPreferencesResponseSchema.safeParse({
      needsConfirmation: true,
      confirmedFromProfileAt: null,
      timezone: "Europe/Helsinki",
      dietaryPreferences: ["vegetarian", "gluten-free"],
      allergies: ["peanuts"],
      dislikedIngredients: ["mushrooms"],
      cuisinePreferences: ["Italian", "Mediterranean"],
      calorieTarget: 2000,
      macronutrientTargets: { protein: 110, carbs: 225, fats: 67 },
      mealsPerDay: 3,
      snacksPerDay: 1,
      mealStructure: ["breakfast", "lunch", "snack", "dinner"],
      preferredMealTimes: {
        breakfast: "2026-01-01T08:00:00Z",
        lunch: "2026-01-01T12:30:00Z",
        snack: "2026-01-01T16:00:00Z",
        dinner: "2026-01-01T19:00:00Z",
      },
      profileSummary: {
        bmi: 22.5,
        primaryGoal: "maintain_weight",
        activityLevel: "moderately_active",
        allowAiProcessing: true,
      },
      updatedAt: null,
    })
    expect(getResponse.success).toBe(true)

    const suggestDefaultsResponse = nutritionSuggestedDefaultsResponseSchema.safeParse({
      calorieTarget: 2150,
      macronutrientTargets: { protein: 135, carbs: 240, fats: 72 },
      mealsPerDay: 3,
      snacksPerDay: 1,
      mealStructure: ["breakfast", "lunch", "snack", "dinner"],
      preferredMealTimes: {
        breakfast: "2026-01-01T08:00:00+02:00",
        lunch: "2026-01-01T12:30:00+02:00",
        snack: "2026-01-01T16:00:00+02:00",
        dinner: "2026-01-01T19:00:00+02:00",
      },
      cuisinePreferences: ["Mediterranean", "Nordic", "Italian"],
      rationale: "Calculated using Mifflin-St Jeor for your activity level and primary goal.",
      fallbackUsed: false,
    })
    expect(suggestDefaultsResponse.success).toBe(true)
  })
})
