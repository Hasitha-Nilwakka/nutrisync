// AiNutritionInsightsCard calls POST /api/nutrition/analysis/insights with a 7d / 14d / 30d
// window selector and Refresh button, rendering the Highlights Summary (achievements,
// concerns, macro balance) and all 5 Improvement Suggestion categories plus fallback status.
"use client"

import { useCallback, useEffect, useState } from "react"
import axios from "axios"
import {
  AlertTriangle,
  CheckCircle2,
  Clock,
  Leaf,
  ListChecks,
  Loader2,
  RefreshCw,
  Scale,
  Sparkles,
  Utensils,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  getStatusColorClasses,
  type NutritionInsights,
  type NutritionStatusColor,
  nutritionInsightsSchema,
} from "@/lib/schemas/nutritionAnalysisSchema"

type InsightsWindowDays = 7 | 14 | 30

const INSIGHTS_WINDOW_OPTIONS: InsightsWindowDays[] = [7, 14, 30]

// Calls the Go insights proxy and Zod-validates the camelCase nutrition insights response.
async function requestNutritionInsights(days: InsightsWindowDays): Promise<NutritionInsights> {
  const response = await axios.post<unknown>(
    "/api/nutrition/analysis/insights",
    { days },
    { withCredentials: true }
  )
  const parsed = nutritionInsightsSchema.safeParse(response.data)
  if (!parsed.success) {
    throw new Error("Received an unexpected nutrition insights response.")
  }
  return parsed.data
}

// Maps the raw status color to a plain-English calorie goal alignment label.
function describeOverallStatus(statusColor: NutritionStatusColor): string {
  if (statusColor === "green") {
    return "On Track (±10% of goal)"
  }
  if (statusColor === "yellow") {
    return "Slightly Off Target (±10–20%)"
  }
  return "Off Target (>20% from goal)"
}

// Extracts a user-safe error message from a failed nutrition insights request.
function resolveInsightsErrorMessage(error: unknown): string {
  if (error instanceof Error && error.message.startsWith("Received an unexpected")) {
    return error.message
  }
  return axios.isAxiosError(error) && typeof error.response?.data?.message === "string"
    ? error.response.data.message
    : "Unable to load AI nutrition insights right now."
}

interface SuggestionCategory {
  key: string
  title: string
  icon: typeof Utensils
  items: string[]
}

// Renders one bulleted suggestion category card. Returns null when there are no items.
function renderSuggestionCategory(category: SuggestionCategory) {
  if (category.items.length === 0) {
    return null
  }
  const Icon = category.icon
  return (
    <div
      key={category.key}
      className="rounded-xl border border-border/80 bg-background/70 p-4"
    >
      <p className="flex items-center gap-2 text-sm font-semibold text-foreground">
        <span className="rounded-md bg-primary/10 p-1.5 text-primary">
          <Icon className="size-4" />
        </span>
        {category.title}
      </p>
      <ul className="mt-3 space-y-2 text-sm leading-relaxed text-foreground/90">
        {category.items.map((item, index) => (
          <li key={`${category.key}-${index}`} className="flex gap-2">
            <span aria-hidden="true">&bull;</span>
            <span className="max-w-[65ch] text-pretty break-words">{item}</span>
          </li>
        ))}
      </ul>
    </div>
  )
}

