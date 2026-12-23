// Q3 Micronutrients RDA card. Fetches GET /api/nutrition/analysis/micronutrients?days=7 and
// renders intake-vs-RDA progress bars color-coded by deficient/optimal/excess plus allergen-safe
// suggested foods for each deficient nutrient. Rendered additively inside NutritionTrackingSection.
"use client"

import { useCallback, useEffect, useState } from "react"
import axios from "axios"
import {
  AlertCircle,
  ChevronDown,
  ChevronUp,
  Leaf,
  Loader2,
  RefreshCw,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  micronutrientAnalysisResponseSchema,
  type MicronutrientAnalysisResponse,
  type MicronutrientStatus,
} from "@/lib/schemas/nutritionQualitySchema"

const MICRONUTRIENT_LOOKBACK_DAYS = 7

function resolveMicronutrientStatusClasses(status: MicronutrientStatus): {
  bar: string
  badge: string
  label: string
} {
  if (status === "deficient") {
    return {
      bar: "bg-rose-500",
      badge: "border-rose-500/30 bg-rose-500/10 text-rose-700 dark:text-rose-300",
      label: "Deficient",
    }
  }
  if (status === "excess") {
    return {
      bar: "bg-amber-500",
      badge: "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300",
      label: "Excess",
    }
  }
  return {
    bar: "bg-emerald-500",
    badge: "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
    label: "Optimal",
  }
}

function formatNutrientNumber(value: number): string {
  if (!Number.isFinite(value)) {
    return "0"
  }
  return Number.isInteger(value) ? String(value) : value.toFixed(1)
}

async function requestMicronutrientAnalysis(): Promise<MicronutrientAnalysisResponse> {
  const response = await axios.get<unknown>("/api/nutrition/analysis/micronutrients", {
    params: { days: MICRONUTRIENT_LOOKBACK_DAYS },
    withCredentials: true,
  })
  const parsed = micronutrientAnalysisResponseSchema.safeParse(response.data)
  if (!parsed.success) {
    throw new Error("Received an unexpected micronutrient response.")
  }
  return parsed.data
}

function resolveMicronutrientErrorMessage(error: unknown): string {
  if (error instanceof Error && error.message.startsWith("Received an unexpected")) {
    return error.message
  }
  return axios.isAxiosError(error) && typeof error.response?.data?.message === "string"
    ? error.response.data.message
    : "Unable to load your micronutrient analysis right now."
}

interface MicronutrientsRdaCardProps {
  refreshKey?: number
}

