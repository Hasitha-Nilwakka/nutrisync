// CalorieDeficitTrendChart renders a 3-mode nutrition analysis panel for Daily,
// Weekly (7d), and Monthly (30d) views. Daily mode compares today's calories and macros
// against 100% of the daily goals and summarizes logged meals. Weekly and Monthly modes
// render a Recharts v3 LineChart of daily deficitOrSurplus (kcal) from
// GET /api/nutrition/analysis/range, with a ReferenceLine at y=0. All modes share the
// intake vs. target, deficit/surplus, status, and macro comparison cards.
"use client"

import { useCallback, useEffect, useRef, useState, type ReactNode } from "react"
import axios from "axios"
import { Loader2, RefreshCw, TrendingDown } from "lucide-react"
import {
  CartesianGrid,
  Line,
  LineChart,
  ReferenceLine,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts"
import type { TooltipContentProps } from "recharts"

import { Button } from "@/components/ui/button"
import {
  type DailyNutritionAnalysis,
  NUTRITION_MEAL_TYPE_LABELS,
  type NutritionDailyTrendPoint,
  type NutritionRangeAnalysis,
  type NutritionStatusColor,
  dailyNutritionAnalysisSchema,
  getStatusColorClasses,
  nutritionRangeAnalysisSchema,
} from "@/lib/schemas/nutritionAnalysisSchema"

type AnalysisMode = "daily" | "weekly" | "monthly"
type RangePeriodDays = 7 | 30

const DEFAULT_ANALYSIS_MODE: AnalysisMode = "weekly"

const ANALYSIS_MODE_OPTIONS: Array<{ mode: AnalysisMode; label: string }> = [
  { mode: "daily", label: "Daily" },
  { mode: "weekly", label: "Weekly (7d)" },
  { mode: "monthly", label: "Monthly (30d)" },
]

const STATUS_LABELS: Record<NutritionStatusColor, string> = {
  green: "On Track",
  yellow: "Slightly Off Target",
  red: "Off Target",
}

const STATUS_THRESHOLD_LABELS: Record<NutritionStatusColor, string> = {
  green: "Within ±10% of goal",
  yellow: "10–20% from goal",
  red: "More than 20% from goal",
}

interface MacroProgressItem {
  key: "protein" | "carbs" | "fats"
  label: string
  value: number
  target: number
  percent: number
  barClass: string
}

interface DailyIntakeProgressRow {
  key: "calories" | "protein" | "carbs" | "fats"
  label: string
  value: number
  target: number
  percent: number
  unit: "kcal" | "g"
  barClass: string
}

// Returns the current UTC date formatted as ISO 8601 YYYY-MM-DD.
function getTodayUTCDateString(): string {
  return new Date().toISOString().slice(0, 10)
}

// Returns the ISO start date for a lookback window ending today (inclusive), in UTC.
function getRangeStartDateString(periodDays: RangePeriodDays): string {
  const now = new Date()
  const todayUTC = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate()))
  todayUTC.setUTCDate(todayUTC.getUTCDate() - (periodDays - 1))
  return todayUTC.toISOString().slice(0, 10)
}

// Maps a range-based view mode to its lookback window length, returning null for Daily.
function getRangePeriodDaysForMode(mode: AnalysisMode): RangePeriodDays | null {
  if (mode === "weekly") {
    return 7
  }
  if (mode === "monthly") {
    return 30
  }
  return null
}

// Fetches and Zod-validates today's daily nutrition analysis.
async function requestDailyAnalysis(): Promise<DailyNutritionAnalysis> {
  const response = await axios.get<unknown>("/api/nutrition/analysis/daily", {
    params: { date: getTodayUTCDateString() },
    withCredentials: true,
  })
  const parsed = dailyNutritionAnalysisSchema.safeParse(response.data)
  if (!parsed.success) {
    throw new Error("Received an unexpected daily nutrition response.")
  }
  return parsed.data
}

