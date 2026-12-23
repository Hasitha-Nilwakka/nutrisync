// Zod v4 validation schemas and TypeScript contracts for Part 2 Q2-Q5 quality features.
// Mirrors the exact Go JSON contracts in handlers/nutrition_community_handler.go,
// handlers/nutrition_meal_plan_handler.go, models/nutrition_community.go, and
// models/nutrition_catalog.go.
import { z } from "zod"

import { mealPlanDetailSchema } from "./nutritionMealPlanSchema"
import { recipeSchema, recipeSearchResponseSchema } from "./nutritionRecipeSchema"

// ---------------------------------------------------------------------------
// Q3 — Micronutrients RDA analysis
// ---------------------------------------------------------------------------

export const MICRONUTRIENT_STATUS_OPTIONS = ["deficient", "optimal", "excess"] as const
export type MicronutrientStatus = (typeof MICRONUTRIENT_STATUS_OPTIONS)[number]

export const micronutrientStatusItemSchema = z.object({
  key: z.string(),
  label: z.string(),
  unit: z.string(),
  averageIntake: z.number(),
  recommendedDaily: z.number(),
  percentOfRda: z.number(),
  status: z.enum(MICRONUTRIENT_STATUS_OPTIONS, {
    error: "Status must be deficient, optimal, or excess",
  }),
})
export type MicronutrientStatusItem = z.infer<typeof micronutrientStatusItemSchema>

export const micronutrientSuggestedFoodSchema = z.object({
  id: z.string(),
  label: z.string(),
  unit: z.string(),
  quantity: z.number(),
  value: z.number(),
  allergens: z.array(z.string()),
})
export type MicronutrientSuggestedFood = z.infer<typeof micronutrientSuggestedFoodSchema>

export const micronutrientSuggestedFoodGroupSchema = z.object({
  nutrientKey: z.string(),
  foods: z.array(micronutrientSuggestedFoodSchema),
})
export type MicronutrientSuggestedFoodGroup = z.infer<typeof micronutrientSuggestedFoodGroupSchema>

export const micronutrientAnalysisResponseSchema = z.object({
  nutrients: z.array(micronutrientStatusItemSchema),
  coveragePercentage: z.number(),
  deficiencies: z.array(z.string()),
  excess: z.array(z.string()),
  suggestedFoods: z.array(micronutrientSuggestedFoodGroupSchema),
})
export type MicronutrientAnalysisResponse = z.infer<typeof micronutrientAnalysisResponseSchema>

// Optional recipe cookbook micronutrient minimum filters (query params minVitaminD/minIron/minCalcium/minFiber).
const nonNegativeMicronutrientFilterValueSchema = z
  .number({ error: "Micronutrient filter must be a number" })
  .min(0, "Micronutrient filter must not be negative")

export const micronutrientFilterSchema = z.object({
  minFiber: nonNegativeMicronutrientFilterValueSchema.optional(),
  minIron: nonNegativeMicronutrientFilterValueSchema.optional(),
  minVitaminD: nonNegativeMicronutrientFilterValueSchema.optional(),
  minCalcium: nonNegativeMicronutrientFilterValueSchema.optional(),
})
export type MicronutrientFilter = z.infer<typeof micronutrientFilterSchema>

// ---------------------------------------------------------------------------
// Q2 — Feedback / preference history
// ---------------------------------------------------------------------------

export const NUTRITION_FEEDBACK_EVENT_TYPE_OPTIONS = [
  "swap",
  "select_alternative",
  "regenerate",
  "substitute",
  "rate",
] as const
export type NutritionFeedbackEventType = (typeof NUTRITION_FEEDBACK_EVENT_TYPE_OPTIONS)[number]

export const nutritionFeedbackEventSchema = z.object({
  id: z.string(),
  userId: z.string(),
  eventType: z.enum(NUTRITION_FEEDBACK_EVENT_TYPE_OPTIONS, {
    error: "Event type is not supported",
  }),
  entityId: z.string(),
  summary: z.string(),
  createdAt: z.string(),
})
export type NutritionFeedbackEvent = z.infer<typeof nutritionFeedbackEventSchema>

export const nutritionFeedbackHistoryResponseSchema = z.object({
  events: z.array(nutritionFeedbackEventSchema),
  summary: z.string(),
})
export type NutritionFeedbackHistoryResponse = z.infer<
  typeof nutritionFeedbackHistoryResponseSchema
>

// ---------------------------------------------------------------------------
// Q4 — Recipe reviews & moderation
// ---------------------------------------------------------------------------

export const RECIPE_REVIEW_MODERATION_STATUS_OPTIONS = [
  "pending",
  "approved",
  "rejected",
] as const
export type RecipeReviewModerationStatus =
  (typeof RECIPE_REVIEW_MODERATION_STATUS_OPTIONS)[number]

export const recipeReviewSchema = z.object({
  id: z.string(),
  recipeId: z.string(),
  userId: z.string(),
  rating: z.number().int().min(1).max(5),
  comment: z.string(),
  moderationStatus: z.enum(RECIPE_REVIEW_MODERATION_STATUS_OPTIONS, {
    error: "Moderation status must be pending, approved, or rejected",
  }),
  createdAt: z.string(),
  updatedAt: z.string(),
})
export type RecipeReview = z.infer<typeof recipeReviewSchema>

export const recipeReviewsResponseSchema = z.object({
  reviews: z.array(recipeReviewSchema),
  averageRating: z.number(),
  reviewCount: z.number().int(),
  isVerified: z.boolean(),
})
export type RecipeReviewsResponse = z.infer<typeof recipeReviewsResponseSchema>

