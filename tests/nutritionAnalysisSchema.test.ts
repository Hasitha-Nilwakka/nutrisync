// Vitest unit tests for Slice 5C nutrition analysis Zod v4 schemas, contracts, and helpers.
import { describe, expect, it } from "vitest"
import {
  createNutritionLogSchema,
  dailyNutritionAnalysisSchema,
  getStatusColorClasses,
  nutritionInsightsSchema,
  nutritionRangeAnalysisSchema,
} from "../lib/schemas/nutritionAnalysisSchema"

const validDailyAnalysis = {
  date: "2026-12-19",
  targets: { calories: 2000, protein: 150, carbs: 250, fats: 67 },
  totals: { calories: 1800, protein: 130, carbs: 200, fats: 60 },
  targetPercentages: { calories: 90, protein: 86.67, carbs: 80, fats: 89.55 },
  deficitOrSurplus: -200,
  statusColor: "green",
  micronutrients: { iron_mg: 12, fiber_g: 20 },
  meals: [
    {
      id: "meal-1",
      mealType: "breakfast",
      title: "Oatmeal with berries",
      calories: 400,
      protein: 20,
      carbs: 60,
      fats: 10,
      micronutrients: { fiber_g: 8 },
      percentOfDailyTarget: 20,
      sourceEntryId: null,
      loggedAt: "2026-12-19T08:00:00Z",
    },
  ],
}

const validRangeAnalysis = {
  startDate: "2026-12-13",
  endDate: "2026-12-19",
  targets: { calories: 2000, protein: 150, carbs: 250, fats: 67 },
  daysLogged: 5,
  averages: {
    calories: 1950,
    protein: 140,
    carbs: 230,
    fats: 62,
    deficitOrSurplus: -50,
  },
  overallStatusColor: "green",
  dailyTrend: [
    {
      date: "2026-12-19",
      calories: 1950,
      calorieTarget: 2000,
      deficitOrSurplus: -50,
      statusColor: "green",
      protein: 140,
      carbs: 230,
      fats: 62,
    },
  ],
}

const validInsights = {
  periodDays: 7,
  averageCalories: 1950,
  averageProtein: 140,
  averageCarbs: 230,
  averageFats: 62,
  averageDeficitOrSurplus: -50,
  macroTargetPercentages: { protein: 93.33, carbs: 92, fats: 92.54 },
  overallStatusColor: "green",
  dailyBreakdown: [
    {
      date: "2026-12-19",
      calories: 1950,
      deficitOrSurplus: -50,
      statusColor: "green",
    },
  ],
  micronutrientCoverage: { percentage: 82, deficiencies: ["iron_mg"], excess: [] },
  highlightsSummary: {
    achievements: ["Logged nutrition consistently for 7 days."],
    concerns: ["Average iron intake was below 80% of target."],
    macroBalanceAnalysis: "Balanced intake across protein, carbs, and fats.",
  },
  improvementSuggestions: {
    foodRecommendations: ["Add iron-rich leafy greens."],
    mealTimingAdjustments: ["Space meals evenly across the day."],
    portionSizeModifications: ["Use consistent portion measures."],
    alternativeIngredients: ["Swap refined grains for whole grains."],
    weeklyPlanOptimizations: ["Plan weekly meals around your targets."],
  },
  modelUsed: "deepseek-chat",
  fallbackUsed: false,
  fallbackReason: null,
}