// Fetches and Zod-validates range analysis for a lookback window ending today (UTC).
async function requestRangeAnalysis(periodDays: RangePeriodDays): Promise<NutritionRangeAnalysis> {
  const startDate = getRangeStartDateString(periodDays)
  const endDate = getTodayUTCDateString()
  // The Go range handler currently reads `start`/`end`, so use those keys to honor the window.
  const response = await axios.get<unknown>("/api/nutrition/analysis/range", {
    params: { start: startDate, end: endDate },
    withCredentials: true,
  })
  const parsed = nutritionRangeAnalysisSchema.safeParse(response.data)
  if (!parsed.success) {
    throw new Error("Received an unexpected nutrition range response.")
  }
  return parsed.data
}

type AnalysisRequestResult =
  | { mode: "daily"; daily: DailyNutritionAnalysis }
  | { mode: "weekly" | "monthly"; range: NutritionRangeAnalysis }

// Fetches the response matching the active mode from its corresponding API endpoint.
async function requestAnalysisForMode(mode: AnalysisMode): Promise<AnalysisRequestResult> {
  if (mode === "daily") {
    return { mode: "daily", daily: await requestDailyAnalysis() }
  }
  const periodDays: RangePeriodDays = mode === "weekly" ? 7 : 30
  return { mode, range: await requestRangeAnalysis(periodDays) }
}

// Extracts a user-safe error message from a failed nutrition analysis request.
function resolveAnalysisErrorMessage(error: unknown): string {
  if (error instanceof Error && error.message.startsWith("Received an unexpected")) {
    return error.message
  }
  if (axios.isAxiosError(error)) {
    const responseError = error.response?.data?.error
    if (typeof responseError === "string" && responseError.trim().length > 0) {
      return responseError
    }
    const responseMessage = error.response?.data?.message
    if (typeof responseMessage === "string" && responseMessage.trim().length > 0) {
      return responseMessage
    }
  }
  return "Unable to load your calorie analysis right now."
}

// Formats an ISO date string as a compact MM/DD axis label.
function formatShortDateLabel(dateText: string): string {
  const parts = dateText.split("-")
  if (parts.length !== 3) {
    return dateText
  }
  return `${parts[1]}/${parts[2]}`
}

// Formats a signed calorie value with an explicit plus or minus sign.
function formatSignedCalories(value: number): string {
  const rounded = Math.round(value)
  if (rounded > 0) {
    return `+${rounded} kcal`
  }
  return `${rounded} kcal`
}

// Computes a rounded value-vs-target percentage, returning 0 when target is not positive.
function computeTargetPercent(value: number, target: number): number {
  if (target <= 0) {
    return 0
  }
  return Math.round((value / target) * 100)
}

// Clamps a percentage to the 0-100 visual fill range used by progress bars.
function clampProgressBarWidth(percent: number): number {
  return Math.max(0, Math.min(100, percent))
}

// Builds the three macro comparison rows shared by Daily, Weekly, and Monthly views.
function buildMacroProgressItems(
  macroValues: { protein: number; carbs: number; fats: number },
  macroTargets: { protein: number; carbs: number; fats: number },
  targetPercentages?: { protein: number; carbs: number; fats: number }
): MacroProgressItem[] {
  return [
    {
      key: "protein",
      label: "Protein",
      value: macroValues.protein,
      target: macroTargets.protein,
      percent:
        targetPercentages?.protein ?? computeTargetPercent(macroValues.protein, macroTargets.protein),
      barClass: "bg-sky-500",
    },
    {
      key: "carbs",
      label: "Carbs",
      value: macroValues.carbs,
      target: macroTargets.carbs,
      percent:
        targetPercentages?.carbs ?? computeTargetPercent(macroValues.carbs, macroTargets.carbs),
      barClass: "bg-amber-500",
    },
    {
      key: "fats",
      label: "Fats",
      value: macroValues.fats,
      target: macroTargets.fats,
      percent: targetPercentages?.fats ?? computeTargetPercent(macroValues.fats, macroTargets.fats),
      barClass: "bg-rose-500",
    },
  ]
}

// Returns a readable meal type label, falling back to the raw API value when unknown.
function formatMealTypeLabel(mealType: string): string {
  if (Object.prototype.hasOwnProperty.call(NUTRITION_MEAL_TYPE_LABELS, mealType)) {
    return NUTRITION_MEAL_TYPE_LABELS[mealType as keyof typeof NUTRITION_MEAL_TYPE_LABELS]
  }
  return mealType
}

