// Zod v4 validation schemas, TypeScript types, canonical shopping-category metadata, and
// presentation-only helpers for Slice 4B Meal Planner & Shopping List UI. These mirror the
// exact Go JSON contracts (read-only reference, already verified):
//   GET    /api/nutrition/meal-plans                       -> MealPlanSummaryResponse[]
//   POST   /api/nutrition/meal-plans/generate              -> MealPlanDetailResponse
//   GET    /api/nutrition/meal-plans/{id}                  -> MealPlanDetailResponse
//   DELETE /api/nutrition/meal-plans/{id}                  -> {message}
//   POST   /api/nutrition/meal-plans/{id}/regenerate       -> MealPlanDetailResponse
//   POST   /api/nutrition/meal-plans/{id}/entries/{entryId}/regenerate -> MealPlanDetailResponse
//   POST   /api/nutrition/meal-plans/{id}/entries/swap     -> MealPlanDetailResponse
//   POST   /api/nutrition/meal-plans/{id}/entries/{entryId}/select-alternative -> MealPlanDetailResponse
//   POST   /api/nutrition/meal-plans/{id}/entries          -> MealPlanDetailResponse
//   GET    /api/nutrition/meal-plans/{id}/versions         -> [{versionNumber, changeReason, createdAt}]
//   POST   /api/nutrition/meal-plans/{id}/versions/{version}/restore -> MealPlanDetailResponse
//   POST   /api/nutrition/shopping-lists/generate          -> ShoppingListResponse
//   GET    /api/nutrition/shopping-lists                   -> ShoppingListResponse[]
//   GET    /api/nutrition/shopping-lists/{id}              -> ShoppingListResponse
//   PATCH  /api/nutrition/shopping-lists/{id}              -> ShoppingListResponse
//   DELETE /api/nutrition/shopping-lists/{id}              -> {message}
//
// Canonical units are gram/milliliter; nutrition values are per-serving kcal/gram floats.
import { z } from "zod"

import {
  RECIPE_INGREDIENT_UNITS,
  RECIPE_MEAL_OPTIONS,
  nutritionValuesSchema,
  recipePreparationStepSchema,
  type NutritionValues,
} from "./nutritionRecipeSchema"
import {
  defaultTimeHHMMForMealSlot,
  isValidIso8601TimestampWithTimezone,
} from "./nutritionPreferencesSchema"

// Re-export the shared nutrition shape so consumers of this module can reference it directly.
export type { NutritionValues } from "./nutritionRecipeSchema"

// ---------------------------------------------------------------------------
// Canonical shopping-list categories (8, exact order & labels per Slice 4B spec)
// ---------------------------------------------------------------------------

export const SHOPPING_CATEGORY_ORDER = [
  "produce",
  "dairy",
  "meat-seafood",
  "plant-protein",
  "grains-bakery",
  "pantry-spices",
  "oils-condiments",
  "frozen-other",
] as const

export type ShoppingCategory = (typeof SHOPPING_CATEGORY_ORDER)[number]

export const SHOPPING_CATEGORY_LABELS: Record<ShoppingCategory, string> = {
  produce: "Produce",
  dairy: "Dairy & Eggs",
  "meat-seafood": "Meat & Seafood",
  "plant-protein": "Plant Protein",
  "grains-bakery": "Grains & Bakery",
  "pantry-spices": "Pantry & Spices",
  "oils-condiments": "Oils & Condiments",
  "frozen-other": "Frozen & Other",
}

// ---------------------------------------------------------------------------
// Shared date/time helpers
// ---------------------------------------------------------------------------

const YYYY_MM_DD_REGEX = /^\d{4}-\d{2}-\d{2}$/

// Strict YYYY-MM-DD calendar-date validation (rejects 2026-02-31, month 13, etc.).
function isValidCalendarDate(value: string): boolean {
  if (!YYYY_MM_DD_REGEX.test(value)) {
    return false
  }
  const [year, month, day] = value.split("-").map(Number)
  if (month < 1 || month > 12 || day < 1) {
    return false
  }
  const daysInMonth = new Date(Date.UTC(year, month, 0)).getUTCDate()
  return day <= daysInMonth
}

