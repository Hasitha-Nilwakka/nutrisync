// DailyNutritionOverviewCard displays the selected day's calorie progress bar toward
// targets.calories, a color-coded deficit/surplus badge, macro mini progress bars, a small
// date navigator, a quick "+ Log Meal" form (POST/DELETE /api/nutrition/logs), and quick
// links into the Nutrition workspace.
"use client"

import { useCallback, useEffect, useRef, useState } from "react"
import Link from "next/link"
import axios from "axios"
import { useForm } from "react-hook-form"
import { zodResolver } from "@hookform/resolvers/zod"
import {
  BookOpen,
  Flame,
  Loader2,
  Plus,
  Settings,
  ShoppingCart,
  Trash2,
  UtensilsCrossed,
  X,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { showAPIResponseToast } from "@/components/ui/showToast"
import {
  type CreateNutritionLogFormValues,
  type DailyNutritionAnalysis,
  NUTRITION_MEAL_TYPE_LABELS,
  NUTRITION_MEAL_TYPE_OPTIONS,
  createNutritionLogSchema,
  dailyNutritionAnalysisSchema,
  getStatusColorClasses,
  type NutritionStatusColor,
} from "@/lib/schemas/nutritionAnalysisSchema"
import {
  type MealPlanEntry,
  type MealPlanSummary,
  type NutritionValues,
  computeScaledMealNutrition,
  mealPlanDetailSchema,
  mealPlanSummarySchema,
  parseMealPlanNutrition,
} from "@/lib/schemas/nutritionMealPlanSchema"

interface DailyNutritionOverviewCardProps {
  onNutritionLogged?: () => void | Promise<void>
}

const NUTRITION_QUICK_LINKS = [
  { href: "/nutrition/meal-plans", label: "Meal Plans", icon: BookOpen },
  { href: "/nutrition/recipes", label: "Recipes", icon: UtensilsCrossed },
  { href: "/nutrition/shopping-list", label: "Shopping List", icon: ShoppingCart },
  { href: "/nutrition/preferences", label: "Preferences", icon: Settings },
] as const

// Returns today's UTC date formatted as ISO 8601 YYYY-MM-DD.
function getTodayUTCDateString(): string {
  return new Date().toISOString().slice(0, 10)
}

// Shifts a YYYY-MM-DD UTC date string by the given number of calendar days.
function shiftISODateByDays(isoDate: string, deltaDays: number): string {
  const date = new Date(`${isoDate}T00:00:00.000Z`)
  date.setUTCDate(date.getUTCDate() + deltaDays)
  return date.toISOString().slice(0, 10)
}

// Fetches and Zod-validates daily nutrition analysis for the selected date from the Go API rewrite.
async function requestDailyNutritionAnalysis(date: string): Promise<DailyNutritionAnalysis> {
  const response = await axios.get<unknown>("/api/nutrition/analysis/daily", {
    params: { date },
    withCredentials: true,
  })
  const parsed = dailyNutritionAnalysisSchema.safeParse(response.data)
  if (!parsed.success) {
    throw new Error("Received an unexpected daily nutrition response.")
  }
  return parsed.data
}

// Extracts a user-safe error message from an API error payload, preferring `error` over `message`.
function resolveAPIErrorMessage(error: unknown, fallbackMessage: string): string {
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
  return fallbackMessage
}

// Extracts a user-safe error message from a failed daily nutrition request.
function resolveDailyNutritionErrorMessage(error: unknown): string {
  if (error instanceof Error && error.message.startsWith("Received an unexpected")) {
    return error.message
  }
  return resolveAPIErrorMessage(
    error,
    "Unable to load your daily nutrition overview right now."
  )
}

// Returns an inline validation message when a log date falls outside the allowed bounds.
function resolveLogDateBoundsError(
  logDate: string,
  minLogDate: string | undefined,
  maxLogDate: string
): string | null {
  if (logDate > maxLogDate) {
    return "Date cannot be in the future."
  }
  if (minLogDate && logDate < minLogDate) {
    return "Date cannot be before your account registration date."
  }
  return null
}

// Formats a signed calorie delta into a human-readable deficit/surplus label.
function formatDeficitOrSurplusLabel(value: number): string {
  const rounded = Math.round(Math.abs(value))
  if (value < 0) {
    return `${rounded} kcal deficit`
  }
  if (value > 0) {
    return `${rounded} kcal surplus`
  }
  return "On target"
}

// Returns a short human-readable meal type label for logged meals.
function formatMealTypeLabel(mealType: string): string {
  if (mealType in NUTRITION_MEAL_TYPE_LABELS) {
    return NUTRITION_MEAL_TYPE_LABELS[mealType as keyof typeof NUTRITION_MEAL_TYPE_LABELS]
  }
  return mealType
}

// Parses the meal plan list response, discarding any malformed items.
function parseMealPlanSummaries(raw: unknown): MealPlanSummary[] {
  if (!Array.isArray(raw)) {
    return []
  }
  return raw
    .map((item) => {
      const parsed = mealPlanSummarySchema.safeParse(item)
      return parsed.success ? parsed.data : null
    })
    .filter((item): item is MealPlanSummary => item !== null)
}

// Computes the totals a meal plan entry will contribute when logged, matching Go's servings scaling.
function getScaledEntryNutrition(entry: MealPlanEntry): NutritionValues {
  return computeScaledMealNutrition(
    parseMealPlanNutrition(entry.nutritionJson),
    entry.servings ?? 1
  )
}

// Formats an entry's scaled calories and macros for compact dropdown labels.
function formatEntryMacroSummary(entry: MealPlanEntry): string {
  const nutrition = getScaledEntryNutrition(entry)
  return `${Math.round(nutrition.calories)} kcal · P ${Math.round(nutrition.protein)}g · C ${Math.round(nutrition.carbs)}g · F ${Math.round(nutrition.fats)}g`
}

// Groups meal plan entries by day date and orders them by day then slot index.
function groupMealPlanEntriesByDayDate(
  entries: MealPlanEntry[]
): Array<{ dayDate: string; entries: MealPlanEntry[] }> {
  const groups = new Map<string, MealPlanEntry[]>()
  for (const entry of entries) {
    const existing = groups.get(entry.dayDate)
    if (existing) {
      existing.push(entry)
    } else {
      groups.set(entry.dayDate, [entry])
    }
  }
  return Array.from(groups.entries())
    .sort(([leftDay], [rightDay]) => leftDay.localeCompare(rightDay))
    .map(([dayDate, dayEntries]) => ({
      dayDate,
      entries: [...dayEntries].sort((left, right) => (left.slotIndex ?? 0) - (right.slotIndex ?? 0)),
    }))
}

export function DailyNutritionOverviewCard({ onNutritionLogged }: DailyNutritionOverviewCardProps) {
  const today = getTodayUTCDateString()
  const [selectedDate, setSelectedDate] = useState(getTodayUTCDateString())
  const [daily, setDaily] = useState<DailyNutritionAnalysis | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)
  const [isLogModalOpen, setIsLogModalOpen] = useState(false)
  const [deletingMealId, setDeletingMealId] = useState<string | null>(null)
  const [isSubmittingLog, setIsSubmittingLog] = useState(false)
  const [activeLogTab, setActiveLogTab] = useState<"meal_plan" | "manual">("meal_plan")
  const [mealPlans, setMealPlans] = useState<MealPlanSummary[]>([])
  const [isLoadingMealPlans, setIsLoadingMealPlans] = useState(false)
  const [mealPlanLoadError, setMealPlanLoadError] = useState<string | null>(null)
  const [selectedPlanId, setSelectedPlanId] = useState<string | null>(null)
  const [planEntries, setPlanEntries] = useState<MealPlanEntry[]>([])
  const [isLoadingPlanEntries, setIsLoadingPlanEntries] = useState(false)
  const [planEntriesError, setPlanEntriesError] = useState<string | null>(null)
  const [selectedEntryId, setSelectedEntryId] = useState<string | null>(null)
  const [planLogDate, setPlanLogDate] = useState(getTodayUTCDateString())
  const [planLogDateError, setPlanLogDateError] = useState<string | null>(null)

  const minLogDate = daily?.minLogDate
  const maxLogDate = daily?.maxLogDate ?? today

  const logForm = useForm<CreateNutritionLogFormValues>({
    resolver: zodResolver(createNutritionLogSchema),
    defaultValues: {
      logDate: getTodayUTCDateString(),
      mealType: "breakfast",
      title: "",
      calories: undefined,
      protein: undefined,
      carbs: undefined,
      fats: undefined,
    },
  })

  const loadDailyAnalysis = useCallback(async (date: string) => {
    setIsLoading(true)
    setErrorMessage(null)
    try {
      const analysis = await requestDailyNutritionAnalysis(date)
      setDaily(analysis)
    } catch (error) {
      setErrorMessage(resolveDailyNutritionErrorMessage(error))
      setDaily(null)
    } finally {
      setIsLoading(false)
    }
  }, [])

  useEffect(() => {
    let cancelled = false

    requestDailyNutritionAnalysis(selectedDate)
      .then((analysis) => {
        if (!cancelled) {
          setDaily(analysis)
          setErrorMessage(null)
        }
      })
      .catch((error: unknown) => {
        if (!cancelled) {
          setErrorMessage(resolveDailyNutritionErrorMessage(error))
          setDaily(null)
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
  }, [selectedDate])

  const changeSelectedDate = (nextDate: string): boolean => {
    if (
      !/^\d{4}-\d{2}-\d{2}$/.test(nextDate) ||
      nextDate > maxLogDate ||
      (minLogDate !== undefined && nextDate < minLogDate)
    ) {
      return false
    }
    setSelectedDate(nextDate)
    setIsLoading(true)
    setErrorMessage(null)
    return true
  }

  const mealPlansRequestIdRef = useRef(0)
  const planEntriesRequestIdRef = useRef(0)

  // Loads the entries of one saved meal plan so the user can choose a meal to log.
  const loadPlanEntries = useCallback(async (planId: string) => {
    const requestId = ++planEntriesRequestIdRef.current
    setIsLoadingPlanEntries(true)
    setPlanEntriesError(null)
    setPlanEntries([])
    setSelectedEntryId(null)
    try {
      const response = await axios.get<unknown>(`/api/nutrition/meal-plans/${planId}`, {
        withCredentials: true,
      })
      if (requestId !== planEntriesRequestIdRef.current) {
        return
      }
      const parsed = mealPlanDetailSchema.safeParse(response.data)
      if (!parsed.success) {
        setPlanEntriesError("Received an unexpected meal plan response.")
        return
      }
      const entries = parsed.data.entries ?? []
      setPlanEntries(entries)
      setSelectedEntryId(entries[0]?.id ?? null)
    } catch {
      if (requestId === planEntriesRequestIdRef.current) {
        setPlanEntriesError("Unable to load this meal plan right now.")
      }
    } finally {
      if (requestId === planEntriesRequestIdRef.current) {
        setIsLoadingPlanEntries(false)
      }
    }
  }, [])

  // Loads the user's saved meal plans and selects the latest one when available.
  const loadMealPlans = useCallback(async () => {
    const requestId = ++mealPlansRequestIdRef.current
    setIsLoadingMealPlans(true)
    setMealPlanLoadError(null)
    try {
      const response = await axios.get<unknown>("/api/nutrition/meal-plans", {
        withCredentials: true,
      })
      if (requestId !== mealPlansRequestIdRef.current) {
        return
      }
      const parsedPlans = parseMealPlanSummaries(response.data)
      setMealPlans(parsedPlans)
      if (parsedPlans.length > 0) {
        setActiveLogTab("meal_plan")
        setSelectedPlanId(parsedPlans[0].id)
        void loadPlanEntries(parsedPlans[0].id)
      } else {
        setActiveLogTab("manual")
        setSelectedPlanId(null)
        planEntriesRequestIdRef.current += 1
        setPlanEntries([])
        setSelectedEntryId(null)
        setIsLoadingPlanEntries(false)
      }
    } catch {
      if (requestId !== mealPlansRequestIdRef.current) {
        return
      }
      setMealPlans([])
      setSelectedPlanId(null)
      planEntriesRequestIdRef.current += 1
      setPlanEntries([])
      setSelectedEntryId(null)
      setIsLoadingPlanEntries(false)
      setMealPlanLoadError("Unable to load your saved meal plans right now.")
    } finally {
      if (requestId === mealPlansRequestIdRef.current) {
        setIsLoadingMealPlans(false)
      }
    }
  }, [loadPlanEntries])

  const handleSelectPlan = (planId: string | null) => {
    setSelectedPlanId(planId)
    if (planId) {
      void loadPlanEntries(planId)
    } else {
      planEntriesRequestIdRef.current += 1
      setPlanEntries([])
      setSelectedEntryId(null)
      setIsLoadingPlanEntries(false)
    }
  }

  const handleOpenLogModal = () => {
    logForm.reset({
      logDate: selectedDate,
      mealType: "breakfast",
      title: "",
      calories: undefined,
      protein: undefined,
      carbs: undefined,
      fats: undefined,
    })
    setActiveLogTab("meal_plan")
    setSelectedPlanId(null)
    planEntriesRequestIdRef.current += 1
    setPlanEntries([])
    setSelectedEntryId(null)
    setPlanEntriesError(null)
    setMealPlanLoadError(null)
    setPlanLogDate(selectedDate)
    setPlanLogDateError(null)
    setIsLogModalOpen(true)
    void loadMealPlans()
  }

  // Refreshes the viewed day, switching to a different logged date so the new meal is visible.
  const syncViewToLoggedDate = async (loggedDate: string) => {
    if (loggedDate !== selectedDate && changeSelectedDate(loggedDate)) {
      return
    }
    await loadDailyAnalysis(selectedDate)
  }

  const handleLogSelectedPlanEntry = async () => {
    if (!selectedEntryId) {
      return
    }
    if (!/^\d{4}-\d{2}-\d{2}$/.test(planLogDate)) {
      setPlanLogDateError("Select a valid log date before logging the meal.")
      return
    }
    const planLogDateBoundsError = resolveLogDateBoundsError(planLogDate, minLogDate, maxLogDate)
    if (planLogDateBoundsError) {
      setPlanLogDateError(planLogDateBoundsError)
      return
    }
    setPlanLogDateError(null)
    const selectedEntry = planEntries.find((entry) => entry.id === selectedEntryId)
    const loggedDate = planLogDate
    setIsSubmittingLog(true)
    try {
      await axios.post(
        "/api/nutrition/logs",
        {
          logDate: loggedDate,
          mealPlanEntryId: selectedEntryId,
        },
        { withCredentials: true }
      )
      showAPIResponseToast({
        type: "success",
        title: "Meal Logged",
        message: `${selectedEntry?.title || "Meal"} was added to your nutrition log.`,
      })
      setIsLogModalOpen(false)
      await syncViewToLoggedDate(loggedDate)
      await onNutritionLogged?.()
    } catch (error) {
      const message = resolveAPIErrorMessage(error, "Failed to log meal.")
      showAPIResponseToast({ type: "error", title: "Meal Log Failed", message })
    } finally {
      setIsSubmittingLog(false)
    }
  }

  const handleLogMeal = async (values: CreateNutritionLogFormValues) => {
    const loggedDate = values.logDate.trim()
    const logDateBoundsError = resolveLogDateBoundsError(loggedDate, minLogDate, maxLogDate)
    if (logDateBoundsError) {
      logForm.setError("logDate", { type: "manual", message: logDateBoundsError })
      return
    }
    setIsSubmittingLog(true)
    try {
      await axios.post(
        "/api/nutrition/logs",
        {
          logDate: loggedDate,
          mealType: values.mealType,
          title: values.title?.trim(),
          calories: values.calories ?? 0,
          protein: values.protein ?? 0,
          carbs: values.carbs ?? 0,
          fats: values.fats ?? 0,
        },
        { withCredentials: true }
      )
      showAPIResponseToast({
        type: "success",
        title: "Meal Logged",
        message: `${values.title?.trim() || "Meal"} was added to your nutrition log for ${loggedDate}.`,
      })
      setIsLogModalOpen(false)
      await syncViewToLoggedDate(loggedDate)
      await onNutritionLogged?.()
    } catch (error) {
      const message = resolveAPIErrorMessage(error, "Failed to log meal.")
      showAPIResponseToast({ type: "error", title: "Meal Log Failed", message })
    } finally {
      setIsSubmittingLog(false)
    }
  }

  const handleDeleteMeal = async (mealId: string, title: string) => {
    setDeletingMealId(mealId)
    try {
      await axios.delete(`/api/nutrition/logs/${mealId}`, { withCredentials: true })
      showAPIResponseToast({
        type: "success",
        title: "Meal Deleted",
        message: `${title || "Meal"} was removed from your nutrition log.`,
      })
      await loadDailyAnalysis(selectedDate)
      await onNutritionLogged?.()
    } catch (error) {
      const message = resolveAPIErrorMessage(error, "Failed to delete meal.")
      showAPIResponseToast({ type: "error", title: "Delete Failed", message })
    } finally {
      setDeletingMealId(null)
    }
  }

  const statusColor: NutritionStatusColor = daily?.statusColor ?? "green"
  const caloriePercent = daily
    ? daily.targets.calories > 0
      ? Math.round((daily.totals.calories / daily.targets.calories) * 1000) / 10
      : 0
    : 0
  const calorieBarWidth = Math.max(0, Math.min(100, caloriePercent))

  const macroRows = daily
    ? [
        { key: "protein", label: "Protein", grams: daily.totals.protein, target: daily.targets.protein, pct: daily.targetPercentages.protein, barClass: "bg-sky-500" },
        { key: "carbs", label: "Carbs", grams: daily.totals.carbs, target: daily.targets.carbs, pct: daily.targetPercentages.carbs, barClass: "bg-amber-500" },
        { key: "fats", label: "Fats", grams: daily.totals.fats, target: daily.targets.fats, pct: daily.targetPercentages.fats, barClass: "bg-rose-500" },
      ]
    : []

  const groupedPlanEntries = groupMealPlanEntriesByDayDate(planEntries)
  const selectedPlanEntry = planEntries.find((entry) => entry.id === selectedEntryId) ?? null

  return (
    <section className="flex flex-col gap-5 rounded-2xl border border-border/80 bg-card p-6 shadow-sm">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2.5 text-xl font-bold tracking-tight text-balance">
            <span className="rounded-lg bg-primary/10 p-1.5 text-primary">
              <Flame className="size-4" />
            </span>
            Daily Nutrition Overview
          </h2>
          <p className="mt-1 text-sm text-muted-foreground">
            {daily
              ? `${selectedDate === today ? "Today" : "Selected day"} (${daily.date})`
              : selectedDate === today
                ? "Today"
                : selectedDate}{" "}
            &middot; calories and macronutrients vs. your targets
          </p>
        </div>
        <div className="flex flex-wrap items-center justify-end gap-2">
          <div className="flex items-center gap-1">
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="h-8 w-8 px-0"
              disabled={minLogDate !== undefined && selectedDate <= minLogDate}
              onClick={() => changeSelectedDate(shiftISODateByDays(selectedDate, -1))}
              aria-label="Previous Day"
            >
              &lt;
            </Button>
            <Input
              type="date"
              min={minLogDate}
              max={maxLogDate}
              value={selectedDate}
              onChange={(event) => changeSelectedDate(event.target.value)}
              aria-label="Selected date"
              className="h-8 w-[9.5rem]"
            />
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="h-8 w-8 px-0"
              disabled={selectedDate >= maxLogDate}
              onClick={() => changeSelectedDate(shiftISODateByDays(selectedDate, 1))}
              aria-label="Next Day"
            >
              &gt;
            </Button>
            {selectedDate < maxLogDate && (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="h-8 px-2"
                onClick={() => changeSelectedDate(maxLogDate)}
              >
                Today
              </Button>
            )}
          </div>
          <Button type="button" size="sm" onClick={handleOpenLogModal}>
            <Plus className="size-4" />
            <span>Log Meal</span>
          </Button>
        </div>
      </div>

      <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
        {NUTRITION_QUICK_LINKS.map((quickLink) => {
          const Icon = quickLink.icon
          return (
            <Link
              key={quickLink.href}
              href={quickLink.href}
              className="flex items-center justify-between rounded-lg border border-border bg-muted/20 px-3 py-2 text-sm font-medium transition-colors hover:bg-muted hover:text-foreground"
            >
              <span className="flex items-center gap-2">
                <Icon className="size-4 text-muted-foreground" />
                {quickLink.label}
              </span>
            </Link>
          )
        })}
      </div>

      {isLoading ? (
        <div className="flex min-h-36 items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/30 text-sm text-muted-foreground">
          <Loader2 className="size-4 animate-spin" />
          <span>Loading daily nutrition...</span>
        </div>
      ) : errorMessage ? (
        <div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-center">
          <p className="text-sm text-destructive">{errorMessage}</p>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => void loadDailyAnalysis(selectedDate)}
          >
            Try Again
          </Button>
        </div>
      ) : daily ? (
        <>
          <div className="space-y-2 rounded-xl border p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <p className="text-xs text-muted-foreground">Calories</p>
                <p className="text-xl font-bold tabular-nums text-foreground">
                  {Math.round(daily.totals.calories)}{" "}
                  <span className="text-sm font-normal text-muted-foreground">
                    / {Math.round(daily.targets.calories)} kcal ({caloriePercent}%)
                  </span>
                </p>
              </div>
              <span
                className={`inline-flex min-h-7 items-center rounded-full border px-3 py-1 text-xs font-medium ${getStatusColorClasses(statusColor)}`}
              >
                {formatDeficitOrSurplusLabel(daily.deficitOrSurplus)}
              </span>
            </div>
            <div className="h-2.5 w-full overflow-hidden rounded-full bg-muted">
              <div
                className={`h-full rounded-full transition-all ${
                  statusColor === "green"
                    ? "bg-emerald-500"
                    : statusColor === "yellow"
                      ? "bg-amber-500"
                      : "bg-rose-500"
                }`}
                style={{ width: `${calorieBarWidth}%` }}
              />
            </div>
          </div>

          <div className="grid gap-3 sm:grid-cols-3">
            {macroRows.map((macro) => (
              <div key={macro.key} className="rounded-lg border p-3">
                <div className="mb-1 flex items-center justify-between gap-2">
                  <span className="text-sm font-medium text-foreground">{macro.label}</span>
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {Math.round(macro.grams * 10) / 10} g / {Math.round(macro.target)} g
                  </span>
                </div>
                <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                  <div
                    className={`h-full rounded-full transition-all ${macro.barClass}`}
                    style={{ width: `${Math.max(0, Math.min(100, macro.pct))}%` }}
                  />
                </div>
                <p className="mt-1 text-right text-xs text-muted-foreground tabular-nums">
                  {Math.round(macro.pct)}% of target
                </p>
              </div>
            ))}
          </div>

          <div className="space-y-2">
            <h3 className="text-base font-semibold text-balance">
              {selectedDate === today
                ? "Today's Logged Meals"
                : `Logged Meals for ${selectedDate}`}
            </h3>
            {daily.meals.length === 0 ? (
              <p className="max-w-[65ch] rounded-lg border border-dashed p-4 text-center text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                {selectedDate === today
                  ? "No meals logged yet today. Use “Log Meal” to add your first meal."
                  : `No meals logged for ${selectedDate}. Use “Log Meal” to add a meal.`}
              </p>
            ) : (
              <div className="space-y-2">
                {daily.meals.map((meal) => (
                  <div
                    key={meal.id}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3.5 py-2.5"
                  >
                    <div>
                      <p className="text-sm font-semibold text-foreground">
                        {meal.title || "Meal"}{" "}
                        <span className="rounded-full border px-2 py-0.5 text-xs font-medium text-muted-foreground capitalize">
                          {formatMealTypeLabel(meal.mealType)}
                        </span>
                      </p>
                      <p className="text-xs text-muted-foreground tabular-nums">
                        {Math.round(meal.calories)} kcal &middot; P {Math.round(meal.protein)}g &middot; C{" "}
                        {Math.round(meal.carbs)}g &middot; F {Math.round(meal.fats)}g &middot;{" "}
                        {Math.round(meal.percentOfDailyTarget)}% of daily calories
                      </p>
                    </div>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={deletingMealId === meal.id}
                      onClick={() => void handleDeleteMeal(meal.id, meal.title)}
                      aria-label={`Delete ${meal.title || "meal"}`}
                    >
                      {deletingMealId === meal.id ? (
                        <Loader2 className="size-3.5 animate-spin" />
                      ) : (
                        <Trash2 className="size-3.5" />
                      )}
                    </Button>
                  </div>
                ))}
              </div>
            )}
          </div>
        </>
      ) : null}

      {isLogModalOpen && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4"
          role="dialog"
          aria-modal="true"
          aria-labelledby="log-meal-modal-heading"
        >
          <div className="max-h-[90vh] w-full max-w-md overflow-y-auto rounded-2xl border border-border bg-card p-5 shadow-xl">
            <div className="mb-4 flex items-center justify-between">
              <h3 id="log-meal-modal-heading" className="text-base font-semibold text-balance">
                Log a Meal
              </h3>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => setIsLogModalOpen(false)}
                aria-label="Close log meal form"
              >
                <X className="size-4" />
              </Button>
            </div>

            <div
              className="mb-4 grid grid-cols-2 gap-1 rounded-lg border border-border bg-muted/40 p-1"
              role="tablist"
              aria-label="Meal logging mode"
            >
              <button
                type="button"
                role="tab"
                aria-selected={activeLogTab === "meal_plan"}
                onClick={() => setActiveLogTab("meal_plan")}
                className={`rounded-md px-3 py-1.5 text-sm font-medium transition-colors ${
                  activeLogTab === "meal_plan"
                    ? "bg-background text-foreground shadow-sm"
                    : "text-muted-foreground hover:text-foreground"
                }`}
              >
                From Meal Plan
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={activeLogTab === "manual"}
                onClick={() => setActiveLogTab("manual")}
                className={`rounded-md px-3 py-1.5 text-sm font-medium transition-colors ${
                  activeLogTab === "manual"
                    ? "bg-background text-foreground shadow-sm"
                    : "text-muted-foreground hover:text-foreground"
                }`}
              >
                Manual Entry
              </button>
            </div>

            {activeLogTab === "meal_plan" ? (
              isLoadingMealPlans ? (
                <div className="flex min-h-36 items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/30 text-sm text-muted-foreground">
                  <Loader2 className="size-4 animate-spin" />
                  <span>Loading your meal plans...</span>
                </div>
              ) : mealPlanLoadError ? (
                <div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-center">
                  <p className="text-sm text-destructive">{mealPlanLoadError}</p>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => void loadMealPlans()}
                  >
                    Try Again
                  </Button>
                </div>
              ) : mealPlans.length === 0 ? (
                <div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/30 p-5 text-center">
                  <BookOpen className="size-5 text-muted-foreground" />
                  <p className="text-sm font-medium text-foreground">No saved meal plans yet</p>
                  <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                    Create a meal plan to log its meals here in one click.
                  </p>
                  <Link
                    href="/nutrition/meal-plans"
                    onClick={() => setIsLogModalOpen(false)}
                    className="mt-1 inline-flex min-h-8 items-center justify-center rounded-lg bg-primary px-3 py-1 text-sm font-medium text-primary-foreground transition-colors hover:bg-primary/90"
                  >
                    Go to Meal Plans
                  </Link>
                </div>
              ) : (
                <form
                  onSubmit={(event) => {
                    event.preventDefault()
                    void handleLogSelectedPlanEntry()
                  }}
                  className="space-y-3.5"
                >
                  <div className="space-y-1.5">
                    <Label htmlFor="nutrition-log-plan-date">Log Date</Label>
                    <Input
                      id="nutrition-log-plan-date"
                      type="date"
                      min={minLogDate}
                      max={maxLogDate}
                      value={planLogDate}
                      onChange={(event) => {
                        setPlanLogDate(event.target.value)
                        setPlanLogDateError(null)
                      }}
                    />
                    {planLogDateError && (
                      <p className="text-sm text-destructive" role="alert">
                        {planLogDateError}
                      </p>
                    )}
                  </div>

                  <div className="space-y-1.5">
                    <Label htmlFor="nutrition-log-plan-select">Saved Meal Plan</Label>
                    <select
                      id="nutrition-log-plan-select"
                      value={selectedPlanId ?? ""}
                      onChange={(event) => handleSelectPlan(event.target.value || null)}
                      className="min-h-8 w-full rounded-lg border border-input bg-background px-2 py-1 text-sm outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/40"
                    >
                      {mealPlans.map((plan) => (
                        <option key={plan.id} value={plan.id}>
                          {plan.title} ({plan.startDate}
                          {plan.endDate && plan.endDate !== plan.startDate ? ` – ${plan.endDate}` : ""})
                        </option>
                      ))}
                    </select>
                  </div>

                  <div className="space-y-1.5">
                    <Label htmlFor="nutrition-log-plan-meal">Meal from Plan</Label>
                    {isLoadingPlanEntries ? (
                      <div className="flex min-h-9 items-center gap-2 rounded-lg border border-dashed border-border bg-muted/30 px-2.5 py-1 text-sm text-muted-foreground">
                        <Loader2 className="size-3.5 animate-spin" />
                        <span>Loading meals...</span>
                      </div>
                    ) : planEntriesError ? (
                      <p className="text-sm text-destructive">{planEntriesError}</p>
                    ) : planEntries.length === 0 ? (
                      <p className="max-w-[65ch] rounded-lg border border-dashed p-3 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                        This meal plan has no meals available to log.
                      </p>
                    ) : (
                      <select
                        id="nutrition-log-plan-meal"
                        value={selectedEntryId ?? ""}
                        onChange={(event) => setSelectedEntryId(event.target.value || null)}
                        className="min-h-8 w-full rounded-lg border border-input bg-background px-2 py-1 text-sm outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/40"
                      >
                        {groupedPlanEntries.map((group) => (
                          <optgroup key={group.dayDate} label={group.dayDate}>
                            {group.entries.map((entry) => (
                              <option key={entry.id} value={entry.id}>
                                {formatMealTypeLabel(entry.mealType)} · {entry.title} —{" "}
                                {formatEntryMacroSummary(entry)}
                              </option>
                            ))}
                          </optgroup>
                        ))}
                      </select>
                    )}
                  </div>

                  {selectedPlanEntry && (
                    <div className="rounded-lg border border-border bg-muted/30 px-3 py-2">
                      <p className="text-sm font-semibold text-foreground">{selectedPlanEntry.title}</p>
                      <p className="text-xs text-muted-foreground tabular-nums">
                        {formatMealTypeLabel(selectedPlanEntry.mealType)} &middot;{" "}
                        {formatEntryMacroSummary(selectedPlanEntry)}
                      </p>
                    </div>
                  )}

                  <div className="flex justify-end gap-2 pt-2">
                    <Button
                      type="button"
                      variant="outline"
                      onClick={() => setIsLogModalOpen(false)}
                      disabled={isSubmittingLog}
                    >
                      Cancel
                    </Button>
                    <Button
                      type="submit"
                      disabled={isSubmittingLog || !selectedEntryId || isLoadingPlanEntries}
                    >
                      {isSubmittingLog ? (
                        <Loader2 className="size-4 animate-spin" />
                      ) : (
                        <Plus className="size-4" />
                      )}
                      <span>Log Selected Meal</span>
                    </Button>
                  </div>
                </form>
              )
            ) : (
            <form onSubmit={logForm.handleSubmit(handleLogMeal)} className="space-y-3.5">
              <div className="grid grid-cols-2 gap-2">
                <div className="space-y-1.5">
                  <Label htmlFor="nutrition-log-date">Date</Label>
                  <Input
                    id="nutrition-log-date"
                    type="date"
                    min={minLogDate}
                    max={maxLogDate}
                    {...logForm.register("logDate")}
                  />
                  {logForm.formState.errors.logDate && (
                    <p className="text-sm text-destructive" role="alert">
                      {logForm.formState.errors.logDate.message}
                    </p>
                  )}
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="nutrition-log-meal-type">Meal Type</Label>
                  <select
                    id="nutrition-log-meal-type"
                    {...logForm.register("mealType")}
                    className="min-h-8 w-full rounded-lg border border-input bg-background px-2 py-1 text-sm outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/40"
                  >
                    {NUTRITION_MEAL_TYPE_OPTIONS.map((mealType) => (
                      <option key={mealType} value={mealType}>
                        {NUTRITION_MEAL_TYPE_LABELS[mealType]}
                      </option>
                    ))}
                  </select>
                  {logForm.formState.errors.mealType && (
                    <p className="text-sm text-destructive">{logForm.formState.errors.mealType.message}</p>
                  )}
                </div>
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="nutrition-log-title">Title</Label>
                <Input
                  id="nutrition-log-title"
                  placeholder="e.g. Oatmeal with berries"
                  {...logForm.register("title")}
                />
                {logForm.formState.errors.title && (
                  <p className="text-sm text-destructive">{logForm.formState.errors.title.message}</p>
                )}
              </div>

              <div className="grid grid-cols-2 gap-2">
                <div className="space-y-1.5">
                  <Label htmlFor="nutrition-log-calories">Calories (kcal)</Label>
                  <Input
                    id="nutrition-log-calories"
                    type="number"
                    min={0}
                    step="1"
                    {...logForm.register("calories", {
                      setValueAs: (rawValue: string) =>
                        rawValue === "" ? undefined : Number(rawValue),
                    })}
                  />
                  {logForm.formState.errors.calories && (
                    <p className="text-sm text-destructive">{logForm.formState.errors.calories.message}</p>
                  )}
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="nutrition-log-protein">Protein (g)</Label>
                  <Input
                    id="nutrition-log-protein"
                    type="number"
                    min={0}
                    step="0.1"
                    {...logForm.register("protein", {
                      setValueAs: (rawValue: string) =>
                        rawValue === "" ? undefined : Number(rawValue),
                    })}
                  />
                  {logForm.formState.errors.protein && (
                    <p className="text-sm text-destructive">{logForm.formState.errors.protein.message}</p>
                  )}
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="nutrition-log-carbs">Carbs (g)</Label>
                  <Input
                    id="nutrition-log-carbs"
                    type="number"
                    min={0}
                    step="0.1"
                    {...logForm.register("carbs", {
                      setValueAs: (rawValue: string) =>
                        rawValue === "" ? undefined : Number(rawValue),
                    })}
                  />
                  {logForm.formState.errors.carbs && (
                    <p className="text-sm text-destructive">{logForm.formState.errors.carbs.message}</p>
                  )}
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="nutrition-log-fats">Fats (g)</Label>
                  <Input
                    id="nutrition-log-fats"
                    type="number"
                    min={0}
                    step="0.1"
                    {...logForm.register("fats", {
                      setValueAs: (rawValue: string) =>
                        rawValue === "" ? undefined : Number(rawValue),
                    })}
                  />
                  {logForm.formState.errors.fats && (
                    <p className="text-sm text-destructive">{logForm.formState.errors.fats.message}</p>
                  )}
                </div>
              </div>

              <div className="flex justify-end gap-2 pt-2">
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => setIsLogModalOpen(false)}
                  disabled={isSubmittingLog}
                >
                  Cancel
                </Button>
                <Button type="submit" disabled={isSubmittingLog}>
                  {isSubmittingLog ? (
                    <Loader2 className="size-4 animate-spin" />
                  ) : (
                    <Plus className="size-4" />
                  )}
                  <span>Save Meal</span>
                </Button>
              </div>
            </form>
            )}
          </div>
        </div>
      )}
    </section>
  )
}