export const createRecipeReviewRequestSchema = z.object({
  rating: z
    .number({ error: "Rating must be a whole number between 1 and 5" })
    .int("Rating must be a whole number between 1 and 5")
    .min(1, "Rating must be between 1 and 5")
    .max(5, "Rating must be between 1 and 5"),
  comment: z
    .string({ error: "Comment must be text" })
    .trim()
    .max(2000, "Comment must be 2000 characters or fewer")
    .optional()
    .default(""),
})
export type CreateRecipeReviewRequest = z.infer<typeof createRecipeReviewRequestSchema>

export const createRecipeReviewResponseSchema = z.object({
  review: recipeReviewSchema,
  averageRating: z.number(),
  reviewCount: z.number().int(),
})
export type CreateRecipeReviewResponse = z.infer<typeof createRecipeReviewResponseSchema>

export const MODERATION_ENTITY_TYPE_OPTIONS = ["review", "recipe"] as const
export type ModerationEntityType = (typeof MODERATION_ENTITY_TYPE_OPTIONS)[number]

export const MODERATION_ACTION_OPTIONS = ["approve", "reject"] as const
export type ModerationAction = (typeof MODERATION_ACTION_OPTIONS)[number]

export const moderateEntityRequestSchema = z.object({
  action: z.enum(MODERATION_ACTION_OPTIONS, {
    error: "Moderation action must be approve or reject",
  }),
  verify: z.boolean(),
})
export type ModerateEntityRequest = z.infer<typeof moderateEntityRequestSchema>

export const moderateEntityResponseSchema = z.object({
  message: z.string(),
})
export type ModerateEntityResponse = z.infer<typeof moderateEntityResponseSchema>

// Recipe payload enriched with Q4 community quality fields (present on Go models.Recipe).
export const qualityRecipeSchema = recipeSchema.extend({
  isVerified: z.boolean().optional(),
  averageRating: z.number().optional(),
  reviewCount: z.number().int().optional(),
  moderationStatus: z.string().optional(),
  micronutrients: z.record(z.string(), z.number()).optional(),
})
export type QualityRecipe = z.infer<typeof qualityRecipeSchema>

export const qualityRecipeSearchResponseSchema = recipeSearchResponseSchema.extend({
  items: z.array(qualityRecipeSchema),
  appliedProfileExclusions: z.array(z.string()).optional(),
})
export type QualityRecipeSearchResponse = z.infer<typeof qualityRecipeSearchResponseSchema>

export const moderationQueueResponseSchema = z.object({
  pendingReviews: z.array(recipeReviewSchema),
  pendingRecipes: z.array(qualityRecipeSchema),
})
export type ModerationQueueResponse = z.infer<typeof moderationQueueResponseSchema>

// ---------------------------------------------------------------------------
// Q5 — Enhanced recipe nutrition
// ---------------------------------------------------------------------------

export const recipeAntioxidantProfileSchema = z.object({
  polyphenols: z.string().optional().default(""),
  flavonoids: z.string().optional().default(""),
  carotenoids: z.string().optional().default(""),
})
export type RecipeAntioxidantProfile = z.infer<typeof recipeAntioxidantProfileSchema>

export const recipeEnvironmentalImpactSchema = z.object({
  carbon_footprint: z.string().optional().default(""),
  water_usage: z.string().optional().default(""),
})
export type RecipeEnvironmentalImpact = z.infer<typeof recipeEnvironmentalImpactSchema>

export const recipeEnhancedNutritionSchema = z.object({
  glycemic_index: z.number().optional().default(0),
  nutrient_density_score: z.number().optional().default(0),
  processing_level: z.string().optional().default(""),
  satiety_index: z.number().optional().default(0),
  antioxidant_profile: recipeAntioxidantProfileSchema.optional(),
  environmental_impact: recipeEnvironmentalImpactSchema.optional(),
})
export type RecipeEnhancedNutrition = z.infer<typeof recipeEnhancedNutritionSchema>

// ---------------------------------------------------------------------------
// Q5 — Enhanced meal plan metrics
// ---------------------------------------------------------------------------

export const mealPlanMicronutrientCoverageSchema = z.object({
  percentage: z.number().int(),
  deficiencies: z.array(z.string()),
  excess: z.array(z.string()),
})
export type MealPlanMicronutrientCoverage = z.infer<
  typeof mealPlanMicronutrientCoverageSchema
>

export const mealPlanWeeklyTrendsSchema = z.object({
  protein_consistency: z.string(),
  fiber_trend: z.string(),
  sugar_trend: z.string(),
})
export type MealPlanWeeklyTrends = z.infer<typeof mealPlanWeeklyTrendsSchema>

export const mealPlanSustainabilityMetricsSchema = z.object({
  plant_to_animal_ratio: z.number(),
  seasonal_ingredient_percentage: z.number().int(),
})
export type MealPlanSustainabilityMetrics = z.infer<
  typeof mealPlanSustainabilityMetricsSchema
>

export const mealPlanEnhancedMetricsSchema = z.object({
  nutritional_balance_score: z.number(),
  diversity_index: z.number(),
  micronutrient_coverage: mealPlanMicronutrientCoverageSchema,
  weekly_trends: mealPlanWeeklyTrendsSchema,
  sustainability_metrics: mealPlanSustainabilityMetricsSchema,
})
export type MealPlanEnhancedMetrics = z.infer<typeof mealPlanEnhancedMetricsSchema>

// MealPlanDetailResponse extended with the optional Q5 enhancedMetrics block.
export const mealPlanDetailWithEnhancedMetricsSchema = mealPlanDetailSchema.extend({
  enhancedMetrics: mealPlanEnhancedMetricsSchema.nullable().optional(),
})
export type MealPlanDetailWithEnhancedMetrics = z.infer<
  typeof mealPlanDetailWithEnhancedMetricsSchema
>