export function AiNutritionInsightsCard() {
  const [windowDays, setWindowDays] = useState<InsightsWindowDays>(7)
  const [insights, setInsights] = useState<NutritionInsights | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)

  const loadInsights = useCallback(async (days: InsightsWindowDays) => {
    setIsLoading(true)
    setErrorMessage(null)
    try {
      const analysis = await requestNutritionInsights(days)
      setInsights(analysis)
    } catch (error) {
      setErrorMessage(resolveInsightsErrorMessage(error))
      setInsights(null)
    } finally {
      setIsLoading(false)
    }
  }, [])

  useEffect(() => {
    let cancelled = false

    requestNutritionInsights(windowDays)
      .then((analysis) => {
        if (!cancelled) {
          setInsights(analysis)
          setErrorMessage(null)
        }
      })
      .catch((error: unknown) => {
        if (!cancelled) {
          setErrorMessage(resolveInsightsErrorMessage(error))
          setInsights(null)
        }
      })
      .finally(() => {
        if (!cancelled) {
          setIsLoading(false)
        }
      })

    return () => {
      cancelled = true
    }
  }, [windowDays])

  const handleSelectWindow = (days: InsightsWindowDays) => {
    if (days === windowDays) {
      return
    }
    setWindowDays(days)
    setIsLoading(true)
    setErrorMessage(null)
  }

  const suggestionCategories: SuggestionCategory[] = insights
    ? [
        {
          key: "foodRecommendations",
          title: "Food Recommendations",
          icon: Leaf,
          items: insights.improvementSuggestions.foodRecommendations,
        },
        {
          key: "mealTimingAdjustments",
          title: "Meal Timing Adjustments",
          icon: Clock,
          items: insights.improvementSuggestions.mealTimingAdjustments,
        },
        {
          key: "portionSizeModifications",
          title: "Portion Size Modifications",
          icon: Scale,
          items: insights.improvementSuggestions.portionSizeModifications,
        },
        {
          key: "alternativeIngredients",
          title: "Alternative Ingredients",
          icon: Utensils,
          items: insights.improvementSuggestions.alternativeIngredients,
        },
        {
          key: "weeklyPlanOptimizations",
          title: "Weekly Plan Optimizations",
          icon: ListChecks,
          items: insights.improvementSuggestions.weeklyPlanOptimizations,
        },
      ]
    : []

  return (
    <section className="flex flex-col gap-4 rounded-2xl border border-border/80 bg-card p-6 shadow-sm">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2.5 text-xl font-bold tracking-tight text-balance">
            <span className="rounded-lg bg-primary/10 p-1.5 text-primary">
              <Sparkles className="size-4" />
            </span>
            AI Nutrition Insights
          </h2>
          <p className="mt-1 text-sm text-muted-foreground">
            Highlights and improvement suggestions based on your logged meals.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <div className="flex rounded-full border border-border p-0.5" role="group" aria-label="Select insights window">
            {INSIGHTS_WINDOW_OPTIONS.map((days) => (
              <button
                key={days}
                type="button"
                onClick={() => handleSelectWindow(days)}
                className={`inline-flex min-h-7 items-center rounded-full px-3 py-1 text-xs font-medium transition-colors ${
                  windowDays === days
                    ? "bg-primary text-primary-foreground"
                    : "text-muted-foreground hover:text-foreground"
                }`}
              >
                {days}d
              </button>
            ))}
          </div>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={isLoading}
            onClick={() => void loadInsights(windowDays)}
          >
            {isLoading ? <Loader2 className="size-3.5 animate-spin" /> : <RefreshCw className="size-3.5" />}
            <span>Refresh</span>
          </Button>
        </div>
      </div>

      {isLoading && !insights ? (
        <div className="flex min-h-36 items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/30 text-sm text-muted-foreground">
          <Loader2 className="size-4 animate-spin" />
          <span>Analyzing your nutrition logs...</span>
        </div>
      ) : errorMessage ? (
        <div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-center">
          <p className="text-sm text-destructive">{errorMessage}</p>
          <Button type="button" variant="outline" size="sm" onClick={() => void loadInsights(windowDays)}>
            Try Again
          </Button>
        </div>
      ) : insights ? (
        <>
          <div className="flex flex-wrap items-center gap-2">
            <span
              className={`inline-flex min-h-7 items-center rounded-full border px-3 py-1 text-xs font-medium ${getStatusColorClasses(insights.overallStatusColor)}`}
            >
              {describeOverallStatus(insights.overallStatusColor)}
            </span>
            <span className="inline-flex min-h-7 items-center rounded-full border px-3 py-1 text-sm text-muted-foreground">
              Last {insights.periodDays} days &middot; avg {Math.round(insights.averageCalories)} kcal/day
            </span>
            <span className="inline-flex min-h-7 items-center rounded-full border px-3 py-1 text-sm text-muted-foreground">
              Model: {insights.modelUsed}
            </span>
            {insights.fallbackUsed && (
              <span className="inline-flex min-h-7 items-center gap-1 rounded-full border border-amber-500/30 bg-amber-500/10 px-3 py-1 text-xs font-medium text-amber-700 dark:text-amber-300">
                <AlertTriangle className="size-3.5" />
                Deterministic fallback
              </span>
            )}
          </div>

          {insights.fallbackUsed && insights.fallbackReason && (
            <p className="rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm leading-relaxed text-pretty text-amber-700 dark:text-amber-300">
              {insights.fallbackReason}
            </p>
          )}

          <div className="rounded-xl border p-4">
            <p className="text-base font-semibold text-balance">Highlights Summary</p>
            <div className="mt-3 grid gap-4 md:grid-cols-2">
              <div className="rounded-xl border border-emerald-500/25 bg-emerald-500/[0.04] p-4">
                <p className="flex items-center gap-2 text-sm font-semibold text-emerald-700 dark:text-emerald-300">
                  <CheckCircle2 className="size-4" />
                  Achievements
                </p>
                {insights.highlightsSummary.achievements.length === 0 ? (
                  <p className="mt-2 text-sm text-muted-foreground">No achievements recorded yet.</p>
                ) : (
                  <ul className="mt-3 space-y-2 text-sm leading-relaxed text-foreground/90">
                    {insights.highlightsSummary.achievements.map((item, index) => (
                      <li key={`achievement-${index}`} className="flex gap-2">
                        <span aria-hidden="true">&bull;</span>
                        <span className="max-w-[65ch] text-pretty break-words">{item}</span>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
              <div className="rounded-xl border border-rose-500/25 bg-rose-500/[0.04] p-4">
                <p className="flex items-center gap-2 text-sm font-semibold text-rose-700 dark:text-rose-300">
                  <AlertTriangle className="size-4" />
                  Concerns
                </p>
                {insights.highlightsSummary.concerns.length === 0 ? (
                  <p className="mt-2 text-sm text-muted-foreground">No concerns flagged.</p>
                ) : (
                  <ul className="mt-3 space-y-2 text-sm leading-relaxed text-foreground/90">
                    {insights.highlightsSummary.concerns.map((item, index) => (
                      <li key={`concern-${index}`} className="flex gap-2">
                        <span aria-hidden="true">&bull;</span>
                        <span className="max-w-[65ch] text-pretty break-words">{item}</span>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            </div>
            <div className="mt-4 rounded-xl border border-primary/20 border-l-4 border-l-primary bg-primary/[0.04] p-4 text-sm leading-relaxed text-foreground text-pretty">
              <span className="font-semibold text-foreground">Macro balance: </span>
              {insights.highlightsSummary.macroBalanceAnalysis || "No macro balance summary available."}
            </div>
          </div>

          <div>
            <div className="mb-3">
              <p className="text-base font-semibold text-balance">Actionable Improvement Suggestions</p>
              <p className="text-sm text-muted-foreground">
                Practical adjustments to help you hit your nutrition goals.
              </p>
            </div>
            <div className="grid gap-4 md:grid-cols-2">
              {suggestionCategories.map((category) => renderSuggestionCategory(category))}
            </div>
          </div>
        </>
      ) : null}
    </section>
  )
}
