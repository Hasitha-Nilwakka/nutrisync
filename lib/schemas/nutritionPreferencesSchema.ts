// Zod v4 validation schemas, canonical taxonomies, TypeScript types, and ISO 8601 / IANA timezone helpers
// for Slice 1A Nutrition Preferences (GET/PUT /api/nutrition/preferences & POST /api/nutrition/preferences/suggest-defaults).
import { z } from "zod"

export const NUTRITION_DIETARY_PREFERENCE_OPTIONS = [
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
] as const

export type NutritionDietaryPreference = (typeof NUTRITION_DIETARY_PREFERENCE_OPTIONS)[number]

export const NUTRITION_DIETARY_PREFERENCE_LABELS: Record<NutritionDietaryPreference, string> = {
  omnivore: "Omnivore",
  vegetarian: "Vegetarian",
  vegan: "Vegan",
  pescatarian: "Pescatarian",
  flexitarian: "Flexitarian",
  keto: "Keto",
  paleo: "Paleo",
  mediterranean: "Mediterranean",
  "low-carb": "Low-Carb",
  "low-fat": "Low-Fat",
  "high-protein": "High-Protein",
  "gluten-free": "Gluten-Free",
  "dairy-free": "Dairy-Free",
  halal: "Halal",
  kosher: "Kosher",
  whole30: "Whole30",
}

export const NUTRITION_ALLERGY_OPTIONS = [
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
] as const

export type NutritionAllergy = (typeof NUTRITION_ALLERGY_OPTIONS)[number]

// Custom dietary preference and allergy tags: 1-64 chars, alphanumeric start,
// followed by letters, numbers, spaces, or hyphens (trimmed before validation).
export const NUTRITION_CUSTOM_TAG_REGEX = /^[a-zA-Z0-9][a-zA-Z0-9 -]{0,63}$/
export const MAX_NUTRITION_TAG_COUNT = 30

export const nutritionCustomTagSchema = z
  .string({ error: "Tag must be text" })
  .trim()
  .min(1, "Tag cannot be empty")
  .regex(
    NUTRITION_CUSTOM_TAG_REGEX,
    "Use 1-64 letters, numbers, spaces, or hyphens, starting with a letter or number"
  )

const nutritionDietaryPreferenceTagSchema = z
  .string({ error: "Dietary preference must be text" })
  .trim()
  .regex(
    NUTRITION_CUSTOM_TAG_REGEX,
    "Dietary preference must be a canonical option or 1-64 letters, numbers, spaces, or hyphens"
  )

const nutritionAllergyTagSchema = z
  .string({ error: "Allergy must be text" })
  .trim()
  .regex(
    NUTRITION_CUSTOM_TAG_REGEX,
    "Allergy must be a canonical option or 1-64 letters, numbers, spaces, or hyphens"
  )

export const NUTRITION_ALLERGY_LABELS: Record<NutritionAllergy, string> = {
  peanuts: "Peanuts",
  "tree-nuts": "Tree Nuts",
  "milk-dairy": "Milk / Dairy",
  eggs: "Eggs",
  "wheat-gluten": "Wheat / Gluten",
  soy: "Soy",
  fish: "Fish",
  shellfish: "Shellfish",
  sesame: "Sesame",
  mustard: "Mustard",
  sulfites: "Sulfites",
  celery: "Celery",
}

export const COMMON_IANA_TIMEZONES = [
  "UTC",
  "Europe/Helsinki",
  "Europe/Tallinn",
  "Europe/Stockholm",
  "Europe/London",
  "Europe/Berlin",
  "Europe/Paris",
  "America/New_York",
  "America/Chicago",
  "America/Denver",
  "America/Los_Angeles",
  "America/Toronto",
  "Asia/Tokyo",
  "Asia/Singapore",
  "Asia/Kolkata",
  "Asia/Dubai",
  "Australia/Sydney",
  "Pacific/Auckland",
] as const

export const SUGGESTED_CUISINE_OPTIONS = [
  "Mediterranean",
  "Nordic",
  "Italian",
  "Japanese",
  "Mexican",
  "Indian",
  "Middle Eastern",
  "Thai",
] as const