export const mealTypeSchema = z.enum(RECIPE_MEAL_OPTIONS, {
  error: "Meal type must be one of breakfast, lunch, dinner, or snack",
})
export type MealType = z.infer<typeof mealTypeSchema>

const isoDateSchema = z
  .string({ error: "Date must be in YYYY-MM-DD format" })
  .regex(YYYY_MM_DD_REGEX, "Date must be in YYYY-MM-DD format")
  .refine(isValidCalendarDate, "Date must be a valid calendar date")

// ---------------------------------------------------------------------------
// Request schemas
// ---------------------------------------------------------------------------

export const generateMealPlanSchema = z.object({
  title: z
    .string({ error: "Meal plan title must be text" })
    .trim()
    .min(1, "Meal plan title must not be blank")
    .max(100, "Meal plan title must be 100 characters or fewer"),
  duration: z.enum(["daily", "weekly"], {
    error: "Duration must be either daily or weekly",
  }),
  startDate: isoDateSchema,
  mealsPerDay: z
    .number({ error: "Meals per day must be a number" })
    .int("Meals per day must be a whole number")
    .min(1, "Meals per day must be at least 1")
    .max(6, "Meals per day must be at most 6")
    .optional(),
  snacksPerDay: z
    .number({ error: "Snacks per day must be a number" })
    .int("Snacks per day must be a whole number")
    .min(0, "Snacks per day cannot be negative")
    .max(4, "Snacks per day must be at most 4")
    .optional(),
  mealStructure: z
    .array(mealTypeSchema)
    .max(10, "Meal structure must have at most 10 slots")
    .optional(),
})
export type GenerateMealPlanInput = z.infer<typeof generateMealPlanSchema>

export const manualMealIngredientSchema = z.object({
  name: z
    .string({ error: "Ingredient name must be text" })
    .trim()
    .min(1, "Ingredient name must not be blank")
    .max(64, "Ingredient name must be 64 characters or fewer"),
  quantity: z
    .number({ error: "Ingredient quantity must be a number" })
    .positive("Ingredient quantity must be greater than 0"),
  unit: z.enum(RECIPE_INGREDIENT_UNITS, {
    error: "Ingredient unit must be gram or milliliter",
  }),
})
export type ManualMealIngredient = z.infer<typeof manualMealIngredientSchema>

export const addManualMealSchema = z.object({
  dayDate: isoDateSchema,
  mealType: mealTypeSchema,
  scheduledTime: z
    .string({ error: "Scheduled time must be an ISO 8601 timestamp" })
    .refine(
      isValidIso8601TimestampWithTimezone,
      "Scheduled time must be a valid ISO 8601 timestamp with timezone (e.g., 2026-01-01T08:00:00Z)"
    ),
  title: z
    .string({ error: "Meal title must be text" })
    .trim()
    .min(1, "Meal title must not be blank")
    .max(100, "Meal title must be 100 characters or fewer"),
  servings: z
    .number({ error: "Servings must be a number" })
    .min(0.5, "Servings must be at least 0.5")
    .max(24, "Servings must be at most 24"),
  ingredients: z
    .array(manualMealIngredientSchema)
    .min(1, "Add at least one ingredient"),
})
export type AddManualMealInput = z.infer<typeof addManualMealSchema>

export const generateShoppingListSchema = z.object({
  sourceType: z.enum(["meal_plan", "meal"], {
    error: "Source type must be either meal_plan or meal",
  }),
  sourceId: z
    .string({ error: "Source ID must be text" })
    .trim()
    .min(1, "Source ID must not be blank"),
  title: z
    .string({ error: "Shopping list title must be text" })
    .trim()
    .max(100, "Shopping list title must be 100 characters or fewer")
    .optional(),
})
export type GenerateShoppingListInput = z.infer<typeof generateShoppingListSchema>

