// Zod v4 validation schemas, TypeScript types, and presentation-only helpers for Slice 3B
// Smart Cookbook & Recipe Detail UI. These mirror Slice 3A's exact Go JSON contracts:
//   GET    /api/nutrition/recipes            -> RecipeSearchResponsePayload
//   GET    /api/nutrition/recipes/{id}       -> models.Recipe
//   POST   /api/nutrition/recipes/generate   -> GenerateRecipeResponsePayload
//   POST   /api/nutrition/recipes/{id}/substitute       -> SubstituteIngredientResponse
//   POST   /api/nutrition/recipes/{id}/adjust-portions  -> AdjustRecipePortionsResponsePayload
//
// Canonical units are gram/milliliter; all nutrition values are per-serving kcal/gram floats.
import { z } from "zod"

import {
  NUTRITION_ALLERGY_OPTIONS,
  NUTRITION_DIETARY_PREFERENCE_OPTIONS,
} from "./nutritionPreferencesSchema"

// ---------------------------------------------------------------------------
// Canonical taxonomies
// ---------------------------------------------------------------------------

export const RECIPE_MEAL_OPTIONS = ["breakfast", "lunch", "dinner", "snack"] as const
export type RecipeMeal = (typeof RECIPE_MEAL_OPTIONS)[number]

export const RECIPE_DIFFICULTY_OPTIONS = ["easy", "medium", "hard"] as const
export type RecipeDifficulty = (typeof RECIPE_DIFFICULTY_OPTIONS)[number]

export const RECIPE_INGREDIENT_UNITS = ["gram", "milliliter"] as const
export type RecipeIngredientUnit = (typeof RECIPE_INGREDIENT_UNITS)[number]

// ---------------------------------------------------------------------------
// Shared nutrition shapes
// ---------------------------------------------------------------------------

// Canonical macronutrient + energy values (kcal, gram). Zod v4 z.number() already
// rejects NaN and ±Infinity, matching the Go isFinitePositive* validation.
export const nutritionValuesSchema = z.object({
  calories: z.number(),
  carbs: z.number(),
  protein: z.number(),
  fats: z.number(),
})
export type NutritionValues = z.infer<typeof nutritionValuesSchema>

// Signed per-substitute macronutrient delta (can be negative).
export const nutritionDeltaSchema = z.object({
  calories: z.number(),
  carbs: z.number(),
  protein: z.number(),
  fats: z.number(),
})
export type NutritionDelta = z.infer<typeof nutritionDeltaSchema>

// ---------------------------------------------------------------------------
// Ingredients & preparation
// ---------------------------------------------------------------------------

// Stored catalog recipe ingredient: no unit field (Go models.RecipeIngredient).
export const recipeIngredientSchema = z.object({
  id: z.string(),
  name: z.string(),
  quantity: z.number(),
})
export type RecipeIngredient = z.infer<typeof recipeIngredientSchema>

// Generated (camelCase) ingredient includes an optional canonical unit.
export const generatedRecipeIngredientSchema = z.object({
  id: z.string().optional(),
  name: z.string(),
  quantity: z.number(),
  unit: z.string().optional(),
})
export type GeneratedRecipeIngredient = z.infer<typeof generatedRecipeIngredientSchema>

export const recipePreparationStepSchema = z.object({
  step: z.string(),
  description: z.string(),
  ingredients: z.array(z.string()),
})
export type RecipePreparationStep = z.infer<typeof recipePreparationStepSchema>

// ---------------------------------------------------------------------------
// Recipe models
// ---------------------------------------------------------------------------

// Optional richer metadata attached to catalog recipes (all fields lenient).
export const enhancedNutritionSchema = z.object({
  glycemic_index: z.number().optional(),
  nutrient_density_score: z.number().optional(),
  processing_level: z.string().optional(),
  satiety_index: z.number().optional(),
  antioxidant_profile: z
    .object({
      polyphenols: z.string().optional(),
      flavonoids: z.string().optional(),
      carotenoids: z.string().optional(),
    })
    .optional(),
  environmental_impact: z
    .object({
      carbon_footprint: z.string().optional(),
      water_usage: z.string().optional(),
    })
    .optional(),
})
export type EnhancedNutrition = z.infer<typeof enhancedNutritionSchema>