export const MIN_CALORIE_TARGET = 1000
export const MAX_CALORIE_TARGET = 6000
export const MIN_PROTEIN_GRAMS = 20
export const MAX_PROTEIN_GRAMS = 400
export const MIN_CARBS_GRAMS = 0
export const MAX_CARBS_GRAMS = 800
export const MIN_FATS_GRAMS = 15
export const MAX_FATS_GRAMS = 300
export const MIN_MEALS_PER_DAY = 1
export const MAX_MEALS_PER_DAY = 6
export const MIN_SNACKS_PER_DAY = 0
export const MAX_SNACKS_PER_DAY = 4
export const MAX_MEAL_STRUCTURE_SLOTS = 10

const ISO_8601_WITH_TIMEZONE_REGEX =
  /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.\d{1,9})?(Z|([+-])(\d{2}):(\d{2}))$/

const HHMM_24H_REGEX = /^([01]\d|2[0-3]):([0-5]\d)$/

// Validates that a string is a non-empty valid IANA timezone identifier accepted by Intl.DateTimeFormat
// (and rejects raw numeric UTC offsets such as "+02:00" so Go time.LoadLocation stays synchronized).
export function isValidIanaTimezone(timezone: string): boolean {
  if (typeof timezone !== "string") {
    return false
  }
  const trimmed = timezone.trim()
  if (trimmed.length === 0 || trimmed !== timezone || /^[+-]\d/.test(trimmed)) {
    return false
  }
  try {
    new Intl.DateTimeFormat(undefined, { timeZone: trimmed })
    return true
  } catch {
    return false
  }
}

function getDaysInMonth(year: number, monthOneBased: number): number {
  return new Date(Date.UTC(year, monthOneBased, 0)).getUTCDate()
}

// Validates that a string is a strict ISO 8601 / RFC3339 timestamp with an explicit timezone ("Z" or "±HH:MM").
export function isValidIso8601TimestampWithTimezone(value: string): boolean {
  if (typeof value !== "string") {
    return false
  }
  const match = ISO_8601_WITH_TIMEZONE_REGEX.exec(value)
  if (!match) {
    return false
  }

  const year = Number(match[1])
  const month = Number(match[2])
  const day = Number(match[3])
  const hour = Number(match[4])
  const minute = Number(match[5])
  const second = Number(match[6])

  if (month < 1 || month > 12) {
    return false
  }
  if (day < 1 || day > getDaysInMonth(year, month)) {
    return false
  }
  if (hour < 0 || hour > 23 || minute < 0 || minute > 59 || second < 0 || second > 59) {
    return false
  }

  if (match[7] !== "Z") {
    const offsetHour = Number(match[9])
    const offsetMinute = Number(match[10])
    if (offsetHour < 0 || offsetHour > 23 || offsetMinute < 0 || offsetMinute > 59) {
      return false
    }
  }

  return Number.isFinite(Date.parse(value))
}

// Resolves an ISO 8601 timezone suffix ("Z" or "±HH:MM") for a given IANA timezone on a reference date.
export function getTimezoneOffsetSuffix(
  timezone: string,
  referenceDate = "2026-01-01"
): string {
  const safeTimezone = isValidIanaTimezone(timezone) ? timezone : "UTC"
  if (safeTimezone.toUpperCase() === "UTC" || safeTimezone.toUpperCase() === "ETC/UTC") {
    return "Z"
  }

  try {
    const sampleDate = new Date(`${referenceDate}T12:00:00Z`)
    const parts = new Intl.DateTimeFormat("en-US", {
      timeZone: safeTimezone,
      timeZoneName: "longOffset",
    }).formatToParts(sampleDate)
    const tzName = parts.find((part) => part.type === "timeZoneName")?.value ?? "GMT"
    if (tzName === "GMT" || tzName === "UTC") {
      return "Z"
    }
    const offsetMatch = /^GMT([+-]\d{2}:\d{2})$/.exec(tzName)
    if (offsetMatch) {
      return offsetMatch[1]
    }
  } catch {
    return "Z"
  }

  return "Z"
}

// Extracts the 24-hour "HH:MM" wall-clock time from an ISO 8601 timestamp string for <input type="time">.
export function extractTimeHHMMFromIso8601(
  isoTimestamp: string | undefined,
  fallbackHHMM = "08:00"
): string {
  if (typeof isoTimestamp === "string") {
    const match = /^\d{4}-\d{2}-\d{2}T(\d{2}:\d{2})/.exec(isoTimestamp.trim())
    if (match && HHMM_24H_REGEX.test(match[1])) {
      return match[1]
    }
  }
  return HHMM_24H_REGEX.test(fallbackHHMM) ? fallbackHHMM : "08:00"
}