export const shoppingListItemUpdateSchema = z.object({
  itemId: z
    .string({ error: "Item ID must be text" })
    .trim()
    .min(1, "Item ID must not be blank"),
  adjustedQuantity: z
    .number({ error: "Adjusted quantity must be a number" })
    .positive("Adjusted quantity must be greater than 0")
    .optional(),
  isChecked: z.boolean().optional(),
  isRemoved: z.boolean().optional(),
})
export type ShoppingListItemUpdate = z.infer<typeof shoppingListItemUpdateSchema>

export const shoppingListPatchSchema = z.object({
  title: z
    .string({ error: "Shopping list title must be text" })
    .trim()
    .max(100, "Shopping list title must be 100 characters or fewer")
    .optional(),
  updates: z.array(shoppingListItemUpdateSchema).min(1, "Provide at least one item update"),
})
export type ShoppingListPatch = z.infer<typeof shoppingListPatchSchema>

// ---------------------------------------------------------------------------
// Response schemas (lenient defaults so real payloads parse safely)
// ---------------------------------------------------------------------------

export const mealPlanIngredientSchema = z.object({
  id: z.string().nullable().optional(),
  name: z.string(),
  quantity: z.number(),
  unit: z.string().nullable().optional().default("gram"),
})
export type MealPlanIngredient = z.infer<typeof mealPlanIngredientSchema>

export const mealPlanAlternativeSchema = z.object({
  recipeId: z.string().nullable().optional(),
  title: z.string(),
  cuisine: z.string().nullable().optional().default(""),
  servings: z.number().nullable().optional(),
  timeMinutes: z.number().int().nullable().optional(),
  difficultyLevel: z.string().nullable().optional().default(""),
  summary: z.string().nullable().optional().default(""),
  dietaryTags: z.array(z.string()).nullable().optional().default([]),
  allergens: z.array(z.string()).nullable().optional().default([]),
  img: z.string().nullable().optional().default(""),
  ingredients: z.array(mealPlanIngredientSchema).nullable().optional().default([]),
  preparation: z
    .array(z.union([z.string(), recipePreparationStepSchema]))
    .nullable()
    .optional()
    .default([]),
  nutrition: nutritionValuesSchema.nullable().optional(),
  micronutrients: z.record(z.string(), z.number()).nullable().optional().default({}),
})
export type MealPlanAlternative = z.infer<typeof mealPlanAlternativeSchema>

export const mealPlanPipelineStepSchema = z.object({
  stepNumber: z.number().int(),
  stepName: z.string(),
  modelUsed: z.string().nullable().optional().default(""),
  temperature: z.number().nullable().optional(),
  topP: z.number().nullable().optional(),
  promptCacheHitTokens: z.number().int().nullable().optional(),
  promptCacheMissTokens: z.number().int().nullable().optional(),
  fallbackUsed: z.boolean().nullable().optional().default(false),
  summary: z.string().nullable().optional().default(""),
})
export type MealPlanPipelineStep = z.infer<typeof mealPlanPipelineStepSchema>

export const mealPlanEntrySchema = z.object({
  id: z.string(),
  mealPlanId: z.string().nullable().optional(),
  version: z.number().int().nullable().optional(),
  dayDate: z.string(),
  slotIndex: z.number().int().nullable().optional(),
  mealType: z.string(),
  scheduledTime: z.string().nullable().optional(),
  recipeId: z.string().nullable().optional(),
  title: z.string(),
  cuisine: z.string().nullable().optional().default(""),
  servings: z.number().nullable().optional(),
  timeMinutes: z.number().int().nullable().optional(),
  difficultyLevel: z.string().nullable().optional().default(""),
  summary: z.string().nullable().optional().default(""),
  dietaryTagsJson: z.string().nullable().optional().default(""),
  allergensJson: z.string().nullable().optional().default(""),
  imagePath: z.string().nullable().optional().default(""),
  ingredientsJson: z.string().nullable().optional().default(""),
  preparationJson: z.string().nullable().optional().default(""),
  nutritionJson: z.string().nullable().optional().default(""),
  micronutrientsJson: z.string().nullable().optional().default(""),
  isManual: z.boolean().nullable().optional().default(false),
  alternativesJson: z.string().nullable().optional().default(""),
  createdAt: z.string().nullable().optional().default(""),
  updatedAt: z.string().nullable().optional().default(""),
})
export type MealPlanEntry = z.infer<typeof mealPlanEntrySchema>