export function MicronutrientsRdaCard({ refreshKey = 0 }: MicronutrientsRdaCardProps) {
  const [analysis, setAnalysis] = useState<MicronutrientAnalysisResponse | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)
  const [isExpanded, setIsExpanded] = useState(true)

  const loadMicronutrientAnalysis = useCallback(async () => {
    setIsLoading(true)
    setErrorMessage(null)
    try {
      setAnalysis(await requestMicronutrientAnalysis())
    } catch (error: unknown) {
      setErrorMessage(resolveMicronutrientErrorMessage(error))
      setAnalysis(null)
    } finally {
      setIsLoading(false)
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    requestMicronutrientAnalysis()
      .then((result) => {
        if (!cancelled) {
          setAnalysis(result)
          setErrorMessage(null)
        }
      })
      .catch((error: unknown) => {
        if (!cancelled) {
          setErrorMessage(resolveMicronutrientErrorMessage(error))
          setAnalysis(null)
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
  }, [refreshKey])

  const nutrientLabelByKey = new Map(
    (analysis?.nutrients ?? []).map((nutrient) => [nutrient.key, nutrient.label])
  )
  const nutrientUnitByKey = new Map(
    (analysis?.nutrients ?? []).map((nutrient) => [nutrient.key, nutrient.unit])
  )

  return (
    <section
      aria-label="Micronutrient analysis"
      className="rounded-xl border border-border/80 bg-background/60 shadow-xs"
    >
      <button
        type="button"
        onClick={() => setIsExpanded((previous) => !previous)}
        className="flex w-full items-center justify-between gap-2 px-4 py-3 text-left"
      >
        <span className="inline-flex items-center gap-2.5 text-base font-semibold text-balance text-foreground">
          <span className="rounded-md bg-primary/10 p-1.5 text-primary">
            <Leaf className="size-4" />
          </span>
          Micronutrients &amp; RDA ({MICRONUTRIENT_LOOKBACK_DAYS}-day average)
        </span>
        <span className="inline-flex items-center gap-2">
          {analysis && (
            <span className="inline-flex min-h-6 items-center rounded-full bg-primary/10 px-2.5 py-0.5 text-xs font-medium text-primary">
              {formatNutrientNumber(analysis.coveragePercentage)}% coverage
            </span>
          )}
          {isExpanded ? (
            <ChevronUp className="size-4 text-muted-foreground" />
          ) : (
            <ChevronDown className="size-4 text-muted-foreground" />
          )}
        </span>
      </button>

      {isExpanded && (
        <div className="border-t border-border/60 px-4 py-4">
          <div className="mb-4 flex flex-wrap items-center gap-2 text-sm text-foreground/90">
            <span>Standard daily targets (RDA):</span>
            <span className="inline-flex min-h-6 items-center rounded-full border border-emerald-500/30 bg-emerald-500/10 px-2.5 py-0.5 text-xs font-medium text-emerald-700 dark:text-emerald-300">
              Optimal (70–200%)
            </span>
            <span className="inline-flex min-h-6 items-center rounded-full border border-rose-500/30 bg-rose-500/10 px-2.5 py-0.5 text-xs font-medium text-rose-700 dark:text-rose-300">
              Deficient (&lt;70%)
            </span>
            <span className="inline-flex min-h-6 items-center rounded-full border border-amber-500/30 bg-amber-500/10 px-2.5 py-0.5 text-xs font-medium text-amber-700 dark:text-amber-300">
              Excess (&gt;200%; Sodium &gt;150%)
            </span>
          </div>
          {isLoading && !analysis ? (
            <div className="flex min-h-32 items-center justify-center gap-2 rounded-lg border border-dashed border-border bg-muted/30 text-sm text-muted-foreground">
              <Loader2 className="size-4 animate-spin" />
              <span>Loading micronutrients...</span>
            </div>
          ) : errorMessage ? (
            <div className="flex flex-col items-center justify-center gap-2 rounded-lg border border-destructive/30 bg-destructive/5 p-4 text-center">
              <p className="inline-flex items-center gap-1.5 text-sm text-destructive">
                <AlertCircle className="size-4 shrink-0" />
                {errorMessage}
              </p>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => void loadMicronutrientAnalysis()}
              >
                <RefreshCw className="size-3.5" />
                Try Again
              </Button>
            </div>
          ) : analysis ? (
            <div className="flex flex-col gap-5">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
                {analysis.nutrients.map((nutrient) => {
                  const statusClasses = resolveMicronutrientStatusClasses(nutrient.status)
                  const widthPercentage = Math.min(100, Math.max(0, nutrient.percentOfRda))
                  return (
                    <div
                      key={nutrient.key}
                      className="rounded-lg border border-border/70 bg-card p-3"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-sm font-semibold text-foreground">
                          {nutrient.label}
                        </span>
                        <span
                          className={`inline-flex min-h-6 items-center rounded-full border px-2.5 py-0.5 text-xs font-medium ${statusClasses.badge}`}
                        >
                          {statusClasses.label}
                        </span>
                      </div>
                      <div className="mt-2 h-2 w-full overflow-hidden rounded-full bg-muted">
                        <div
                          className={`h-full rounded-full transition-all ${statusClasses.bar}`}
                          style={{ width: `${widthPercentage}%` }}
                        />
                      </div>
                      <div className="mt-1.5 flex items-center justify-between text-xs text-muted-foreground">
                        <span>
                          {formatNutrientNumber(nutrient.averageIntake)} /{" "}
                          {formatNutrientNumber(nutrient.recommendedDaily)} {nutrient.unit}
                        </span>
                        <span>{formatNutrientNumber(nutrient.percentOfRda)}% RDA</span>
                      </div>
                    </div>
                  )
                })}
              </div>

              <div className="rounded-lg border border-border/70 bg-card p-3">
                <h3 className="text-base font-semibold text-balance text-foreground">
                  Deficiency Recommendations &amp; Suggested Foods
                </h3>
                <p className="mt-1 text-xs text-muted-foreground">
                  All suggestions are filtered to exclude your saved allergies.
                </p>
                {analysis.suggestedFoods.length === 0 ? (
                  <p className="mt-2 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                    {analysis.deficiencies.length === 0
                      ? "No nutrient deficiencies detected for this period."
                      : "No allergen-safe food suggestions are available for your current deficiencies."}
                  </p>
                ) : (
                  <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2">
                    {analysis.suggestedFoods.map((group) => (
                      <div key={group.nutrientKey} className="rounded-md border border-border/60 p-3">
                        <p className="text-sm font-semibold text-foreground">
                          Rich in {nutrientLabelByKey.get(group.nutrientKey) ?? group.nutrientKey}
                        </p>
                        <ul className="mt-2 flex flex-col gap-2">
                          {group.foods.map((food) => (
                            <li
                              key={`${group.nutrientKey}-${food.id}`}
                              className="flex flex-wrap items-center justify-between gap-1 text-sm leading-relaxed text-foreground/90 text-pretty break-words"
                            >
                              <span className="font-medium text-foreground">
                                {food.label}{" "}
                                <span className="text-xs text-muted-foreground">
                                  ({formatNutrientNumber(food.quantity)}{" "}
                                  {food.unit === "milliliter" ? "ml" : "g"})
                                </span>
                              </span>
                              <span className="text-xs text-muted-foreground">
                                {formatNutrientNumber(food.value)}
                                {nutrientUnitByKey.get(group.nutrientKey)
                                  ? ` ${nutrientUnitByKey.get(group.nutrientKey)}`
                                  : ""}{" "}
                                per serving
                              </span>
                            </li>
                          ))}
                        </ul>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </div>
          ) : null}
        </div>
      )}
    </section>
  )
}
