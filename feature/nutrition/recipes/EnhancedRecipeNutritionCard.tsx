// Q5 Collapsible enhanced nutrition card for a recipe detail page. Displays glycemic index,
// nutrient density score, satiety index, processing level, antioxidant profile, and environmental
// impact from the recipe's enhanced_nutrition payload.
"use client"

import { useState } from "react"
import { ChevronDown, ChevronUp, Gauge, Leaf } from "lucide-react"

import { recipeEnhancedNutritionSchema } from "@/lib/schemas/nutritionQualitySchema"
import type { EnhancedNutrition } from "@/lib/schemas/nutritionRecipeSchema"

export interface EnhancedRecipeNutritionCardProps {
  enhancedNutrition?: EnhancedNutrition | null
}

function formatMetricValue(value: number): string {
  if (!Number.isFinite(value) || value === 0) {
    return "—"
  }
  return Number.isInteger(value) ? String(value) : value.toFixed(1)
}

function displayOrDash(value: string | undefined): string {
  const trimmed = (value ?? "").trim()
  return trimmed.length > 0 ? trimmed : "—"
}

// Classifies a glycemic index value into a plain-English range badge.
function describeGlycemicIndex(value: number): { label: string; className: string } | null {
  if (!Number.isFinite(value) || value <= 0) {
    return null
  }
  if (value <= 55) {
    return {
      label: "Low GI — steady energy",
      className: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
    }
  }
  if (value <= 69) {
    return {
      label: "Medium GI",
      className: "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300",
    }
  }
  return {
    label: "High GI",
    className: "border-rose-500/30 bg-rose-500/10 text-rose-700 dark:text-rose-300",
  }
}

export function EnhancedRecipeNutritionCard({
  enhancedNutrition,
}: EnhancedRecipeNutritionCardProps) {
  const [isExpanded, setIsExpanded] = useState(false)

  const parsed = recipeEnhancedNutritionSchema.safeParse(enhancedNutrition ?? {})
  if (!parsed.success) {
    return null
  }
  const metrics = parsed.data
  const antioxidant = metrics.antioxidant_profile
  const environmental = metrics.environmental_impact
  const glycemicBadge = describeGlycemicIndex(metrics.glycemic_index)

  return (
    <section className="rounded-2xl border border-border/80 bg-card shadow-sm">
      <button
        type="button"
        onClick={() => setIsExpanded((previous) => !previous)}
        className="flex w-full items-center justify-between gap-2 px-6 py-4 text-left"
        aria-expanded={isExpanded}
      >
        <span className="inline-flex items-center gap-2.5 text-xl font-bold tracking-tight text-balance text-foreground">
          <span className="rounded-lg bg-primary/10 p-1.5 text-primary">
            <Leaf className="size-4" />
          </span>
          Enhanced Nutritional Data
        </span>
        {isExpanded ? (
          <ChevronUp className="size-4 text-muted-foreground" />
        ) : (
          <ChevronDown className="size-4 text-muted-foreground" />
        )}
      </button>

      {isExpanded && (
        <div className="flex flex-col gap-4 border-t border-border/60 px-6 py-4">
          <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
            Deeper nutrition and sustainability indicators showing how this recipe affects blood
            sugar, fullness, nutrient quality, and environmental footprint.
          </p>

          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <div className="rounded-xl border border-border/70 bg-background/60 p-3 text-center">
              <p className="text-xs font-medium text-muted-foreground">Glycemic Index</p>
              <p className="mt-1 text-lg font-semibold text-foreground">
                {formatMetricValue(metrics.glycemic_index)}
              </p>
              {glycemicBadge && (
                <span
                  className={`mt-1.5 inline-flex min-h-6 items-center rounded-full border px-2.5 py-0.5 text-xs font-medium ${glycemicBadge.className}`}
                >
                  {glycemicBadge.label}
                </span>
              )}
            </div>
            <div className="rounded-xl border border-border/70 bg-background/60 p-3 text-center">
              <p className="text-xs font-medium text-muted-foreground">Nutrient Density</p>
              <p className="mt-1 inline-flex items-center gap-1 text-lg font-semibold text-foreground">
                <Gauge className="size-4 text-primary" />
                {formatMetricValue(metrics.nutrient_density_score)}
                <span className="text-xs font-normal text-muted-foreground">/ 10</span>
              </p>
              <p className="mt-1 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                Vitamins &amp; minerals per calorie.
              </p>
            </div>
            <div className="rounded-xl border border-border/70 bg-background/60 p-3 text-center">
              <p className="text-xs font-medium text-muted-foreground">Satiety Index</p>
              <p className="mt-1 text-lg font-semibold text-foreground">
                {formatMetricValue(metrics.satiety_index)}
              </p>
              <p className="mt-1 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                How filling this meal is — higher keeps you fuller longer.
              </p>
            </div>
            <div className="rounded-xl border border-border/70 bg-background/60 p-3 text-center">
              <p className="text-xs font-medium text-muted-foreground">Processing Level</p>
              <p className="mt-1 text-sm font-semibold capitalize text-foreground">
                {displayOrDash(metrics.processing_level)}
              </p>
            </div>
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div className="rounded-xl border border-border/70 bg-background/60 p-3">
              <p className="text-base font-semibold text-balance text-foreground">
                Antioxidant Profile
              </p>
              <p className="mt-1 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                Natural plant compounds that help protect cells from oxidative stress.
              </p>
              <dl className="mt-2 grid grid-cols-3 gap-2 text-sm leading-relaxed">
                <div>
                  <dt className="text-foreground/90">Polyphenols</dt>
                  <dd className="mt-0.5 font-medium capitalize text-foreground">
                    {displayOrDash(antioxidant?.polyphenols)}
                  </dd>
                </div>
                <div>
                  <dt className="text-foreground/90">Flavonoids</dt>
                  <dd className="mt-0.5 font-medium capitalize text-foreground">
                    {displayOrDash(antioxidant?.flavonoids)}
                  </dd>
                </div>
                <div>
                  <dt className="text-foreground/90">Carotenoids</dt>
                  <dd className="mt-0.5 font-medium capitalize text-foreground">
                    {displayOrDash(antioxidant?.carotenoids)}
                  </dd>
                </div>
              </dl>
            </div>

            <div className="rounded-xl border border-border/70 bg-background/60 p-3">
              <p className="text-base font-semibold text-balance text-foreground">
                Environmental Impact
              </p>
              <p className="mt-1 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                Estimated carbon and water footprint per serving.
              </p>
              <dl className="mt-2 grid grid-cols-2 gap-2 text-sm leading-relaxed">
                <div>
                  <dt className="text-foreground/90">Carbon Footprint</dt>
                  <dd className="mt-0.5 font-medium capitalize text-foreground">
                    {displayOrDash(environmental?.carbon_footprint)}
                  </dd>
                </div>
                <div>
                  <dt className="text-foreground/90">Water Usage</dt>
                  <dd className="mt-0.5 font-medium capitalize text-foreground">
                    {displayOrDash(environmental?.water_usage)}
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