// Converts a 24-hour "HH:MM" wall-clock time and IANA timezone into a valid RFC3339 / ISO 8601 string.
export function buildIso8601MealTimeFromHHMM(
  hhmm: string,
  timezone: string,
  referenceDate = "2026-01-01"
): string {
  const normalizedHHMM = HHMM_24H_REGEX.test(hhmm.trim()) ? hhmm.trim() : "08:00"
  const safeDate = /^\d{4}-\d{2}-\d{2}$/.test(referenceDate) ? referenceDate : "2026-01-01"
  const offsetSuffix = getTimezoneOffsetSuffix(timezone, safeDate)
  return `${safeDate}T${normalizedHHMM}:00${offsetSuffix}`
}

// Returns a sensible default 24-hour "HH:MM" time for common meal and snack slot names.
export function defaultTimeHHMMForMealSlot(slotName: string, slotIndex = 0): string {
  const normalized = slotName.trim().toLowerCase()
  if (normalized.includes("breakfast")) return "08:00"
  if (normalized.includes("brunch") || normalized.includes("morning")) return "10:30"
  if (normalized.includes("lunch")) return "12:30"
  if (normalized.includes("afternoon") || normalized === "snack" || normalized === "snack 1") {
    return "16:00"
  }
  if (normalized.includes("dinner") || normalized.includes("supper")) return "19:00"
  if (normalized.includes("evening") || normalized === "snack 2") return "21:00"

  const fallbackHour = Math.min(22, 8 + slotIndex * 3)
  return `${String(fallbackHour).padStart(2, "0")}:00`
}

// Builds a standard ordered list of meal & snack slot names (capped at MAX_MEAL_STRUCTURE_SLOTS).
export function buildDefaultMealStructure(mealsPerDay: number, snacksPerDay: number): string[] {
  const clampedMeals = Math.max(MIN_MEALS_PER_DAY, Math.min(MAX_MEALS_PER_DAY, Math.round(mealsPerDay)))
  const clampedSnacks = Math.max(MIN_SNACKS_PER_DAY, Math.min(MAX_SNACKS_PER_DAY, Math.round(snacksPerDay)))

  const baseMealsByCount: Record<number, string[]> = {
    1: ["dinner"],
    2: ["lunch", "dinner"],
    3: ["breakfast", "lunch", "dinner"],
    4: ["breakfast", "lunch", "afternoon-meal", "dinner"],
    5: ["breakfast", "mid-morning", "lunch", "afternoon-meal", "dinner"],
    6: ["breakfast", "mid-morning", "lunch", "afternoon-meal", "dinner", "late-meal"],
  }

  const mealSlots = [...(baseMealsByCount[clampedMeals] ?? ["breakfast", "lunch", "dinner"])]
  const snackSlots: string[] =
    clampedSnacks === 0
      ? []
      : clampedSnacks === 1
        ? ["snack"]
        : Array.from({ length: clampedSnacks }, (_, index) => `snack-${index + 1}`)

  const combined: string[] = []
  if (mealSlots.length >= 2 && snackSlots.length > 0) {
    // Interleave primary snack before dinner for a natural daily schedule
    combined.push(...mealSlots.slice(0, mealSlots.length - 1))
    combined.push(snackSlots[0])
    combined.push(mealSlots[mealSlots.length - 1])
    combined.push(...snackSlots.slice(1))
  } else {
    combined.push(...mealSlots, ...snackSlots)
  }

  return combined.slice(0, MAX_MEAL_STRUCTURE_SLOTS)
}

export const macronutrientTargetsSchema = z.object({
  protein: z
    .number({ error: "Please enter a protein target in grams" })
    .min(MIN_PROTEIN_GRAMS, `Protein target must be at least ${MIN_PROTEIN_GRAMS} g`)
    .max(MAX_PROTEIN_GRAMS, `Protein target must be at most ${MAX_PROTEIN_GRAMS} g`),
  carbs: z
    .number({ error: "Please enter a carbohydrate target in grams" })
    .min(MIN_CARBS_GRAMS, `Carbohydrate target must be at least ${MIN_CARBS_GRAMS} g`)
    .max(MAX_CARBS_GRAMS, `Carbohydrate target must be at most ${MAX_CARBS_GRAMS} g`),
  fats: z
    .number({ error: "Please enter a fat target in grams" })
    .min(MIN_FATS_GRAMS, `Fat target must be at least ${MIN_FATS_GRAMS} g`)
    .max(MAX_FATS_GRAMS, `Fat target must be at most ${MAX_FATS_GRAMS} g`),
})

