import { describe, expect, it } from "vitest"

import {
  createRecipeReviewRequestSchema,
  mealPlanDetailWithEnhancedMetricsSchema,
  mealPlanEnhancedMetricsSchema,
  micronutrientAnalysisResponseSchema,
  micronutrientFilterSchema,
  moderateEntityRequestSchema,
  moderationQueueResponseSchema,
  nutritionFeedbackHistoryResponseSchema,
  recipeEnhancedNutritionSchema,
  recipeReviewsResponseSchema,
} from "../lib/schemas/nutritionQualitySchema"

describe("nutritionQualitySchema (Slice 6B Q2-Q5)", () => {
  it("rejects review ratings 0 and 6 and accepts every integer rating from 1 to 5", () => {
    expect(createRecipeReviewRequestSchema.safeParse({ rating: 0 }).success).toBe(false)
    expect(createRecipeReviewRequestSchema.safeParse({ rating: 6 }).success).toBe(false)
    expect(createRecipeReviewRequestSchema.safeParse({ rating: 2.5 }).success).toBe(false)

    for (const rating of [1, 2, 3, 4, 5]) {
      const parsed = createRecipeReviewRequestSchema.safeParse({
        rating,
        comment: "  Lovely recipe  ",
      })
      expect(parsed.success).toBe(true)
      if (parsed.success) {
        expect(parsed.data.rating).toBe(rating)
        expect(parsed.data.comment).toBe("Lovely recipe")
      }
    }

    const withoutComment = createRecipeReviewRequestSchema.safeParse({ rating: 4 })
    expect(withoutComment.success).toBe(true)
    if (withoutComment.success) {
      expect(withoutComment.data.comment).toBe("")
    }
  })

  it("validates the moderation action enum and verify flag", () => {
    expect(
      moderateEntityRequestSchema.safeParse({ action: "approve", verify: false }).success
    ).toBe(true)
    expect(
      moderateEntityRequestSchema.safeParse({ action: "reject", verify: true }).success
    ).toBe(true)
    expect(
      moderateEntityRequestSchema.safeParse({ action: "delete", verify: false }).success
    ).toBe(false)
    expect(moderateEntityRequestSchema.safeParse({ action: "approve" }).success).toBe(false)
    expect(
      moderateEntityRequestSchema.safeParse({ action: "approve", verify: "yes" }).success
    ).toBe(false)
  })

  it("parses reviews, review summaries, moderation queue, and feedback history payloads", () => {
    const review = {
      id: "review-1",
      recipeId: "recipe-1",
      userId: "user-1",
      rating: 5,
      comment: "Great",
      moderationStatus: "approved",
      createdAt: "2026-12-19T10:00:00Z",
      updatedAt: "2026-12-19T10:00:00Z",
    }

    expect(
      recipeReviewsResponseSchema.safeParse({
        reviews: [review],
        averageRating: 4.5,
        reviewCount: 2,
        isVerified: true,
      }).success
    ).toBe(true)

    expect(
      moderationQueueResponseSchema.safeParse({
        pendingReviews: [{ ...review, moderationStatus: "pending" }],
        pendingRecipes: [],
      }).success
    ).toBe(true)

    expect(
      nutritionFeedbackHistoryResponseSchema.safeParse({
        events: [
          {
            id: "event-1",
            userId: "user-1",
            eventType: "swap",
            entityId: "plan-1",
            summary: "",
            createdAt: "2026-12-19T10:00:00Z",
          },
        ],
        summary: "Recent user preferences: swapped out 'plan-1'.",
      }).success
    ).toBe(true)

    expect(
      nutritionFeedbackHistoryResponseSchema.safeParse({
        events: [],
        summary: "",
      }).success
    ).toBe(true)
  })

  it("validates the micronutrient analysis response and rejects invalid statuses", () => {
    const validResponse = {
      nutrients: [
        {
          key: "vitamin_d_mcg",
          label: "Vitamin D",
          unit: "mcg",
          averageIntake: 12.5,
          recommendedDaily: 15,
          percentOfRda: 83.3,
          status: "optimal",
        },
        {
          key: "iron_mg",
          label: "Iron",
          unit: "mg",
          averageIntake: 4,
          recommendedDaily: 8,
          percentOfRda: 50,
          status: "deficient",
        },
      ],
      coveragePercentage: 42.5,
      deficiencies: ["iron_mg"],
      excess: [],
      suggestedFoods: [
        {
          nutrientKey: "iron_mg",
          foods: [
            {
              id: "spinach",
              label: "Spinach",
              unit: "gram",
              quantity: 100,
              value: 2.7,
              allergens: [],
            },
          ],
        },
      ],
    }
    expect(micronutrientAnalysisResponseSchema.safeParse(validResponse).success).toBe(true)

    expect(
      micronutrientAnalysisResponseSchema.safeParse({
        ...validResponse,
        nutrients: [{ ...validResponse.nutrients[0], status: "critical" }],
      }).success
    ).toBe(false)
  })

  it("validates optional cookbook micronutrient filters and rejects negatives", () => {
    expect(micronutrientFilterSchema.safeParse({}).success).toBe(true)
    expect(
      micronutrientFilterSchema.safeParse({
        minFiber: 5,
        minIron: 3,
        minVitaminD: 2,
        minCalcium: 100,
      }).success
    ).toBe(true)
    expect(micronutrientFilterSchema.safeParse({ minFiber: -1 }).success).toBe(false)
    expect(micronutrientFilterSchema.safeParse({ minIron: "3" }).success).toBe(false)
  })

  it("validates Q5 enhanced recipe nutrition and meal plan metrics schemas", () => {
    const enhancedRecipe = recipeEnhancedNutritionSchema.safeParse({
      glycemic_index: 52,
      nutrient_density_score: 78.5,
      processing_level: "minimally_processed",
      satiety_index: 64,
      antioxidant_profile: {
        polyphenols: "high",
        flavonoids: "medium",
        carotenoids: "low",
      },
      environmental_impact: {
        carbon_footprint: "low",
        water_usage: "medium",
      },
    })
    expect(enhancedRecipe.success).toBe(true)

    const minimalEnhancedRecipe = recipeEnhancedNutritionSchema.safeParse({})
    expect(minimalEnhancedRecipe.success).toBe(true)
    if (minimalEnhancedRecipe.success) {
      expect(minimalEnhancedRecipe.data.glycemic_index).toBe(0)
      expect(minimalEnhancedRecipe.data.processing_level).toBe("")
    }

    const enhancedMetrics = {
      nutritional_balance_score: 82.4,
      diversity_index: 0.74,
      micronutrient_coverage: {
        percentage: 71,
        deficiencies: ["iron_mg"],
        excess: ["sodium_mg"],
      },
      weekly_trends: {
        protein_consistency: "stable",
        fiber_trend: "improving",
        sugar_trend: "declining",
      },
      sustainability_metrics: {
        plant_to_animal_ratio: 2.5,
        seasonal_ingredient_percentage: 60,
      },
    }
    expect(mealPlanEnhancedMetricsSchema.safeParse(enhancedMetrics).success).toBe(true)
    expect(
      mealPlanEnhancedMetricsSchema.safeParse({
        ...enhancedMetrics,
        micronutrient_coverage: { percentage: "71" },
      }).success
    ).toBe(false)

    expect(
      mealPlanDetailWithEnhancedMetricsSchema.safeParse({
        id: "plan-1",
        title: "Weekly Plan",
        duration: "weekly",
        startDate: "2026-12-14",
        enhancedMetrics,
      }).success
    ).toBe(true)

    expect(
      mealPlanDetailWithEnhancedMetricsSchema.safeParse({
        id: "plan-1",
        title: "Weekly Plan",
        duration: "weekly",
        startDate: "2026-12-14",
        enhancedMetrics: { ...enhancedMetrics, diversity_index: "high" },
      }).success
    ).toBe(false)
  })
})