// Catalog recipe returned by GET /api/nutrition/recipes and GET /api/nutrition/recipes/{id}
// (snake_case difficulty_level / dietary_tags / enhanced_nutrition per Go models.Recipe).
export const recipeSchema = z.object({
  id: z.string(),
  ownerUserId: z.string().nullable().optional(),
  title: z.string(),
  cuisine: z.string(),
  meal: z.string(),
  servings: z.number().int(),
  ingredients: z.array(recipeIngredientSchema),
  summary: z.string(),
  time: z.number().int(),
  difficulty_level: z.string(),
  dietary_tags: z.array(z.string()),
  allergens: z.array(z.string()),
  source: z.string(),
  img: z.string(),
  preparation: z.array(recipePreparationStepSchema),
  nutrition: nutritionValuesSchema,
  enhanced_nutrition: enhancedNutritionSchema.optional(),
  createdAt: z.string(),
  updatedAt: z.string(),
})
export type Recipe = z.infer<typeof recipeSchema>

// Generated (camelCase) recipe returned by POST /api/nutrition/recipes/generate.
export const generatedRecipeSchema = z.object({
  title: z.string(),
  cuisine: z.string(),
  meal: z.string(),
  servings: z.number(),
  ingredients: z.array(generatedRecipeIngredientSchema),
  summary: z.string(),
  time: z.number().int(),
  difficultyLevel: z.string(),
  dietaryTags: z.array(z.string()),
  allergens: z.array(z.string()),
  source: z.string(),
  img: z.string(),
  preparation: z.array(recipePreparationStepSchema),
  nutrition: nutritionValuesSchema,
  micronutrients: z.record(z.string(), z.number()).optional(),
})
export type GeneratedRecipe = z.infer<typeof generatedRecipeSchema>

export const recipeSearchResponseSchema = z.object({
  items: z.array(recipeSchema),
  total: z.number(),
  page: z.number().int(),
  pageSize: z.number().int(),
  semanticUsed: z.boolean(),
})
export type RecipeSearchResponse = z.infer<typeof recipeSearchResponseSchema>

// ---------------------------------------------------------------------------
// AI generator request/response
// ---------------------------------------------------------------------------

export const generateRecipeRequestSchema = z.object({
  meal: z.enum(RECIPE_MEAL_OPTIONS, {
    error: "Meal must be one of breakfast, lunch, dinner, or snack",
  }),
  cuisine: z.string().trim().max(64, "Cuisine must be 64 characters or fewer").optional().default(""),
  maxTimeMinutes: z
    .number({ error: "Max time must be a whole number of minutes" })
    .int("Max time must be a whole number of minutes")
    .min(0, "Max time cannot be negative")
    .refine((value) => value === 0 || (value >= 5 && value <= 240), {
      message: "Max time must be 0 (no limit) or between 5 and 240 minutes",
    }),
  themePrompt: z.string().trim().max(500, "Theme prompt must be 500 characters or fewer").optional().default(""),
  variationCount: z
    .number({ error: "Variation count must be a whole number" })
    .int("Variation count must be a whole number")
    .min(0, "Variation count must be at least 0")
    .max(3, "Variation count must be at most 3"),
  save: z.boolean(),
})
export type GenerateRecipeRequest = z.infer<typeof generateRecipeRequestSchema>

export const generateRecipeResponseSchema = z.object({
  recipe: generatedRecipeSchema,
  variations: z.array(generatedRecipeSchema),
  guardrailReplacements: z.number().int(),
  modelUsed: z.string(),
  fallbackUsed: z.boolean(),
  fallbackReason: z.string().nullable().optional(),
  savedRecipeId: z.string().nullable().optional(),
})
export type GenerateRecipeResponse = z.infer<typeof generateRecipeResponseSchema>

// ---------------------------------------------------------------------------
// Ingredient substitution request/response
// ---------------------------------------------------------------------------

export const substituteIngredientRequestSchema = z.object({
  targetIngredientName: z
    .string({ error: "Target ingredient must be text" })
    .trim()
    .min(1, "Target ingredient must not be blank"),
  availableIngredients: z.array(z.string()),
})
export type SubstituteIngredientRequest = z.infer<typeof substituteIngredientRequestSchema>

export const ingredientSubstituteSchema = z.object({
  ingredientId: z.string().nullable().optional(),
  name: z.string(),
  quantity: z.number(),
  unit: z.string(),
  reason: z.string(),
  usesAvailableIngredient: z.boolean(),
  updatedNutrition: nutritionValuesSchema,
  nutritionDelta: nutritionDeltaSchema,
})
export type IngredientSubstitute = z.infer<typeof ingredientSubstituteSchema>