export type MacronutrientTargetsInput = z.infer<typeof macronutrientTargetsSchema>

export interface MacroCalorieSummary {
  proteinCalories: number
  carbsCalories: number
  fatsCalories: number
  totalMacroCalories: number
  proteinPct: number
  carbsPct: number
  fatsPct: number
  calorieDelta: number
}

// Computes energy breakdown (4/4/9 kcal per gram) and percentage shares for live UI feedback.
export function calculateMacroCalorieSummary(
  macros: MacronutrientTargetsInput,
  calorieTarget: number
): MacroCalorieSummary {
  const safeProtein = Number.isFinite(macros.protein) && macros.protein > 0 ? macros.protein : 0
  const safeCarbs = Number.isFinite(macros.carbs) && macros.carbs > 0 ? macros.carbs : 0
  const safeFats = Number.isFinite(macros.fats) && macros.fats > 0 ? macros.fats : 0
  const safeTarget = Number.isFinite(calorieTarget) ? calorieTarget : 0

  const proteinCalories = Math.round(safeProtein * 4)
  const carbsCalories = Math.round(safeCarbs * 4)
  const fatsCalories = Math.round(safeFats * 9)
  const totalMacroCalories = proteinCalories + carbsCalories + fatsCalories

  if (totalMacroCalories <= 0) {
    return {
      proteinCalories: 0,
      carbsCalories: 0,
      fatsCalories: 0,
      totalMacroCalories: 0,
      proteinPct: 0,
      carbsPct: 0,
      fatsPct: 0,
      calorieDelta: -Math.round(safeTarget),
    }
  }

  const proteinPct = Math.round((proteinCalories / totalMacroCalories) * 100)
  const carbsPct = Math.round((carbsCalories / totalMacroCalories) * 100)
  const fatsPct = Math.max(0, 100 - proteinPct - carbsPct)

  return {
    proteinCalories,
    carbsCalories,
    fatsCalories,
    totalMacroCalories,
    proteinPct,
    carbsPct,
    fatsPct,
    calorieDelta: totalMacroCalories - Math.round(safeTarget),
  }
}

export const iso8601MealTimeSchema = z
  .string({ error: "Preferred meal time must be an ISO 8601 timestamp" })
  .refine(
    isValidIso8601TimestampWithTimezone,
    "Meal time must be a valid ISO 8601 timestamp with timezone (e.g., 2026-01-01T08:00:00Z or +02:00)"
  )

export const nutritionPreferencesInputSchema = z.object({
  timezone: z
    .string({ error: "Please select an IANA timezone" })
    .min(1, "Timezone is required")
    .refine(
      isValidIanaTimezone,
      "Timezone must be a valid IANA timezone (e.g., Europe/Helsinki or UTC)"
    ),
  dietaryPreferences: z
    .array(nutritionDietaryPreferenceTagSchema)
    .max(MAX_NUTRITION_TAG_COUNT, `Select at most ${MAX_NUTRITION_TAG_COUNT} dietary preferences`),
  allergies: z
    .array(nutritionAllergyTagSchema)
    .max(MAX_NUTRITION_TAG_COUNT, `Select at most ${MAX_NUTRITION_TAG_COUNT} allergies`),
  dislikedIngredients: z
    .array(
      z
        .string({ error: "Ingredient must be text" })
        .trim()
        .min(1, "Disliked ingredient cannot be empty")
        .max(64, "Disliked ingredient must be 64 characters or fewer")
    )
    .max(50, "Maximum 50 disliked ingredients"),
  cuisinePreferences: z
    .array(
      z
        .string({ error: "Cuisine preference must be text" })
        .trim()
        .min(1, "Cuisine preference cannot be empty")
        .max(64, "Cuisine preference must be 64 characters or fewer")
    )
    .max(30, "Maximum 30 cuisine preferences"),
  calorieTarget: z
    .number({ error: "Please enter a daily calorie target in kcal" })
    .int("Calorie target must be a whole number in kcal")
    .min(MIN_CALORIE_TARGET, `Calorie target must be at least ${MIN_CALORIE_TARGET} kcal`)
    .max(MAX_CALORIE_TARGET, `Calorie target must be at most ${MAX_CALORIE_TARGET} kcal`),
  macronutrientTargets: macronutrientTargetsSchema,
  mealsPerDay: z
    .number({ error: "Please enter meals per day" })
    .int("Meals per day must be a whole number")
    .min(MIN_MEALS_PER_DAY, `At least ${MIN_MEALS_PER_DAY} meal per day is required`)
    .max(MAX_MEALS_PER_DAY, `Maximum ${MAX_MEALS_PER_DAY} meals per day`),
  snacksPerDay: z
    .number({ error: "Please enter snacks per day" })
    .int("Snacks per day must be a whole number")
    .min(MIN_SNACKS_PER_DAY, "Snacks per day cannot be negative")
    .max(MAX_SNACKS_PER_DAY, `Maximum ${MAX_SNACKS_PER_DAY} snacks per day`),
  mealStructure: z
    .array(
      z
        .string({ error: "Meal slot name must be text" })
        .trim()
        .min(1, "Meal slot name cannot be empty")
        .max(40, "Meal slot name must be 40 characters or fewer")
    )
    .min(1, "Include at least one meal slot in your daily meal structure")
    .max(MAX_MEAL_STRUCTURE_SLOTS, `Maximum ${MAX_MEAL_STRUCTURE_SLOTS} meal slots per day`),
  preferredMealTimes: z.record(
    z.string().trim().min(1, "Meal slot key cannot be empty"),
    iso8601MealTimeSchema
  ),
})

