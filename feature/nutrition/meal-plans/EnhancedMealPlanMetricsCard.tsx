// Q5 Collapsible enhanced meal-plan metrics card. Displays nutritional balance score, diversity
// index, micronutrient coverage, weekly trends, and sustainability metrics from the meal plan
// detail response's enhancedMetrics payload.
"use client"

import { useState } from "react"
import { BarChart3, ChevronDown, ChevronUp, Leaf } from "lucide-react"

import {
  mealPlanEnhancedMetricsSchema,
  type MealPlanEnhancedMetrics,
} from "@/lib/schemas/nutritionQualitySchema"

export interface EnhancedMealPlanMetricsCardProps {
  enhancedMetrics?: MealPlanEnhancedMetrics | null
}

function formatMetricScore(value: number): string {
  if (!Number.isFinite(value)) {
    return "0"
  }
  return Number.isInteger(value) ? String(value) : value.toFixed(1)
}

function displayOrDash(value: string): string {
  const trimmed = value.trim()
  return trimmed.length > 0 ? trimmed : "—"
}

const MICRONUTRIENT_KEY_LABELS: Record<string, string> = {
  vitamin_d_mcg: "Vitamin D",
  vitamin_b12_mcg: "Vitamin B12",
  vitamin_c_mg: "Vitamin C",
  iron_mg: "Iron",
  calcium_mg: "Calcium",
  magnesium_mg: "Magnesium",
  potassium_mg: "Potassium",
  fiber_g: "Dietary Fiber",
  sodium_mg: "Sodium",
}

// Maps raw micronutrient keys (e.g. vitamin_d_mcg) to clean human-readable nutrient names.
function formatMicronutrientName(rawKey: string): string {
  const normalized = rawKey.trim().toLowerCase()
  if (MICRONUTRIENT_KEY_LABELS[normalized]) {
    return MICRONUTRIENT_KEY_LABELS[normalized]
  }
  const withoutUnit = normalized.replace(/_(mcg|mg|g|iu)$/, "")
  return withoutUnit
    .split("_")
    .filter((part) => part.length > 0)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(" ") || rawKey
}

function formatMicronutrientList(keys: string[]): string {
  if (keys.length === 0) {
    return "None"
  }
  return keys.map(formatMicronutrientName).join(", ")
}