export const substituteIngredientResponseSchema = z.object({
  targetIngredient: z.string(),
  originalNutrition: nutritionValuesSchema,
  substitutes: z.array(ingredientSubstituteSchema),
  modelUsed: z.string(),
  fallbackUsed: z.boolean(),
  fallbackReason: z.string().nullable().optional(),
})
export type SubstituteIngredientResponse = z.infer<typeof substituteIngredientResponseSchema>

// ---------------------------------------------------------------------------
// Portion adjustment request/response
// ---------------------------------------------------------------------------

export const adjustRecipePortionsRequestSchema = z.object({
  servings: z
    .number({ error: "Servings must be a number" })
    .min(0.5, "Servings must be at least 0.5")
    .max(24, "Servings must be at most 24"),
})
export type AdjustRecipePortionsRequest = z.infer<typeof adjustRecipePortionsRequestSchema>

export const adjustRecipePortionsResponseSchema = z.object({
  recipeId: z.string(),
  originalServings: z.number().int(),
  servings: z.number(),
  scaleFactor: z.number(),
  ingredients: z.array(recipeIngredientSchema),
  perServing: nutritionValuesSchema,
  total: nutritionValuesSchema,
  perServingMicronutrients: z.record(z.string(), z.number()),
  toolCallCount: z.number().int(),
  fallbackUsed: z.boolean(),
})
export type AdjustRecipePortionsResponse = z.infer<typeof adjustRecipePortionsResponseSchema>

// ---------------------------------------------------------------------------
// Cookbook filter bounds (client-side trust boundary)
// ---------------------------------------------------------------------------

const nonNegativeNumberSchema = z
  .number({ error: "Filter bounds must be numbers" })
  .min(0, "Filter bounds must not be negative")

export const recipeFilterSchema = z
  .object({
    q: z.string().trim().max(200, "Search query must be 200 characters or fewer").optional(),
    semantic: z.boolean().optional(),
    meal: z.enum(RECIPE_MEAL_OPTIONS).optional(),
    cuisine: z.string().trim().max(64, "Cuisine must be 64 characters or fewer").optional(),
    dietaryTags: z
      .array(z.enum(NUTRITION_DIETARY_PREFERENCE_OPTIONS))
      .max(16, "At most 16 dietary tags")
      .optional(),
    excludeAllergens: z
      .array(z.enum(NUTRITION_ALLERGY_OPTIONS))
      .max(12, "At most 12 excluded allergens")
      .optional(),
    applyProfileRestrictions: z.boolean().optional(),
    ingredient: z.string().trim().max(64, "Ingredient must be 64 characters or fewer").optional(),
    minCalories: nonNegativeNumberSchema.optional(),
    maxCalories: nonNegativeNumberSchema.optional(),
    minProtein: nonNegativeNumberSchema.optional(),
    maxProtein: nonNegativeNumberSchema.optional(),
    minCarbs: nonNegativeNumberSchema.optional(),
    maxCarbs: nonNegativeNumberSchema.optional(),
    minFats: nonNegativeNumberSchema.optional(),
    maxFats: nonNegativeNumberSchema.optional(),
    maxTime: z.number().int().min(0, "Max time must not be negative").optional(),
    page: z.number().int().min(1).optional(),
    pageSize: z.number().int().min(1).max(50).optional(),
  })
  .superRefine((filter, ctx) => {
    const ranges: Array<[string, number | undefined, number | undefined]> = [
      ["calories", filter.minCalories, filter.maxCalories],
      ["protein", filter.minProtein, filter.maxProtein],
      ["carbs", filter.minCarbs, filter.maxCarbs],
      ["fats", filter.minFats, filter.maxFats],
    ]
    for (const [label, minimum, maximum] of ranges) {
      if (minimum !== undefined && maximum !== undefined && minimum > maximum) {
        ctx.addIssue(`${label} minimum must not exceed ${label} maximum`)
      }
    }
  })
export type RecipeFilter = z.infer<typeof recipeFilterSchema>

// ---------------------------------------------------------------------------
// Presentation-only helpers (never mutate canonical API values)
// ---------------------------------------------------------------------------

// Rounds a quantity to at most one decimal place for display purposes only.
function roundToSingleDecimal(value: number): number {
  return Math.round(value * 10) / 10
}

