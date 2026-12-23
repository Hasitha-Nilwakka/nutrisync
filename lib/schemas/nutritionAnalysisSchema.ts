// Zod v4 validation schemas, TypeScript contracts, and presentation helpers for Slice 5C
// Nutrition Analysis UI. Mirrors Slice 5B Go handlers (nutrition_analysis_handler.go) and
// python response contracts (services/py-ai/schemas/nutrition_schemas.py).
import { z } from "zod"

export const NUTRITION_MEAL_TYPE_OPTIONS = ["breakfast", "lunch", "dinner", "snack"] as const
export type NutritionMealType = (typeof NUTRITION_MEAL_TYPE_OPTIONS)[number]

export const NUTRITION_MEAL_TYPE_LABELS: Record<NutritionMealType, string> = {
  breakfast: "Breakfast",
  lunch: "Lunch",
  dinner: "Dinner",
  snack: "Snack",
}

export const NUTRITION_STATUS_COLOR_OPTIONS = ["green", "yellow", "red"] as const
export type NutritionStatusColor = (typeof NUTRITION_STATUS_COLOR_OPTIONS)[number]

// Validates a real ISO 8601 calendar date in strict YYYY-MM-DD form.
export const isoNutritionDateSchema = z
  .string()
  .trim()
  .regex(/^\d{4}-\d{2}-\d{2}$/, "Date must use ISO 8601 YYYY-MM-DD format")
  .refine((value) => {
    const parsed = new Date(`${value}T00:00:00.000Z`)
    return !Number.isNaN(parsed.getTime()) && parsed.toISOString().slice(0, 10) === value
  }, "Date must be a valid calendar date")

export const nutritionTargetsSchema = z.object({
  calories: z.number(),
  protein: z.number(),
  carbs: z.number(),
  fats: z.number(),
})
export type NutritionTargets = z.infer<typeof nutritionTargetsSchema>

export const nutritionTotalsSchema = z.object({
  calories: z.number(),
  protein: z.number(),
  carbs: z.number(),
  fats: z.number(),
})
export type NutritionTotals = z.infer<typeof nutritionTotalsSchema>

const nonNegativeNutrientSchema = z
  .number({ error: "Enter a valid number" })
  .min(0, "Value must be zero or greater")

// Accepts either a manual meal log (mealType/title/calories/protein/carbs/fats) or a
// mealPlanEntryId sourced from a user-owned MealPlanEntry (POST /api/nutrition/logs).
export const createNutritionLogSchema = z
  .object({
    logDate: isoNutritionDateSchema,
    mealType: z.enum(NUTRITION_MEAL_TYPE_OPTIONS, { error: "Select a valid meal type" }).optional(),
    title: z.string().trim().max(200, "Title must be at most 200 characters").optional(),
    calories: nonNegativeNutrientSchema.optional(),
    protein: nonNegativeNutrientSchema.optional(),
    carbs: nonNegativeNutrientSchema.optional(),
    fats: nonNegativeNutrientSchema.optional(),
    micronutrients: z.record(z.string(), nonNegativeNutrientSchema).optional(),
    mealPlanEntryId: z.string().trim().max(128).optional(),
  })
  .superRefine((data, ctx) => {
    const hasMealPlanEntryId = Boolean(data.mealPlanEntryId && data.mealPlanEntryId.length > 0)
    if (hasMealPlanEntryId) {
      return
    }

    if (!data.mealType) {
      ctx.addIssue({
        code: "custom",
        message: "Select a meal type",
        path: ["mealType"],
      })
    }
    if (!data.title || data.title.length === 0) {
      ctx.addIssue({
        code: "custom",
        message: "Title is required",
        path: ["title"],
      })
    }

    const requiredNumbers: Array<["calories" | "protein" | "carbs" | "fats", string]> = [
      ["calories", "Calories"],
      ["protein", "Protein"],
      ["carbs", "Carbs"],
      ["fats", "Fats"],
    ]
    for (const [fieldName, label] of requiredNumbers) {
      if (data[fieldName] === undefined) {
        ctx.addIssue({
          code: "custom",
          message: `${label} is required`,
          path: [fieldName],
        })
      }
    }
  })
export type CreateNutritionLogFormValues = z.infer<typeof createNutritionLogSchema>