export function EnhancedMealPlanMetricsCard({
  enhancedMetrics,
}: EnhancedMealPlanMetricsCardProps) {
  const [isExpanded, setIsExpanded] = useState(false)

  if (!enhancedMetrics) {
    return null
  }
  const parsed = mealPlanEnhancedMetricsSchema.safeParse(enhancedMetrics)
  if (!parsed.success) {
    return null
  }
  const metrics = parsed.data

  return (
    <section
      aria-label="Enhanced meal plan metrics"
      className="rounded-2xl border border-border/80 bg-card shadow-sm"
    >
      <button
        type="button"
        onClick={() => setIsExpanded((previous) => !previous)}
        className="flex w-full items-center justify-between gap-2 px-4 py-3 text-left"
        aria-expanded={isExpanded}
      >
        <span className="inline-flex items-center gap-2.5 text-xl font-bold tracking-tight text-balance text-foreground">
          <span className="rounded-lg bg-primary/10 p-1.5 text-primary">
            <BarChart3 className="size-4" />
          </span>
          Enhanced Plan Metrics
        </span>
        <span className="inline-flex items-center gap-2">
          <span className="hidden rounded-full bg-primary/10 px-2 py-0.5 text-xs font-medium text-primary sm:inline">
            Balance {formatMetricScore(metrics.nutritional_balance_score)}
          </span>
          {isExpanded ? (
            <ChevronUp className="size-4 text-muted-foreground" />
          ) : (
            <ChevronDown className="size-4 text-muted-foreground" />
          )}
        </span>
      </button>

      {isExpanded && (
        <div className="flex flex-col gap-4 border-t border-border/60 px-4 py-4">
          <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
            A nutrition and sustainability scorecard comparing this meal plan&apos;s daily averages
            against balanced macro targets and standard daily recommended values (RDA).
          </p>

          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <div className="rounded-xl border border-border/70 bg-background/60 p-3 text-center">
              <p className="text-xs font-medium text-muted-foreground">Nutritional Balance</p>
              <p className="mt-1 text-lg font-semibold text-foreground">
                {formatMetricScore(metrics.nutritional_balance_score)}
                <span className="ml-0.5 text-xs font-normal text-muted-foreground"> / 10</span>
              </p>
              <p className="mt-1 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                How closely daily calories and macros match balanced targets.
              </p>
            </div>
            <div className="rounded-xl border border-border/70 bg-background/60 p-3 text-center">
              <p className="text-xs font-medium text-muted-foreground">Diversity Index</p>
              <p className="mt-1 text-lg font-semibold text-foreground">
                {formatMetricScore(metrics.diversity_index)}
                <span className="ml-0.5 text-xs font-normal text-muted-foreground"> / 10</span>
              </p>
              <p className="mt-1 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                Variety of foods and food groups across the plan.
              </p>
            </div>
            <div className="rounded-xl border border-border/70 bg-background/60 p-3 text-center">
              <p className="text-xs font-medium text-muted-foreground">Micronutrient Coverage</p>
              <p className="mt-1 text-lg font-semibold text-foreground">
                {metrics.micronutrient_coverage.percentage}%
              </p>
              <p className="mt-1 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                Share of key vitamins and minerals meeting daily RDA targets.
              </p>
            </div>
            <div className="rounded-xl border border-border/70 bg-background/60 p-3 text-center">
              <p className="text-xs font-medium text-muted-foreground">Seasonal Produce</p>
              <p className="mt-1 text-lg font-semibold text-foreground">
                {metrics.sustainability_metrics.seasonal_ingredient_percentage}%
              </p>
              <p className="mt-1 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                Percentage of ingredients in season for fresher, lower-impact meals.
              </p>
            </div>
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
            <div className="rounded-xl border border-border/70 bg-background/60 p-3">
              <p className="text-base font-semibold text-balance text-foreground">
                Micronutrient Coverage
              </p>
              <p className="mt-1 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                Which vitamins and minerals fall short of or exceed daily RDA targets.
              </p>
              <p className="mt-2 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                <span className="font-medium text-foreground">
                  Below daily recommended intake (&lt;70% RDA):
                </span>{" "}
                {formatMicronutrientList(metrics.micronutrient_coverage.deficiencies)}
              </p>
              <p className="mt-2 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                <span className="font-medium text-foreground">
                  Above daily recommended intake (&gt;200% RDA; Sodium &gt;150%):
                </span>{" "}
                {formatMicronutrientList(metrics.micronutrient_coverage.excess)}{" "}
                <span className="text-foreground/90">
                  — compared to standard daily recommended values for this meal plan.
                </span>
              </p>
            </div>

            <div className="rounded-xl border border-border/70 bg-background/60 p-3">
              <p className="text-base font-semibold text-balance text-foreground">
                Weekly Trends
              </p>
              <p className="mt-1 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                Consistency of protein, fiber, and sugar across the week.
              </p>
              <dl className="mt-2 flex flex-col gap-1.5 text-sm leading-relaxed">
                <div className="flex justify-between gap-2">
                  <dt className="text-foreground/90">Protein consistency</dt>
                  <dd className="font-medium capitalize text-foreground">
                    {displayOrDash(metrics.weekly_trends.protein_consistency)}
                  </dd>
                </div>
                <div className="flex justify-between gap-2">
                  <dt className="text-foreground/90">Fiber trend</dt>
                  <dd className="font-medium capitalize text-foreground">
                    {displayOrDash(metrics.weekly_trends.fiber_trend)}
                  </dd>
                </div>
                <div className="flex justify-between gap-2">
                  <dt className="text-foreground/90">Sugar trend</dt>
                  <dd className="font-medium capitalize text-foreground">
                    {displayOrDash(metrics.weekly_trends.sugar_trend)}
                  </dd>
                </div>
              </dl>
            </div>

            <div className="rounded-xl border border-border/70 bg-background/60 p-3">
              <p className="inline-flex items-center gap-1.5 text-base font-semibold text-balance text-foreground">
                <Leaf className="size-4 text-emerald-600 dark:text-emerald-400" />
                Sustainability
              </p>
              <p className="mt-1 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                Plant-forward choices and seasonal ingredients for a lower footprint.
              </p>
              <dl className="mt-2 flex flex-col gap-1.5 text-sm leading-relaxed">
                <div className="flex justify-between gap-2">
                  <dt className="text-foreground/90">Plant-to-animal ratio</dt>
                  <dd className="font-medium text-foreground">
                    {formatMetricScore(metrics.sustainability_metrics.plant_to_animal_ratio)}:1
                  </dd>
                </div>
                <div className="flex justify-between gap-2">
                  <dt className="text-foreground/90">Seasonal ingredients</dt>
                  <dd className="font-medium text-foreground">
                    {metrics.sustainability_metrics.seasonal_ingredient_percentage}%
                  </dd>
                </div>
              </dl>
            </div>
          </div>
        </div>
      )}
    </section>
  )
}