// Renders a canonical gram/milliliter quantity as a friendly cooking measure while
// preserving the exact canonical value in parentheses:
//   240 ml -> "~1 cup (240 ml)", 360 ml -> "~1.5 cups (360 ml)",
//   15 ml -> "~1 tbsp (15 ml)", 5 ml -> "~1 tsp (5 ml)",
//   1000 g -> "~1.00 kg (1000 g)", 454 g -> "~1.0 lb (454 g)", 100 g -> "~3.5 oz (100 g)".
export function formatFriendlyIngredientQuantity(
  quantity: number,
  unit: RecipeIngredientUnit
): string {
  const safeQuantity = Number.isFinite(quantity) ? quantity : 0
  const rounded = roundToSingleDecimal(safeQuantity)

  if (unit === "milliliter") {
    if (rounded >= 240) {
      const cups = Math.round(rounded / 60) / 4
      return `~${cups} cup${cups === 1 ? "" : "s"} (${rounded} ml)`
    }
    if (rounded >= 15) {
      const tablespoons = Math.round(rounded / 7.5) / 2
      return `~${tablespoons} tbsp (${rounded} ml)`
    }
    if (rounded >= 5) {
      const teaspoons = Math.round(rounded / 2.5) / 2
      return `~${teaspoons} tsp (${rounded} ml)`
    }
    return `${rounded} ml`
  }

  if (rounded >= 1000) {
    return `~${(rounded / 1000).toFixed(2)} kg (${rounded} g)`
  }
  if (rounded >= 454) {
    return `~${(rounded / 453.592).toFixed(1)} lb (${rounded} g)`
  }
  return `~${(rounded / 28.3495).toFixed(1)} oz (${rounded} g)`
}

// Liquid ingredient names are conventionally measured in milliliters; everything else
// defaults to grams. This is a presentation-only heuristic for the friendly-units toggle.
const LIQUID_INGREDIENT_KEYWORDS = [
  "water",
  "milk",
  "cream",
  "oil",
  "broth",
  "stock",
  "juice",
  "sauce",
  "vinegar",
  "wine",
  "honey",
  "syrup",
  "yogurt",
  "buttermilk",
  "tamari",
  "melted butter",
] as const

export function inferRecipeIngredientUnit(name: string): RecipeIngredientUnit {
  const normalized = name.trim().toLowerCase()
  for (const keyword of LIQUID_INGREDIENT_KEYWORDS) {
    if (normalized.includes(keyword)) {
      return "milliliter"
    }
  }
  return "gram"
}

// Local photo image fallbacks keyed by meal and cuisine (matching public/images/recipes/*).
const RECIPE_IMAGE_BY_MEAL: Record<string, string> = {
  breakfast: "/images/recipes/breakfast.jpg",
  lunch: "/images/recipes/lunch.jpg",
  dinner: "/images/recipes/dinner.jpg",
  snack: "/images/recipes/snack.jpg",
}

const RECIPE_IMAGE_BY_CUISINE: Record<string, string> = {
  asian: "/images/recipes/asian.jpg",
  indian: "/images/recipes/indian.jpg",
  italian: "/images/recipes/italian.jpg",
  mediterranean: "/images/recipes/mediterranean.jpg",
  mexican: "/images/recipes/mexican.jpg",
  "middle-eastern": "/images/recipes/middle-eastern.jpg",
  nordic: "/images/recipes/nordic.jpg",
}

// Legacy seeded recipe records store /images/recipes/<slug>.svg paths; rewrite them to the
// matching .jpg food photos so existing rows render the new assets automatically.
const LEGACY_RECIPE_SVG_IMAGE_PATTERN = /^\/images\/recipes\/[^/]+\.svg$/

// Resolves a display image path: use recipe.img when non-empty (upgrading legacy .svg
// paths to .jpg), else fall back to a meal/cuisine asset, then to the default photo.
export function resolveRecipeImagePath(img: string, meal: string, cuisine: string): string {
  const trimmedImage = img.trim()
  if (trimmedImage.length > 0) {
    if (LEGACY_RECIPE_SVG_IMAGE_PATTERN.test(trimmedImage)) {
      return trimmedImage.replace(/\.svg$/, ".jpg")
    }
    return trimmedImage
  }

  const mealKey = meal.trim().toLowerCase()
  if (RECIPE_IMAGE_BY_MEAL[mealKey]) {
    return RECIPE_IMAGE_BY_MEAL[mealKey]
  }

  const cuisineKey = cuisine.trim().toLowerCase()
  if (RECIPE_IMAGE_BY_CUISINE[cuisineKey]) {
    return RECIPE_IMAGE_BY_CUISINE[cuisineKey]
  }

  return "/images/recipes/default.jpg"
}