export const dailyNutritionMealSchema = z.object({
  id: z.string(),
  mealType: z.string(),
  title: z.string(),
  calories: z.number(),
  protein: z.number(),
  carbs: z.number(),
  fats: z.number(),
  micronutrients: z.record(z.string(), z.number()),
  percentOfDailyTarget: z.number(),
  sourceEntryId: z.string().nullable().optional(),
  loggedAt: z.string(),
})
export type DailyNutritionMeal = z.infer<typeof dailyNutritionMealSchema>

export const dailyNutritionAnalysisSchema = z.object({
  date: isoNutritionDateSchema,
  targets: nutritionTargetsSchema,
  totals: nutritionTotalsSchema,
  targetPercentages: nutritionTotalsSchema,
  deficitOrSurplus: z.number(),
  statusColor: z.enum(NUTRITION_STATUS_COLOR_OPTIONS),
  micronutrients: z.record(z.string(), z.number()),
  meals: z.array(dailyNutritionMealSchema),
  minLogDate: z.string().optional(),
  maxLogDate: z.string().optional(),
})
export type DailyNutritionAnalysis = z.infer<typeof dailyNutritionAnalysisSchema>

export const nutritionDailyTrendPointSchema = z.object({
  date: isoNutritionDateSchema,
  calories: z.number(),
  calorieTarget: z.number(),
  deficitOrSurplus: z.number(),
  statusColor: z.enum(NUTRITION_STATUS_COLOR_OPTIONS),
  protein: z.number(),
  carbs: z.number(),
  fats: z.number(),
})
export type NutritionDailyTrendPoint = z.infer<typeof nutritionDailyTrendPointSchema>

export const nutritionRangeAnalysisSchema = z.object({
  startDate: isoNutritionDateSchema,
  endDate: isoNutritionDateSchema,
  targets: nutritionTargetsSchema,
  daysLogged: z.number().int().min(0),
  averages: z.object({
    calories: z.number(),
    protein: z.number(),
    carbs: z.number(),
    fats: z.number(),
    deficitOrSurplus: z.number(),
  }),
  overallStatusColor: z.enum(NUTRITION_STATUS_COLOR_OPTIONS),
  dailyTrend: z.array(nutritionDailyTrendPointSchema),
})
export type NutritionRangeAnalysis = z.infer<typeof nutritionRangeAnalysisSchema>

export const nutritionInsightsSchema = z.object({
  periodDays: z.number().int().min(1),
  averageCalories: z.number(),
  averageProtein: z.number(),
  averageCarbs: z.number(),
  averageFats: z.number(),
  averageDeficitOrSurplus: z.number(),
  macroTargetPercentages: z.record(z.string(), z.number()),
  overallStatusColor: z.enum(NUTRITION_STATUS_COLOR_OPTIONS),
  dailyBreakdown: z.array(
    z.object({
      date: isoNutritionDateSchema,
      calories: z.number(),
      deficitOrSurplus: z.number(),
      statusColor: z.enum(NUTRITION_STATUS_COLOR_OPTIONS),
    })
  ),
  micronutrientCoverage: z
    .object({
      percentage: z.number(),
      deficiencies: z.array(z.string()),
      excess: z.array(z.string()),
    })
    .nullable()
    .optional(),
  highlightsSummary: z.object({
    achievements: z.array(z.string()),
    concerns: z.array(z.string()),
    macroBalanceAnalysis: z.string(),
  }),
  improvementSuggestions: z.object({
    foodRecommendations: z.array(z.string()),
    mealTimingAdjustments: z.array(z.string()),
    portionSizeModifications: z.array(z.string()),
    alternativeIngredients: z.array(z.string()),
    weeklyPlanOptimizations: z.array(z.string()),
  }),
  modelUsed: z.string(),
  fallbackUsed: z.boolean(),
  fallbackReason: z.string().nullable().optional(),
})
export type NutritionInsights = z.infer<typeof nutritionInsightsSchema>

// Returns color-coded Tailwind badge classes for green/yellow/red nutrition status values.
export function getStatusColorClasses(statusColor: NutritionStatusColor): string {
  if (statusColor === "green") {
    return "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300"
  }
  if (statusColor === "yellow") {
    return "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300"
  }
  return "border-rose-500/30 bg-rose-500/10 text-rose-700 dark:text-rose-300"
}