const mealPlanBaseSchema = z.object({
  id: z.string(),
  userId: z.string().nullable().optional(),
  title: z.string(),
  duration: z.string(),
  startDate: z.string(),
  endDate: z.string().nullable().optional().default(""),
  currentVersion: z.number().int().nullable().optional(),
  status: z.string().nullable().optional().default(""),
  preferencesSnapshotJson: z.string().nullable().optional().default(""),
  dailyTotalsJson: z.string().nullable().optional().default(""),
  strategySummary: z.string().nullable().optional().default(""),
  pipelineStepsJson: z.string().nullable().optional().default(""),
  fallbackUsed: z.boolean().nullable().optional().default(false),
  createdAt: z.string().nullable().optional().default(""),
  updatedAt: z.string().nullable().optional().default(""),
})

export const mealPlanSummarySchema = mealPlanBaseSchema
export type MealPlanSummary = z.infer<typeof mealPlanSummarySchema>

export const mealPlanDetailSchema = mealPlanBaseSchema.extend({
  entries: z.array(mealPlanEntrySchema).nullable().optional().default([]),
})
export type MealPlanDetail = z.infer<typeof mealPlanDetailSchema>

export const mealPlanVersionSchema = z.object({
  versionNumber: z.number().int(),
  changeReason: z.string().nullable().optional().default(""),
  createdAt: z.string().nullable().optional().default(""),
})
export type MealPlanVersion = z.infer<typeof mealPlanVersionSchema>

export const shoppingListItemSchema = z.object({
  id: z.string(),
  ingredientId: z.string().nullable().optional(),
  name: z.string(),
  quantity: z.number().nullable().optional(),
  adjustedQuantity: z.number().nullable().optional(),
  unit: z.string().nullable().optional().default("gram"),
  category: z.string().nullable().optional().default("pantry-spices"),
  isRemoved: z.boolean().nullable().optional().default(false),
  isChecked: z.boolean().nullable().optional().default(false),
})
export type ShoppingListItem = z.infer<typeof shoppingListItemSchema>

export const shoppingListSchema = z.object({
  id: z.string(),
  title: z.string().nullable().optional().default(""),
  sourceType: z.string().nullable().optional().default(""),
  sourceId: z.string().nullable().optional(),
  items: z.array(shoppingListItemSchema).nullable().optional().default([]),
  categoryCounts: z.record(z.string(), z.number()).nullable().optional().default({}),
  createdAt: z.string().nullable().optional().default(""),
  updatedAt: z.string().nullable().optional().default(""),
})
export type ShoppingList = z.infer<typeof shoppingListSchema>

// ---------------------------------------------------------------------------
// Presentation-only helpers (never mutate canonical API values)
// ---------------------------------------------------------------------------

// Scales a per-1-serving nutrition payload by a scheduled portion count, rounding each
// macro to at most 2 decimals. Falls back to a 1x multiplier for non-positive/NaN servings.
export function computeScaledMealNutrition(
  nutrition: NutritionValues,
  servings: number
): NutritionValues {
  const multiplier = Number.isFinite(servings) && servings > 0 ? servings : 1
  const roundToTwo = (value: number) => Math.round(value * 100) / 100
  return {
    calories: roundToTwo(nutrition.calories * multiplier),
    carbs: roundToTwo(nutrition.carbs * multiplier),
    protein: roundToTwo(nutrition.protein * multiplier),
    fats: roundToTwo(nutrition.fats * multiplier),
  }
}