export type NutritionPreferencesInput = z.infer<typeof nutritionPreferencesInputSchema>

export const nutritionProfileSummarySchema = z.object({
  bmi: z.number().nullable().optional(),
  primaryGoal: z.string().optional().default(""),
  activityLevel: z.string().optional().default(""),
  allowAiProcessing: z.boolean().optional().default(true),
})

export type NutritionProfileSummary = z.infer<typeof nutritionProfileSummarySchema>

export const nutritionPreferencesResponseSchema = z.object({
  needsConfirmation: z.boolean(),
  confirmedFromProfileAt: z.string().nullable().optional().default(null),
  timezone: z.string().min(1),
  dietaryPreferences: z
    .array(nutritionDietaryPreferenceTagSchema)
    .nullable()
    .optional()
    .transform((items) => items ?? []),
  allergies: z
    .array(nutritionAllergyTagSchema)
    .nullable()
    .optional()
    .transform((items) => items ?? []),
  dislikedIngredients: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((items) => (items ?? []).map((item) => item.trim()).filter(Boolean)),
  cuisinePreferences: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((items) => (items ?? []).map((item) => item.trim()).filter(Boolean)),
  calorieTarget: z.number(),
  macronutrientTargets: z.object({
    protein: z.number(),
    carbs: z.number(),
    fats: z.number(),
  }),
  mealsPerDay: z.number().int(),
  snacksPerDay: z.number().int(),
  mealStructure: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((items) => {
      const cleaned = (items ?? []).map((item) => item.trim()).filter(Boolean)
      return cleaned.length > 0 ? cleaned : ["breakfast", "lunch", "dinner"]
    }),
  preferredMealTimes: z
    .record(z.string(), z.string())
    .nullable()
    .optional()
    .transform((record) => record ?? {}),
  profileSummary: nutritionProfileSummarySchema.nullable().optional().default(null),
  updatedAt: z.string().nullable().optional().default(null),
})

export type NutritionPreferencesResponse = z.infer<typeof nutritionPreferencesResponseSchema>

export const nutritionSuggestedDefaultsResponseSchema = z.object({
  calorieTarget: z.number(),
  macronutrientTargets: z.object({
    protein: z.number(),
    carbs: z.number(),
    fats: z.number(),
  }),
  mealsPerDay: z.number().int(),
  snacksPerDay: z.number().int(),
  mealStructure: z
    .array(z.string().trim().min(1))
    .min(1, "Suggested defaults must include at least one meal slot"),
  preferredMealTimes: z.record(z.string(), z.string()),
  cuisinePreferences: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((items) => (items ?? []).map((item) => item.trim()).filter(Boolean)),
  rationale: z.string(),
  fallbackUsed: z.boolean(),
})

export type NutritionSuggestedDefaultsResponse = z.infer<
  typeof nutritionSuggestedDefaultsResponseSchema
>