describe("createNutritionLogSchema", () => {
  it("accepts a valid manual meal log", () => {
    const result = createNutritionLogSchema.safeParse({
      logDate: "2026-12-19",
      mealType: "lunch",
      title: "Chicken salad",
      calories: 520,
      protein: 42,
      carbs: 30,
      fats: 22,
    })
    expect(result.success).toBe(true)
  })

  it("accepts a mealPlanEntryId-only log with a valid date", () => {
    const result = createNutritionLogSchema.safeParse({
      logDate: "2026-12-19",
      mealPlanEntryId: "entry-123",
    })
    expect(result.success).toBe(true)
  })

  it("rejects malformed or impossible ISO dates", () => {
    expect(
      createNutritionLogSchema.safeParse({
        logDate: "12/19/2026",
        mealType: "dinner",
        title: "Soup",
        calories: 300,
        protein: 20,
        carbs: 30,
        fats: 10,
      }).success
    ).toBe(false)

    expect(
      createNutritionLogSchema.safeParse({
        logDate: "2026-02-30",
        mealPlanEntryId: "entry-1",
      }).success
    ).toBe(false)
  })

  it("rejects negative macros, invalid mealType, and missing manual fields", () => {
    expect(
      createNutritionLogSchema.safeParse({
        logDate: "2026-12-19",
        mealType: "brunch",
        title: "Late breakfast",
        calories: 300,
        protein: 20,
        carbs: 30,
        fats: 10,
      }).success
    ).toBe(false)

    expect(
      createNutritionLogSchema.safeParse({
        logDate: "2026-12-19",
        mealType: "dinner",
        title: "Pasta",
        calories: 500,
        protein: 20,
        carbs: 80,
        fats: -5,
      }).success
    ).toBe(false)

    expect(
      createNutritionLogSchema.safeParse({
        logDate: "2026-12-19",
        mealType: "dinner",
        title: "",
        calories: 500,
        protein: 20,
        carbs: 80,
        fats: 10,
      }).success
    ).toBe(false)

    expect(
      createNutritionLogSchema.safeParse({
        logDate: "2026-12-19",
        mealType: "dinner",
        title: "Incomplete",
      }).success
    ).toBe(false)
  })
})

describe("dailyNutritionAnalysisSchema", () => {
  it("accepts a valid Go daily analysis response", () => {
    const result = dailyNutritionAnalysisSchema.safeParse(validDailyAnalysis)
    expect(result.success).toBe(true)
  })

  it("rejects unknown status colors and invalid dates", () => {
    expect(
      dailyNutritionAnalysisSchema.safeParse({ ...validDailyAnalysis, statusColor: "purple" }).success
    ).toBe(false)
    expect(
      dailyNutritionAnalysisSchema.safeParse({ ...validDailyAnalysis, date: "not-a-date" }).success
    ).toBe(false)
  })
})

describe("nutritionRangeAnalysisSchema", () => {
  it("accepts a valid range analysis response", () => {
    const result = nutritionRangeAnalysisSchema.safeParse(validRangeAnalysis)
    expect(result.success).toBe(true)
  })

  it("rejects negative daysLogged and invalid trend points", () => {
    expect(
      nutritionRangeAnalysisSchema.safeParse({ ...validRangeAnalysis, daysLogged: -1 }).success
    ).toBe(false)
    expect(
      nutritionRangeAnalysisSchema.safeParse({
        ...validRangeAnalysis,
        dailyTrend: [{ ...validRangeAnalysis.dailyTrend[0], deficitOrSurplus: "low" }],
      }).success
    ).toBe(false)
  })
})

describe("nutritionInsightsSchema", () => {
  it("accepts a valid AI insights response with all 5 suggestion categories", () => {
    const result = nutritionInsightsSchema.safeParse(validInsights)
    expect(result.success).toBe(true)
  })

  it("accepts deterministic fallback responses with null coverage", () => {
    const result = nutritionInsightsSchema.safeParse({
      ...validInsights,
      micronutrientCoverage: null,
      fallbackUsed: true,
      fallbackReason: "AI service unavailable; deterministic fallback used.",
    })
    expect(result.success).toBe(true)
  })

  it("rejects responses missing a required suggestion category", () => {
    const incompleteSuggestions = {
      foodRecommendations: [],
      mealTimingAdjustments: [],
      portionSizeModifications: [],
      alternativeIngredients: [],
    }
    expect(
      nutritionInsightsSchema.safeParse({
        ...validInsights,
        improvementSuggestions: incompleteSuggestions,
      }).success
    ).toBe(false)
  })
})

describe("getStatusColorClasses", () => {
  it("returns distinct color-coded badge classes for green, yellow, and red", () => {
    const green = getStatusColorClasses("green")
    const yellow = getStatusColorClasses("yellow")
    const red = getStatusColorClasses("red")
    expect(green).toContain("emerald")
    expect(yellow).toContain("amber")
    expect(red).toContain("rose")
    expect(new Set([green, yellow, red]).size).toBe(3)
  })
})