// Returns a sensible fallback ISO 8601 timestamp for a meal type on a given day (used when a
// manual meal has no explicit time yet). Uses "Z" so the value always carries a timezone.
export function defaultScheduledTimeForMealType(mealType: string, dayDate: string): string {
  const hhmm = defaultTimeHHMMForMealSlot(mealType)
  const safeDate = YYYY_MM_DD_REGEX.test(dayDate) ? dayDate : "2026-01-01"
  return `${safeDate}T${hhmm}:00Z`
}

function parseJsonString<T>(raw: string | null | undefined, fallback: T): T {
  if (typeof raw !== "string" || raw.trim().length === 0) {
    return fallback
  }
  try {
    return JSON.parse(raw) as T
  } catch {
    return fallback
  }
}

function parseStringArray(raw: string | null | undefined): string[] {
  const parsed = parseJsonString<unknown>(raw, [])
  if (!Array.isArray(parsed)) {
    return []
  }
  return parsed.filter((item): item is string => typeof item === "string")
}

// Parses MealPlanEntry.ingredientsJson into a typed ingredient list.
export function parseMealPlanIngredients(
  raw: string | null | undefined
): MealPlanIngredient[] {
  const parsed = parseJsonString<unknown>(raw, [])
  if (!Array.isArray(parsed)) {
    return []
  }
  return parsed
    .map((item) => {
      const result = mealPlanIngredientSchema.safeParse(item)
      return result.success ? result.data : null
    })
    .filter((item): item is MealPlanIngredient => item !== null)
}

// Parses MealPlanEntry.nutritionJson (per-serving) into canonical NutritionValues.
export function parseMealPlanNutrition(raw: string | null | undefined): NutritionValues {
  const fallback: NutritionValues = { calories: 0, carbs: 0, protein: 0, fats: 0 }
  const parsed = parseJsonString<unknown>(raw, fallback)
  const result = nutritionValuesSchema.safeParse(parsed)
  return result.success ? result.data : fallback
}

// Parses MealPlanEntry.alternativesJson into typed alternatives.
export function parseMealPlanAlternatives(
  raw: string | null | undefined
): MealPlanAlternative[] {
  const parsed = parseJsonString<unknown>(raw, [])
  if (!Array.isArray(parsed)) {
    return []
  }
  return parsed
    .map((item) => {
      const result = mealPlanAlternativeSchema.safeParse(item)
      return result.success ? result.data : null
    })
    .filter((item): item is MealPlanAlternative => item !== null)
}

export function parseMealPlanPreparation(raw: string | null | undefined): string[] {
  return parseStringArray(raw)
}

export function parseMealPlanDietaryTags(raw: string | null | undefined): string[] {
  return parseStringArray(raw)
}

export function parseMealPlanAllergens(raw: string | null | undefined): string[] {
  return parseStringArray(raw)
}

// Parses MealPlanDetail.dailyTotalsJson ({dayDate: {calories,carbs,protein,fats}}).
export function parseDailyTotals(raw: string | null | undefined): Record<string, NutritionValues> {
  const parsed = parseJsonString<unknown>(raw, {})
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    return {}
  }
  const result: Record<string, NutritionValues> = {}
  for (const [key, value] of Object.entries(parsed)) {
    const parsedValue = nutritionValuesSchema.safeParse(value)
    if (parsedValue.success) {
      result[key] = parsedValue.data
    }
  }
  return result
}

// Parses MealPlanDetail.pipelineStepsJson into the ordered 5-step trace.
export function parsePipelineSteps(raw: string | null | undefined): MealPlanPipelineStep[] {
  const parsed = parseJsonString<unknown>(raw, [])
  if (!Array.isArray(parsed)) {
    return []
  }
  return parsed
    .map((item) => {
      const result = mealPlanPipelineStepSchema.safeParse(item)
      return result.success ? result.data : null
    })
    .filter((item): item is MealPlanPipelineStep => item !== null)
    .sort((left, right) => left.stepNumber - right.stepNumber)
}