// Returns a concise description of the comparison basis for the active mode.
function getComparisonBasisLabel(mode: AnalysisMode): string {
  if (mode === "daily") {
    return "Today"
  }
  return mode === "weekly" ? "7-day average" : "30-day average"
}

// Renders a compact HTML tooltip for a hovered daily deficit/surplus point.
function renderTrendTooltip(props: TooltipContentProps): ReactNode {
  if (!props.active || !props.payload || props.payload.length === 0) {
    return null
  }
  const point = props.payload[0]?.payload as NutritionDailyTrendPoint | undefined
  if (!point) {
    return null
  }
  return (
    <div className="rounded-lg border border-border bg-popover px-3 py-2 text-xs shadow-md">
      <p className="font-semibold text-popover-foreground">{point.date}</p>
      <p className="text-muted-foreground">
        {Math.round(point.calories)} / {Math.round(point.calorieTarget)} kcal
      </p>
      <p className="text-muted-foreground">{formatSignedCalories(point.deficitOrSurplus)}</p>
    </div>
  )
}

// Renders Daily mode's calorie and macro progress bars against 100% of the daily goals.
function DailyIntakeProgressPanel({ daily }: { daily: DailyNutritionAnalysis }) {
  const macroItems = buildMacroProgressItems(daily.totals, daily.targets, daily.targetPercentages)
  const intakeProgressRows: DailyIntakeProgressRow[] = [
    {
      key: "calories",
      label: "Calories",
      value: daily.totals.calories,
      target: daily.targets.calories,
      percent: daily.targetPercentages.calories,
      unit: "kcal",
      barClass: "bg-primary",
    },
    ...macroItems.map((macro) => ({
      key: macro.key,
      label: macro.label,
      value: macro.value,
      target: macro.target,
      percent: macro.percent,
      unit: "g" as const,
      barClass: macro.barClass,
    })),
  ]

  return (
    <div className="flex flex-col gap-4 rounded-xl border p-4">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <div>
          <h4 className="text-sm font-semibold text-foreground">Today&apos;s Intake vs. Daily Goal</h4>
          <p className="mt-0.5 text-xs text-muted-foreground">
            {daily.date} &middot; each bar reaches 100% at your daily target
          </p>
        </div>
      </div>

      <div className="space-y-3">
        {intakeProgressRows.map((row) => {
          const percent = Math.round(row.percent)
          const barWidth = clampProgressBarWidth(row.percent)
          return (
            <div key={row.key}>
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <span className="text-sm font-medium text-foreground">{row.label}</span>
                <span className="text-xs tabular-nums text-muted-foreground">
                  {row.unit === "kcal"
                    ? `${Math.round(row.value)} / ${Math.round(row.target)} kcal`
                    : `${Math.round(row.value)}g / ${Math.round(row.target)}g`}{" "}
                  ({percent}% of goal)
                </span>
              </div>
              <div
                className="mt-1.5 h-2.5 w-full overflow-hidden rounded-full bg-muted"
                role="progressbar"
                aria-label={`${row.label} compared with daily goal`}
                aria-valuemin={0}
                aria-valuemax={100}
                aria-valuenow={barWidth}
              >
                <div
                  className={`h-full rounded-full transition-all ${row.barClass}`}
                  style={{ width: `${barWidth}%` }}
                />
              </div>
            </div>
          )
        })}
      </div>

      <div className="space-y-2">
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <h4 className="text-sm font-semibold text-foreground">Today&apos;s Logged Meals</h4>
          <span className="text-xs text-muted-foreground">
            {daily.meals.length} {daily.meals.length === 1 ? "meal" : "meals"} logged
          </span>
        </div>
        {daily.meals.length === 0 ? (
          <p className="rounded-lg border border-dashed px-3 py-4 text-center text-sm text-muted-foreground">
            No meals logged yet today.
          </p>
        ) : (
          <ul className="divide-y divide-border rounded-lg border">
            {daily.meals.map((meal) => (
              <li
                key={meal.id}
                className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5"
              >
                <div className="min-w-0">
                  <p className="truncate text-sm font-medium text-foreground">
                    {meal.title || "Meal"}{" "}
                    <span className="rounded-full border px-2 py-0.5 text-[11px] font-medium text-muted-foreground">
                      {formatMealTypeLabel(meal.mealType)}
                    </span>
                  </p>
                  <p className="mt-0.5 text-xs tabular-nums text-muted-foreground">
                    P {Math.round(meal.protein)}g &middot; C {Math.round(meal.carbs)}g &middot; F{" "}
                    {Math.round(meal.fats)}g &middot; {Math.round(meal.percentOfDailyTarget)}% of
                    daily calories
                  </p>
                </div>
                <span className="text-sm font-semibold tabular-nums text-foreground">
                  {Math.round(meal.calories)} kcal
                </span>
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  )
}

// Renders the Recharts deficit/surplus trend line for Weekly (7d) and Monthly (30d) modes.
function RangeCalorieTrendChart({
  rangeAnalysis,
  periodDays,
}: {
  rangeAnalysis: NutritionRangeAnalysis
  periodDays: RangePeriodDays
}) {
  return (
    <div
      className="h-64 w-full"
      role="img"
      aria-label={`Daily calorie deficit or surplus trend for the last ${periodDays} days`}
    >
      <ResponsiveContainer width="100%" height="100%">
        <LineChart data={rangeAnalysis.dailyTrend} margin={{ top: 8, right: 12, bottom: 4, left: -8 }}>
          <CartesianGrid strokeDasharray="3 3" className="stroke-border" opacity={0.5} />
          <XAxis
            dataKey="date"
            tickFormatter={formatShortDateLabel}
            tick={{ fontSize: 11 }}
            minTickGap={18}
          />
          <YAxis tick={{ fontSize: 11 }} tickFormatter={(value: number) => `${value}`} />
          <Tooltip content={renderTrendTooltip} />
          <ReferenceLine y={0} stroke="#64748b" strokeDasharray="4 4" label={{ value: "Target", fontSize: 11 }} />
          <Line
            type="monotone"
            dataKey="deficitOrSurplus"
            name="Deficit / Surplus"
            stroke="#0ea5e9"
            strokeWidth={2}
            dot={{ r: 2.5 }}
            activeDot={{ r: 4 }}
          />
        </LineChart>
      </ResponsiveContainer>
    </div>
  )
}

interface CalorieDeficitTrendChartProps {
  refreshKey?: number
}

export function CalorieDeficitTrendChart({ refreshKey = 0 }: CalorieDeficitTrendChartProps) {
  const [analysisMode, setAnalysisMode] = useState<AnalysisMode>(DEFAULT_ANALYSIS_MODE)
  const [dailyAnalysis, setDailyAnalysis] = useState<DailyNutritionAnalysis | null>(null)
  const [rangeAnalysis, setRangeAnalysis] = useState<NutritionRangeAnalysis | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)
  const activeRequestIdRef = useRef(0)

  const loadAnalysis = useCallback(async (modeToLoad: AnalysisMode) => {
    const requestId = activeRequestIdRef.current + 1
    activeRequestIdRef.current = requestId
    setIsLoading(true)
    setErrorMessage(null)
    try {
      const result = await requestAnalysisForMode(modeToLoad)
      if (activeRequestIdRef.current !== requestId) {
        return
      }
      if (result.mode === "daily") {
        setDailyAnalysis(result.daily)
      } else {
        setRangeAnalysis(result.range)
      }
      setErrorMessage(null)
    } catch (error) {
      if (activeRequestIdRef.current !== requestId) {
        return
      }
      setErrorMessage(resolveAnalysisErrorMessage(error))
      if (modeToLoad === "daily") {
        setDailyAnalysis(null)
      } else {
        setRangeAnalysis(null)
      }
    } finally {
      if (activeRequestIdRef.current === requestId) {
        setIsLoading(false)
      }
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    const requestId = activeRequestIdRef.current + 1
    activeRequestIdRef.current = requestId

    requestAnalysisForMode(analysisMode)
      .then((result) => {
        if (cancelled || activeRequestIdRef.current !== requestId) {
          return
        }
        if (result.mode === "daily") {
          setDailyAnalysis(result.daily)
        } else {
          setRangeAnalysis(result.range)
        }
        setErrorMessage(null)
      })
      .catch((error: unknown) => {
        if (cancelled || activeRequestIdRef.current !== requestId) {
          return
        }
        setErrorMessage(resolveAnalysisErrorMessage(error))
        if (analysisMode === "daily") {
          setDailyAnalysis(null)
        } else {
          setRangeAnalysis(null)
        }
      })
      .finally(() => {
        if (!cancelled && activeRequestIdRef.current === requestId) {
          setIsLoading(false)
        }
      })

    return () => {
      cancelled = true
    }
  }, [analysisMode, refreshKey])

  const handleSelectMode = (nextMode: AnalysisMode) => {
    if (nextMode === analysisMode) {
      return
    }
    setAnalysisMode(nextMode)
    setDailyAnalysis(null)
    setRangeAnalysis(null)
    setIsLoading(true)
    setErrorMessage(null)
  }

  const activeDailyAnalysis = analysisMode === "daily" ? dailyAnalysis : null
  const activeRangeAnalysis = analysisMode !== "daily" ? rangeAnalysis : null
  const activeRangePeriodDays = getRangePeriodDaysForMode(analysisMode)
  const hasActiveAnalysis = activeDailyAnalysis !== null || activeRangeAnalysis !== null

  const summaryCalories = activeDailyAnalysis
    ? activeDailyAnalysis.totals.calories
    : (activeRangeAnalysis?.averages.calories ?? 0)
  const summaryTargetCalories = activeDailyAnalysis
    ? activeDailyAnalysis.targets.calories
    : (activeRangeAnalysis?.targets.calories ?? 0)
  const summaryDeficitOrSurplus = activeDailyAnalysis
    ? activeDailyAnalysis.deficitOrSurplus
    : (activeRangeAnalysis?.averages.deficitOrSurplus ?? 0)
  const summaryStatusColor: NutritionStatusColor =
    activeDailyAnalysis?.statusColor ?? activeRangeAnalysis?.overallStatusColor ?? "green"
  const summaryLoggedCount = activeDailyAnalysis
    ? activeDailyAnalysis.meals.length
    : (activeRangeAnalysis?.daysLogged ?? 0)
  const summaryMacroItems = activeDailyAnalysis
    ? buildMacroProgressItems(
        activeDailyAnalysis.totals,
        activeDailyAnalysis.targets,
        activeDailyAnalysis.targetPercentages
      )
    : activeRangeAnalysis
      ? buildMacroProgressItems(activeRangeAnalysis.averages, activeRangeAnalysis.targets)
      : []

  return (
    <div className="flex flex-col gap-4 rounded-xl border border-border/80 bg-card p-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h3 className="flex items-center gap-1.5 text-base font-semibold text-balance">
            <TrendingDown className="size-4 text-primary" />
            Calorie Deficit / Surplus Trend
          </h3>
          <p className="mt-1 text-sm leading-relaxed text-muted-foreground">
            {analysisMode === "daily"
              ? "Today's calories and macros compared with 100% of your daily goals."
              : "Daily intake minus calorie target (kcal), with 0 line marking your target."}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <div className="flex rounded-full border border-border p-0.5" role="group" aria-label="Select analysis period">
            {ANALYSIS_MODE_OPTIONS.map((option) => (
              <button
                key={option.mode}
                type="button"
                aria-pressed={analysisMode === option.mode}
                onClick={() => handleSelectMode(option.mode)}
                className={`inline-flex min-h-7 items-center rounded-full px-3 py-1 text-xs font-medium transition-colors ${
                  analysisMode === option.mode
                    ? "bg-primary text-primary-foreground"
                    : "text-muted-foreground hover:text-foreground"
                }`}
              >
                {option.label}
              </button>
            ))}
          </div>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={isLoading}
            onClick={() => void loadAnalysis(analysisMode)}
          >
            {isLoading ? <Loader2 className="size-3.5 animate-spin" /> : <RefreshCw className="size-3.5" />}
            <span className="sr-only">Refresh calorie analysis</span>
          </Button>
        </div>
      </div>

      {isLoading && !hasActiveAnalysis ? (
        <div className="flex min-h-56 items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/30 text-sm text-muted-foreground">
          <Loader2 className="size-4 animate-spin" />
          <span>Loading calorie analysis...</span>
        </div>
      ) : errorMessage ? (
        <div className="flex min-h-40 flex-col items-center justify-center gap-2 rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-center">
          <p className="text-sm text-destructive">{errorMessage}</p>
          <Button type="button" variant="outline" size="sm" onClick={() => void loadAnalysis(analysisMode)}>
            Try Again
          </Button>
        </div>
      ) : hasActiveAnalysis ? (
        <>
          <div className="grid gap-3 sm:grid-cols-3">
            <div className="rounded-lg border p-3">
              <p className="text-xs text-muted-foreground">
                {activeDailyAnalysis ? "Intake vs. Target (Today)" : "Average Intake vs. Target"}
              </p>
              <p className="mt-1 text-base font-semibold tabular-nums text-foreground">
                {Math.round(summaryCalories)} kcal{" "}
                <span className="text-xs font-normal text-muted-foreground">
                  / {Math.round(summaryTargetCalories)} kcal
                </span>
              </p>
            </div>
            <div className="rounded-lg border p-3">
              <p className="text-xs text-muted-foreground">
                {activeDailyAnalysis ? "Deficit / Surplus (Today)" : "Average Deficit / Surplus"}
              </p>
              <p className="mt-1 text-base font-semibold tabular-nums text-foreground">
                {formatSignedCalories(summaryDeficitOrSurplus)}
              </p>
            </div>
            <div className="flex flex-col gap-1.5 rounded-lg border p-3">
              <div className="flex flex-wrap items-center justify-between gap-1.5">
                <p className="text-xs text-muted-foreground">Status</p>
                <p className="text-xs text-muted-foreground">
                  {activeDailyAnalysis ? "Meals logged" : "Days logged"}:{" "}
                  <span className="font-semibold text-foreground">{summaryLoggedCount}</span>
                </p>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                <span
                  className={`inline-flex min-h-6 w-fit items-center rounded-full border px-2.5 py-0.5 text-xs font-medium ${getStatusColorClasses(summaryStatusColor)}`}
                >
                  {STATUS_LABELS[summaryStatusColor]}
                </span>
                <span className="text-[11px] text-muted-foreground">
                  {STATUS_THRESHOLD_LABELS[summaryStatusColor]}
                </span>
              </div>
            </div>
          </div>

          <div className="flex flex-col gap-2.5">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <h4 className="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
                Macro Comparison vs. Target
              </h4>
              <span className="text-xs text-muted-foreground">
                {getComparisonBasisLabel(analysisMode)}
              </span>
            </div>
            <div className="grid gap-2.5 sm:grid-cols-3">
              {summaryMacroItems.map((macro) => {
                const percent = Math.round(macro.percent)
                const barWidth = clampProgressBarWidth(macro.percent)
                return (
                  <div key={macro.key} className="rounded-lg border px-3 py-2">
                    <div className="flex items-baseline justify-between gap-2">
                      <span className="text-xs font-medium text-foreground">{macro.label}</span>
                      <span className="text-xs tabular-nums text-muted-foreground">
                        {Math.round(macro.value)}g / {Math.round(macro.target)}g ({percent}%)
                      </span>
                    </div>
                    <div
                      className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-muted"
                      role="progressbar"
                      aria-label={`${macro.label} compared with target`}
                      aria-valuemin={0}
                      aria-valuemax={100}
                      aria-valuenow={barWidth}
                    >
                      <div
                        className={`h-full rounded-full transition-all ${macro.barClass}`}
                        style={{ width: `${barWidth}%` }}
                      />
                    </div>
                  </div>
                )
              })}
            </div>
          </div>

          {activeDailyAnalysis ? (
            <DailyIntakeProgressPanel daily={activeDailyAnalysis} />
          ) : activeRangeAnalysis && activeRangePeriodDays !== null ? (
            <RangeCalorieTrendChart
              rangeAnalysis={activeRangeAnalysis}
              periodDays={activeRangePeriodDays}
            />
          ) : null}
        </>
      ) : null}
    </div>
  )
}
