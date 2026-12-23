// Meal Planner workspace (Slice 4B). Interactive daily/weekly meal planner with an AI generator
// panel, saved-plan management, swap/alternatives/regenerate actions, a collapsible 5-step
// pipeline trace, and manual meal + version-history + shopping-list integrations. All requests use
// relative /api/nutrition/* URLs and mirror Part 1's branded header conventions.
"use client"

import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react"
import Image from "next/image"
import Link from "next/link"
import { useRouter } from "next/navigation"
import axios from "axios"
import {
  AlertCircle,
  ArrowRightLeft,
  CalendarDays,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  Flame,
  Loader2,
  Plus,
  RefreshCw,
  ShoppingCart,
  Sparkles,
  Trash2,
  X,
} from "lucide-react"

import { AuthenticatedAppShell } from "@/components/layout/AuthenticatedAppShell"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { showAPIResponseToast } from "@/components/ui/showToast"
import {
  resolveRecipeImagePath,
  type NutritionValues,
} from "@/lib/schemas/nutritionRecipeSchema"
import {
  computeScaledMealNutrition,
  generateMealPlanSchema,
  generateShoppingListSchema,
  mealPlanSummarySchema,
  parseDailyTotals,
  parseMealPlanAlternatives,
  parseMealPlanNutrition,
  parsePipelineSteps,
  type MealPlanAlternative,
  type MealPlanEntry,
  type MealPlanPipelineStep,
  type MealPlanSummary,
  type MealType,
} from "@/lib/schemas/nutritionMealPlanSchema"
import {
  mealPlanDetailWithEnhancedMetricsSchema,
  type MealPlanDetailWithEnhancedMetrics,
} from "@/lib/schemas/nutritionQualitySchema"
import { EnhancedMealPlanMetricsCard } from "@/feature/nutrition/meal-plans/EnhancedMealPlanMetricsCard"
import { ManualMealModal } from "@/feature/nutrition/meal-plans/ManualMealModal"
import { VersionHistoryDrawer } from "@/feature/nutrition/meal-plans/VersionHistoryDrawer"

export interface MealPlanWorkspaceClientProps {
  userEmail: string
}

interface Preset {
  id: string
  label: string
  structure: MealType[]
}

const PRESETS: Preset[] = [
  { id: "3-meals", label: "3 meals", structure: ["breakfast", "lunch", "dinner"] },
  {
    id: "3-meals-1-snack",
    label: "3 meals + 1 snack",
    structure: ["breakfast", "lunch", "snack", "dinner"],
  },
  {
    id: "3-meals-2-snacks",
    label: "3 meals + 2 snacks",
    structure: ["breakfast", "lunch", "snack", "dinner", "snack"],
  },
]

const CUSTOM_SLOT_ORDER: MealType[] = ["breakfast", "lunch", "dinner", "snack"]

const SELECT_FIELD_CLASS =
  "h-8 w-full rounded-lg border border-input bg-transparent px-2.5 py-1 text-sm transition-colors outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 md:text-sm dark:bg-input/30"

interface PipelineStepDisplay {
  title: string
  description: string
}

// Maps internal pipeline step names to plain-English titles and descriptions.
const PIPELINE_STEP_DISPLAY: Record<string, PipelineStepDisplay> = {
  initial_assessment: {
    title: "Nutrition Strategy",
    description: "Reviews your goals, allergies, and preferences to set daily calorie and macro targets.",
  },
  meal_structure: {
    title: "Daily Meal Schedule",
    description: "Plans each day's meal slots and distributes calorie targets across them.",
  },
  recipe_grounding: {
    title: "Recipe Matching (RAG)",
    description: "Retrieves and matches allergen-safe recipes from the catalog for each meal slot.",
  },
  nutritional_analysis: {
    title: "Nutrition Calculation (Function Calling)",
    description: "Computes exact calories and macros per meal using deterministic nutrition tools.",
  },
  refinement: {
    title: "Calorie Balancing & Refinement",
    description: "Adjusts servings so each day's totals land close to your calorie target.",
  },
}

// Resolves a pipeline step name to its display metadata, humanizing unknown names.
function resolvePipelineStepDisplay(stepName: string): PipelineStepDisplay {
  const key = stepName.trim().toLowerCase()
  const known = PIPELINE_STEP_DISPLAY[key]
  if (known) {
    return known
  }
  const humanized = key
    .split("_")
    .filter((part) => part.length > 0)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(" ")
  return {
    title: humanized || stepName,
    description: "Intermediate step in the meal plan generation pipeline.",
  }
}

function extractApiErrorMessage(error: unknown, fallbackMessage: string): string {
  if (axios.isAxiosError(error)) {
    const responseData: unknown = error.response?.data
    if (typeof responseData === "object" && responseData !== null) {
      const record = responseData as Record<string, unknown>
      if (typeof record.error === "string" && record.error.trim().length > 0) {
        return record.error
      }
      if (typeof record.message === "string" && record.message.trim().length > 0) {
        return record.message
      }
    }
  }
  return fallbackMessage
}

function todayIsoDate(): string {
  const now = new Date()
  const year = now.getFullYear()
  const month = String(now.getMonth() + 1).padStart(2, "0")
  const day = String(now.getDate()).padStart(2, "0")
  return `${year}-${month}-${day}`
}

function formatMealTypeLabel(mealType: string): string {
  return mealType.charAt(0).toUpperCase() + mealType.slice(1)
}

// Rounds a macro gram value to the nearest whole gram, treating non-finite values as 0.
function formatMacroGrams(value: number): string {
  const rounded = Number.isFinite(value) ? Math.round(value) : 0
  return `${rounded}g`
}

// Renders a readable, spelled-out macro summary, e.g. "Protein 68g · Carbs 240g · Fats 7g".
function formatMacroSummary(nutrition: NutritionValues): string {
  return `Protein ${formatMacroGrams(nutrition.protein)} · Carbs ${formatMacroGrams(
    nutrition.carbs
  )} · Fats ${formatMacroGrams(nutrition.fats)}`
}

function formatTimeFromIso(raw: string | null | undefined): string {
  if (!raw) {
    return "—"
  }
  const match = /T(\d{2}:\d{2})/.exec(raw)
  return match ? match[1] : raw
}

// Enumerates every day between startDate and endDate (inclusive), falling back to a 1-day or
// 7-day window when endDate is missing.
function enumerateDateRange(startDate: string, endDate: string, duration: string): string[] {
  const result: string[] = []
  if (!/^\d{4}-\d{2}-\d{2}$/.test(startDate)) {
    return result
  }
  const start = new Date(`${startDate}T00:00:00Z`)
  let stopMillis: number
  if (/^\d{4}-\d{2}-\d{2}$/.test(endDate)) {
    stopMillis = new Date(`${endDate}T00:00:00Z`).getTime()
  } else {
    stopMillis = start.getTime() + (duration === "daily" ? 0 : 6) * 24 * 60 * 60 * 1000
  }
  if (Number.isNaN(stopMillis)) {
    return result
  }
  const cursor = new Date(start.getTime())
  while (cursor.getTime() <= stopMillis) {
    result.push(cursor.toISOString().slice(0, 10))
    cursor.setUTCDate(cursor.getUTCDate() + 1)
  }
  return result
}

function parseSummaries(raw: unknown): MealPlanSummary[] {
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

function MacroChip({ label, value }: { label: string; value: string }) {
  return (
    <span className="inline-flex items-center gap-1 rounded-full border border-border bg-muted/60 px-2.5 py-0.5 text-xs font-medium text-foreground">
      <span className="text-muted-foreground">{label}:</span>
      <span>{value}</span>
    </span>
  )
}

export function MealPlanWorkspaceClient({ userEmail }: MealPlanWorkspaceClientProps) {
  const router = useRouter()

  const [plans, setPlans] = useState<MealPlanSummary[]>([])
  const [selectedPlanId, setSelectedPlanId] = useState<string | null>(null)
  const [detail, setDetail] = useState<MealPlanDetailWithEnhancedMetrics | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [busyAction, setBusyAction] = useState<string | null>(null)

  // Generator form
  const [title, setTitle] = useState("")
  const [duration, setDuration] = useState<"daily" | "weekly">("weekly")
  const [startDate, setStartDate] = useState(todayIsoDate())
  const [presetId, setPresetId] = useState("3-meals")
  const [customSlots, setCustomSlots] = useState<Record<MealType, boolean>>({
    breakfast: true,
    lunch: true,
    dinner: true,
    snack: false,
  })
  const [generatorError, setGeneratorError] = useState<string | null>(null)

  // Interactive state
  const [swapSource, setSwapSource] = useState<{ entryId: string; title: string } | null>(null)
  const [versionsOpen, setVersionsOpen] = useState(false)
  const [manualDay, setManualDay] = useState<string | null>(null)
  const [showTrace, setShowTrace] = useState(false)
  const [deleteDialogOpen, setDeleteDialogOpen] = useState(false)

  const applyDetail = useCallback((raw: unknown): MealPlanDetailWithEnhancedMetrics | null => {
    const parsed = mealPlanDetailWithEnhancedMetricsSchema.safeParse(raw)
    if (!parsed.success) {
      showAPIResponseToast({
        type: "error",
        title: "Invalid Response",
        message: "Could not parse the meal plan from the server.",
      })
      return null
    }
    setDetail(parsed.data)
    return parsed.data
  }, [])

  const fetchDetail = useCallback(
    async (planId: string) => {
      const response = await axios.get<unknown>(`/api/nutrition/meal-plans/${planId}`, {
        withCredentials: true,
      })
      applyDetail(response.data)
    },
    [applyDetail]
  )

  const fetchPlans = useCallback(async () => {
    const response = await axios.get<unknown>("/api/nutrition/meal-plans", {
      withCredentials: true,
    })
    const parsed = parseSummaries(response.data)
    setPlans(parsed)
    return parsed
  }, [])

  // Initial load: fetch plan summaries, then the first plan's detail.
  useEffect(() => {
    let cancelled = false

    axios
      .get<unknown>("/api/nutrition/meal-plans", { withCredentials: true })
      .then((response) => {
        if (cancelled) {
          return
        }
        const parsed = parseSummaries(response.data)
        setPlans(parsed)
        const firstId = parsed[0]?.id ?? null
        setSelectedPlanId(firstId)
        if (firstId) {
          return axios.get<unknown>(`/api/nutrition/meal-plans/${firstId}`, {
            withCredentials: true,
          })
        }
        return null
      })
      .then((detailResponse) => {
        if (cancelled || !detailResponse) {
          return
        }
        applyDetail(detailResponse.data)
      })
      .catch((error: unknown) => {
        if (cancelled) {
          return
        }
        if (axios.isAxiosError(error) && error.response?.status === 401) {
          router.replace("/")
          router.refresh()
          return
        }
        setLoadError(extractApiErrorMessage(error, "Unable to load meal plans right now."))
      })
      .finally(() => {
        if (!cancelled) {
          setIsLoading(false)
        }
      })

    return () => {
      cancelled = true
    }
  }, [applyDetail, router])

  const resolvedStructure = useMemo<MealType[]>(() => {
    if (presetId !== "custom") {
      return PRESETS.find((preset) => preset.id === presetId)?.structure ?? PRESETS[0].structure
    }
    return CUSTOM_SLOT_ORDER.filter((slot) => customSlots[slot])
  }, [presetId, customSlots])

  const mealsPerDay = useMemo(
    () => resolvedStructure.filter((slot) => slot !== "snack").length,
    [resolvedStructure]
  )
  const snacksPerDay = useMemo(
    () => resolvedStructure.filter((slot) => slot === "snack").length,
    [resolvedStructure]
  )

  const dailyTotals = useMemo(
    () => (detail ? parseDailyTotals(detail.dailyTotalsJson) : {}),
    [detail]
  )

  const pipelineSteps = useMemo<MealPlanPipelineStep[]>(
    () => (detail ? parsePipelineSteps(detail.pipelineStepsJson) : []),
    [detail]
  )

  const planDays = useMemo<string[]>(() => {
    if (!detail) {
      return []
    }
    const days = new Set<string>()
    for (const entry of detail.entries ?? []) {
      days.add(entry.dayDate)
    }
    for (const key of Object.keys(dailyTotals)) {
      days.add(key)
    }
    for (const day of enumerateDateRange(detail.startDate, detail.endDate ?? "", detail.duration)) {
      days.add(day)
    }
    return Array.from(days).sort()
  }, [detail, dailyTotals])

  const entriesByDay = useMemo<Record<string, MealPlanEntry[]>>(() => {
    const map: Record<string, MealPlanEntry[]> = {}
    if (detail) {
      for (const entry of detail.entries ?? []) {
        if (!map[entry.dayDate]) {
          map[entry.dayDate] = []
        }
        map[entry.dayDate].push(entry)
      }
    }
    for (const day of Object.keys(map)) {
      map[day].sort((left, right) => (left.slotIndex ?? 0) - (right.slotIndex ?? 0))
    }
    return map
  }, [detail])

  function handleSelectPlan(planId: string) {
    setSelectedPlanId(planId)
    setSwapSource(null)
    setIsLoading(true)
    setLoadError(null)
    axios
      .get<unknown>(`/api/nutrition/meal-plans/${planId}`, { withCredentials: true })
      .then((response) => applyDetail(response.data))
      .catch((error: unknown) => {
        if (axios.isAxiosError(error) && error.response?.status === 401) {
          router.replace("/")
          router.refresh()
          return
        }
        setLoadError(extractApiErrorMessage(error, "Unable to load this meal plan."))
      })
      .finally(() => setIsLoading(false))
  }

  async function handleGenerate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setGeneratorError(null)

    // Reject past start dates before the schema guard so users get a clear, specific message
    // (the HTML `min` attribute is only a soft hint and can be bypassed).
    if (startDate < todayIsoDate()) {
      setGeneratorError(
        "Start date cannot be in the past. Please choose today or a future date."
      )
      return
    }

    const payload = {
      title,
      duration,
      startDate,
      mealsPerDay,
      snacksPerDay,
      mealStructure: resolvedStructure,
    }
    const validated = generateMealPlanSchema.safeParse(payload)
    if (!validated.success) {
      setGeneratorError(validated.error.issues[0]?.message ?? "Please review the generator inputs.")
      return
    }

    setBusyAction("generate")
    try {
      const response = await axios.post<unknown>("/api/nutrition/meal-plans/generate", validated.data, {
        withCredentials: true,
      })
      const parsed = applyDetail(response.data)
      if (parsed) {
        setSelectedPlanId(parsed.id)
        setTitle("")
      }
      // Refresh the saved-plans list so the new plan appears in the selector.
      await fetchPlans()
      showAPIResponseToast({
        type: "success",
        title: "Meal Plan Generated",
        message: `Your ${duration} meal plan is ready.`,
      })
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Generation Failed",
        message: extractApiErrorMessage(error, "Unable to generate a meal plan right now."),
      })
    } finally {
      setBusyAction(null)
    }
  }

  async function handleDeletePlan() {
    if (!selectedPlanId) {
      return
    }
    setDeleteDialogOpen(false)
    setBusyAction("delete")
    try {
      await axios.delete(`/api/nutrition/meal-plans/${selectedPlanId}`, { withCredentials: true })
      const remaining = await fetchPlans()
      const nextId = remaining[0]?.id ?? null
      setSelectedPlanId(nextId)
      setDetail(null)
      if (nextId) {
        await fetchDetail(nextId)
      }
      showAPIResponseToast({ type: "info", title: "Meal Plan Deleted", message: "The meal plan was removed." })
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Delete Failed",
        message: extractApiErrorMessage(error, "Unable to delete this meal plan."),
      })
    } finally {
      setBusyAction(null)
    }
  }

  async function handleRegenerateWholePlan() {
    if (!selectedPlanId) {
      return
    }
    setBusyAction("regenerate-plan")
    try {
      const response = await axios.post<unknown>(
        `/api/nutrition/meal-plans/${selectedPlanId}/regenerate`,
        undefined,
        { withCredentials: true }
      )
      applyDetail(response.data)
      showAPIResponseToast({
        type: "success",
        title: "Plan Regenerated",
        message: "A fresh version of this meal plan was generated.",
      })
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Regeneration Failed",
        message: extractApiErrorMessage(error, "Unable to regenerate this meal plan."),
      })
    } finally {
      setBusyAction(null)
    }
  }

  async function handleRegenerateEntry(entryId: string) {
    if (!selectedPlanId) {
      return
    }
    setBusyAction(`regenerate-${entryId}`)
    try {
      const response = await axios.post<unknown>(
        `/api/nutrition/meal-plans/${selectedPlanId}/entries/${entryId}/regenerate`,
        undefined,
        { withCredentials: true }
      )
      applyDetail(response.data)
      showAPIResponseToast({
        type: "success",
        title: "Meal Regenerated",
        message: "A replacement meal was generated for this slot.",
      })
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Regeneration Failed",
        message: extractApiErrorMessage(error, "Unable to regenerate this meal."),
      })
    } finally {
      setBusyAction(null)
    }
  }

  async function performSwap(targetEntryId: string) {
    if (!selectedPlanId || !swapSource) {
      return
    }
    if (swapSource.entryId === targetEntryId) {
      setSwapSource(null)
      return
    }
    setBusyAction("swap")
    try {
      const response = await axios.post<unknown>(
        `/api/nutrition/meal-plans/${selectedPlanId}/entries/swap`,
        { entryIdA: swapSource.entryId, entryIdB: targetEntryId },
        { withCredentials: true }
      )
      applyDetail(response.data)
      showAPIResponseToast({ type: "success", title: "Meals Swapped", message: "The two meals were swapped." })
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Swap Failed",
        message: extractApiErrorMessage(error, "Unable to swap these meals."),
      })
    } finally {
      setBusyAction(null)
      setSwapSource(null)
    }
  }

  async function handleSelectAlternative(entryId: string, alternativeRecipeId: string) {
    if (!selectedPlanId) {
      return
    }
    setBusyAction(`alternative-${entryId}`)
    try {
      const response = await axios.post<unknown>(
        `/api/nutrition/meal-plans/${selectedPlanId}/entries/${entryId}/select-alternative`,
        { alternativeRecipeId },
        { withCredentials: true }
      )
      applyDetail(response.data)
      showAPIResponseToast({
        type: "success",
        title: "Alternative Selected",
        message: "The meal was swapped for the selected alternative.",
      })
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Swap Failed",
        message: extractApiErrorMessage(error, "Unable to select this alternative."),
      })
    } finally {
      setBusyAction(null)
    }
  }

  async function generateShoppingList(sourceType: "meal_plan" | "meal", sourceId: string) {
    const validated = generateShoppingListSchema.safeParse({ sourceType, sourceId })
    if (!validated.success) {
      showAPIResponseToast({
        type: "error",
        title: "Validation Error",
        message: validated.error.issues[0]?.message ?? "Invalid shopping list request.",
      })
      return
    }
    setBusyAction(`shopping-${sourceType}-${sourceId}`)
    try {
      const response = await axios.post<unknown>(
        "/api/nutrition/shopping-lists/generate",
        validated.data,
        { withCredentials: true }
      )
      const id = (response.data as { id?: unknown })?.id
      if (typeof id !== "string") {
        showAPIResponseToast({
          type: "error",
          title: "Invalid Response",
          message: "Could not read the new shopping list ID from the server.",
        })
        return
      }
      router.push(`/nutrition/shopping-list?id=${encodeURIComponent(id)}`)
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Shopping List Failed",
        message: extractApiErrorMessage(error, "Unable to generate a shopping list right now."),
      })
    } finally {
      setBusyAction(null)
    }
  }

  const isBusy = busyAction !== null

  return (
    <AuthenticatedAppShell
      pageTitle="Meal Planner Workspace"
      pageSubtitle="Generate, customize, and track your daily or weekly meal plans."
      userEmail={userEmail}
      headerActions={
        detail && !isLoading ? (
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={isBusy}
            onClick={() => setVersionsOpen(true)}
          >
            <RefreshCw className="size-3.5" aria-hidden="true" />
            <span className="hidden sm:inline">Version History (v{detail.currentVersion ?? 1})</span>
          </Button>
        ) : undefined
      }
    >
      {/* Generator panel */}
        <section
          aria-label="Generate a meal plan"
          className="rounded-2xl border border-border/80 bg-card p-5 shadow-sm"
        >
          <div className="flex items-center gap-2.5 border-b border-border/60 pb-3">
            <span className="rounded-lg bg-primary/10 p-1.5 text-primary">
              <Sparkles className="size-4" />
            </span>
            <h2 className="text-xl font-bold tracking-tight text-balance text-foreground">Generate AI Meal Plan</h2>
          </div>

          <form className="mt-4 flex flex-col gap-4" onSubmit={handleGenerate} noValidate>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
              <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                Title
                <Input
                  value={title}
                  maxLength={100}
                  placeholder="e.g., High-Protein Week"
                  onChange={(event) => setTitle(event.target.value)}
                />
              </label>

              <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                Duration
                <select
                  className={SELECT_FIELD_CLASS}
                  value={duration}
                  onChange={(event) => setDuration(event.target.value as "daily" | "weekly")}
                >
                  <option value="daily">Daily</option>
                  <option value="weekly">Weekly</option>
                </select>
              </label>

              <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                Start date
                <Input
                  type="date"
                  min={todayIsoDate()}
                  value={startDate}
                  onChange={(event) => setStartDate(event.target.value)}
                />
              </label>
            </div>

            {/* Structure presets + custom toggles */}
            <div className="flex flex-col gap-2">
              <span className="text-sm font-semibold text-foreground">
                Meal structure
              </span>
              <div className="flex flex-wrap gap-1.5">
                {PRESETS.map((preset) => (
                  <button
                    key={preset.id}
                    type="button"
                    onClick={() => setPresetId(preset.id)}
                    className={`rounded-full border px-3 py-1 text-xs transition-colors ${
                      presetId === preset.id
                        ? "border-primary bg-primary/15 font-medium text-foreground"
                        : "border-border/70 bg-background text-muted-foreground hover:border-border hover:text-foreground"
                    }`}
                  >
                    {preset.label}
                  </button>
                ))}
                <button
                  type="button"
                  onClick={() => setPresetId("custom")}
                  className={`rounded-full border px-3 py-1 text-xs transition-colors ${
                    presetId === "custom"
                      ? "border-primary bg-primary/15 font-medium text-foreground"
                      : "border-border/70 bg-background text-muted-foreground hover:border-border hover:text-foreground"
                  }`}
                >
                  Custom
                </button>
              </div>

              {presetId === "custom" && (
                <div className="flex flex-wrap gap-1.5 pt-1">
                  {CUSTOM_SLOT_ORDER.map((slot) => (
                    <button
                      key={slot}
                      type="button"
                      onClick={() =>
                        setCustomSlots((previous) => ({ ...previous, [slot]: !previous[slot] }))
                      }
                      className={`rounded-full border px-3 py-1 text-xs capitalize transition-colors ${
                        customSlots[slot]
                          ? "border-primary bg-primary/15 font-medium text-foreground"
                          : "border-border/70 bg-background text-muted-foreground hover:border-border hover:text-foreground"
                      }`}
                    >
                      {customSlots[slot] ? `✓ ${slot}` : slot}
                    </button>
                  ))}
                </div>
              )}

              <p className="text-sm leading-relaxed text-muted-foreground">
                {mealsPerDay} meal{mealsPerDay === 1 ? "" : "s"} · {snacksPerDay} snack
                {snacksPerDay === 1 ? "" : "s"}
              </p>
            </div>

            {generatorError && (
              <div className="flex items-center gap-2 rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
                <AlertCircle className="size-4 shrink-0" />
                <span>{generatorError}</span>
              </div>
            )}

            <div className="flex justify-end">
              <Button type="submit" disabled={isBusy}>
                {busyAction === "generate" ? (
                  <Loader2 className="size-4 animate-spin" />
                ) : (
                  <Sparkles className="size-4 text-primary-foreground/80" />
                )}
                {busyAction === "generate" ? "Generating..." : "Generate AI Meal Plan"}
              </Button>
            </div>
          </form>
        </section>

        {/* Saved plans selector & actions */}
        {plans.length > 0 && (
          <section
            aria-label="Saved meal plans"
            className="flex flex-col gap-3 rounded-2xl border border-border/80 bg-card p-4 shadow-sm sm:flex-row sm:items-end sm:justify-between"
          >
            <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground sm:min-w-64 sm:flex-1">
              Saved plans
              <select
                className={SELECT_FIELD_CLASS}
                value={selectedPlanId ?? ""}
                onChange={(event) => handleSelectPlan(event.target.value)}
              >
                {plans.map((plan) => (
                  <option key={plan.id} value={plan.id}>
                    {plan.title} ({plan.duration})
                  </option>
                ))}
              </select>
            </label>

            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={isBusy || !selectedPlanId}
                onClick={() => void handleRegenerateWholePlan()}
              >
                {busyAction === "regenerate-plan" ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <RefreshCw className="size-3.5" />
                )}
                Regenerate Whole Plan
              </Button>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={isBusy || !selectedPlanId || !detail}
                onClick={() => {
                  if (detail) {
                    void generateShoppingList("meal_plan", detail.id)
                  }
                }}
              >
                <ShoppingCart className="size-3.5" />
                Generate Shopping List
              </Button>
              <Button
                type="button"
                variant="destructive"
                size="sm"
                disabled={isBusy || !selectedPlanId}
                onClick={() => setDeleteDialogOpen(true)}
              >
                <Trash2 className="size-3.5" />
                Delete
              </Button>
            </div>
          </section>
        )}

        {/* Fallback banner */}
        {detail?.fallbackUsed && (
          <div className="flex items-start gap-2 rounded-xl border border-amber-500/40 bg-amber-500/10 px-4 py-3 text-sm text-amber-800 dark:text-amber-200">
            <AlertCircle className="mt-0.5 size-4 shrink-0" />
            <span className="text-sm leading-relaxed text-pretty">
              A deterministic fallback was used to produce this plan (the AI pipeline was
              unavailable or rate-limited).
            </span>
          </div>
        )}

        {/* Collapsible pipeline trace */}
        {detail && pipelineSteps.length > 0 && (
          <section
            aria-label="AI pipeline trace"
            className="rounded-2xl border border-border/80 bg-card shadow-sm"
          >
            <button
              type="button"
              onClick={() => setShowTrace((previous) => !previous)}
              className="flex w-full items-center justify-between gap-2 px-4 py-3 text-left"
            >
              <span className="flex min-w-0 flex-col gap-1">
                <span className="inline-flex items-center gap-2.5 text-xl font-bold tracking-tight text-balance text-foreground">
                  <span className="rounded-lg bg-primary/10 p-1.5 text-primary">
                    <Sparkles className="size-4 shrink-0" />
                  </span>
                  How AI Built Your Meal Plan (5-Step Process)
                </span>
                <span className="max-w-[65ch] text-sm font-normal leading-relaxed text-foreground/90 text-pretty break-words">
                  Each step builds on the previous step&apos;s output — combining RAG recipes and
                  function calling for exact nutrition.
                </span>
              </span>
              {showTrace ? (
                <ChevronUp className="size-4 shrink-0 text-muted-foreground" />
              ) : (
                <ChevronDown className="size-4 shrink-0 text-muted-foreground" />
              )}
            </button>

            {showTrace && (
              <ol className="flex flex-col gap-2 border-t border-border/60 px-4 py-3">
                {pipelineSteps.map((step) => {
                  const display = resolvePipelineStepDisplay(step.stepName)
                  const usedFallback = Boolean(step.fallbackUsed)
                  return (
                    <li key={step.stepNumber} className="rounded-xl border border-border bg-background/60 p-3">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="text-base font-semibold text-balance text-foreground">
                          {step.stepNumber}. {display.title}
                        </span>
                        <span
                          className={`inline-flex min-h-6 items-center rounded-full border px-2.5 py-0.5 text-xs font-medium ${
                            usedFallback
                              ? "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300"
                              : "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300"
                          }`}
                        >
                          {usedFallback ? "Deterministic Fallback" : "Live AI"}
                        </span>
                      </div>
                      <p className="mt-1 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">{display.description}</p>
                      {step.summary && <p className="mt-1.5 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">{step.summary}</p>}
                      <p className="mt-2 border-t border-border/60 pt-1.5 text-xs text-muted-foreground">
                        {step.modelUsed || "—"} · Temp {step.temperature ?? "—"} · Top-P{" "}
                        {step.topP ?? "—"} · Cache {step.promptCacheHitTokens ?? 0} hits /{" "}
                        {step.promptCacheMissTokens ?? 0} misses
                      </p>
                    </li>
                  )
                })}
              </ol>
            )}
          </section>
        )}

        {/* Collapsible Q5 enhanced metrics */}
        {detail && <EnhancedMealPlanMetricsCard enhancedMetrics={detail.enhancedMetrics} />}

        {/* Loading / error / empty states */}
        {isLoading ? (
          <div className="flex min-h-64 flex-col items-center justify-center gap-3 rounded-2xl border border-border/80 bg-card p-8 shadow-sm">
            <Loader2 className="size-6 animate-spin text-primary" />
            <p className="text-sm text-muted-foreground">Loading your meal plans...</p>
          </div>
        ) : loadError ? (
          <div className="flex flex-col items-center justify-center gap-4 rounded-2xl border border-destructive/40 bg-card p-8 text-center shadow-sm">
            <div className="flex items-center gap-2 text-sm text-destructive">
              <AlertCircle className="size-4 shrink-0" />
              <span>{loadError}</span>
            </div>
            <Button type="button" variant="outline" size="sm" onClick={() => window.location.reload()}>
              <RefreshCw className="size-4" />
              Try Again
            </Button>
          </div>
        ) : !detail || planDays.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-3 rounded-2xl border border-dashed border-border bg-card p-10 text-center shadow-sm">
            <CalendarDays className="size-8 text-muted-foreground" />
            <p className="text-base font-semibold text-balance text-foreground">No meal plans yet</p>
            <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
              Use the generator above to create your first AI-powered daily or weekly meal plan.
            </p>
          </div>
        ) : (
          <div className="flex flex-col gap-6">
            {planDays.map((day) => {
              const totals = dailyTotals[day]
              const entries = entriesByDay[day] ?? []
              return (
                <DaySection
                  key={day}
                  day={day}
                  totals={totals}
                  entries={entries}
                  isBusy={isBusy}
                  busyAction={busyAction}
                  swapSource={swapSource}
                  onAddManual={() => setManualDay(day)}
                  onBeginSwap={(entry) => setSwapSource({ entryId: entry.id, title: entry.title })}
                  onCancelSwap={() => setSwapSource(null)}
                  onSwapHere={(entryId) => void performSwap(entryId)}
                  onRegenerate={(entryId) => void handleRegenerateEntry(entryId)}
                  onSelectAlternative={(entryId, alternativeId) =>
                    void handleSelectAlternative(entryId, alternativeId)
                  }
                  onShoppingList={(entryId) => void generateShoppingList("meal", entryId)}
                />
              )
            })}
          </div>
        )}
      {manualDay && selectedPlanId && (
        <ManualMealModal
          planId={selectedPlanId}
          days={planDays}
          open
          onOpenChange={(open) => {
            if (!open) {
              setManualDay(null)
            }
          }}
          onAdded={applyDetail}
        />
      )}

      {selectedPlanId && (
        <VersionHistoryDrawer
          planId={selectedPlanId}
          open={versionsOpen}
          onOpenChange={setVersionsOpen}
          onRestored={applyDetail}
        />
      )}

      <Dialog
        open={deleteDialogOpen}
        onOpenChange={(open) => setDeleteDialogOpen(open)}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2.5 text-xl font-bold tracking-tight text-balance">
              <Trash2 className="size-4 text-destructive" />
              Delete Meal Plan
            </DialogTitle>
            <DialogDescription className="text-left text-sm leading-relaxed text-foreground/90 text-pretty">
              This will permanently delete the selected meal plan. This action cannot be undone.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter className="gap-2 sm:gap-2">
            <Button
              type="button"
              variant="outline"
              disabled={isBusy}
              onClick={() => setDeleteDialogOpen(false)}
            >
              Cancel
            </Button>
            <Button
              type="button"
              variant="destructive"
              disabled={isBusy}
              onClick={() => void handleDeletePlan()}
            >
              {busyAction === "delete" ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <Trash2 className="size-3.5" />
              )}
              Delete Meal Plan
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </AuthenticatedAppShell>
  )
}

interface DaySectionProps {
  day: string
  totals: NutritionValues | undefined
  entries: MealPlanEntry[]
  isBusy: boolean
  busyAction: string | null
  swapSource: { entryId: string; title: string } | null
  onAddManual: () => void
  onBeginSwap: (entry: MealPlanEntry) => void
  onCancelSwap: () => void
  onSwapHere: (entryId: string) => void
  onRegenerate: (entryId: string) => void
  onSelectAlternative: (entryId: string, alternativeId: string) => void
  onShoppingList: (entryId: string) => void
}

function DaySection({
  day,
  totals,
  entries,
  isBusy,
  busyAction,
  swapSource,
  onAddManual,
  onBeginSwap,
  onCancelSwap,
  onSwapHere,
  onRegenerate,
  onSelectAlternative,
  onShoppingList,
}: DaySectionProps) {
  return (
    <section aria-label={`Meals for ${day}`} className="rounded-2xl border border-border/80 bg-card p-5 shadow-sm">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border/60 pb-3">
        <h2 className="text-xl font-bold tracking-tight text-balance text-foreground">{day}</h2>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground">
          {totals ? (
            <>
              <span className="inline-flex items-center gap-1 font-medium text-amber-600 dark:text-amber-400">
                <Flame className="size-3.5" />
                {Math.round(totals.calories)} kcal
              </span>
              <span>{formatMacroSummary(totals)}</span>
            </>
          ) : (
            <span>No daily totals available</span>
          )}
        </div>
        <Button type="button" variant="outline" size="sm" disabled={isBusy} onClick={onAddManual}>
          <Plus className="size-3.5" />
          Add Manual Meal
        </Button>
      </div>

      {entries.length === 0 ? (
        <p className="pt-3 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">No meals scheduled for this day.</p>
      ) : (
        <div className="mt-3 flex flex-col gap-3">
          {entries.map((entry) => (
            <MealCard
              key={entry.id}
              entry={entry}
              isBusy={isBusy}
              busyAction={busyAction}
              isSwapSource={swapSource?.entryId === entry.id}
              isSwapActive={swapSource !== null}
              onBeginSwap={() => onBeginSwap(entry)}
              onCancelSwap={onCancelSwap}
              onSwapHere={() => onSwapHere(entry.id)}
              onRegenerate={() => onRegenerate(entry.id)}
              onSelectAlternative={(alternativeId) => onSelectAlternative(entry.id, alternativeId)}
              onShoppingList={() => onShoppingList(entry.id)}
            />
          ))}
        </div>
      )}
    </section>
  )
}

interface MealCardProps {
  entry: MealPlanEntry
  isBusy: boolean
  busyAction: string | null
  isSwapSource: boolean
  isSwapActive: boolean
  onBeginSwap: () => void
  onCancelSwap: () => void
  onSwapHere: () => void
  onRegenerate: () => void
  onSelectAlternative: (alternativeId: string) => void
  onShoppingList: () => void
}

function MealCard({
  entry,
  isBusy,
  busyAction,
  isSwapSource,
  isSwapActive,
  onBeginSwap,
  onCancelSwap,
  onSwapHere,
  onRegenerate,
  onSelectAlternative,
  onShoppingList,
}: MealCardProps) {
  const perServing = parseMealPlanNutrition(entry.nutritionJson)
  const scaled = computeScaledMealNutrition(perServing, entry.servings ?? 1)
  // Drop malformed alternatives whose titles are blank so they never render as empty pills.
  const alternatives = parseMealPlanAlternatives(entry.alternativesJson).filter(
    (alternative) => alternative.title.trim().length > 0
  )
  const imagePath = resolveRecipeImagePath(entry.imagePath ?? "", entry.mealType, entry.cuisine ?? "")
  const canLinkRecipe = !entry.isManual && Boolean(entry.recipeId)

  const titleNode = canLinkRecipe ? (
    <Link
      href={`/nutrition/recipes/${entry.recipeId}`}
      className="text-base font-semibold text-balance text-foreground underline-offset-4 hover:text-primary hover:underline"
    >
      {entry.title}
    </Link>
  ) : (
    <span className="text-base font-semibold text-balance text-foreground">{entry.title}</span>
  )

  return (
    <article
      className={`rounded-xl border bg-background/60 p-4 shadow-sm transition-colors ${
        isSwapSource ? "border-primary ring-2 ring-primary/30" : "border-border"
      }`}
    >
      <div className="flex flex-col gap-3 sm:flex-row">
        <div className="relative h-20 w-full shrink-0 overflow-hidden rounded-lg bg-muted sm:w-28">
          <Image
            src={imagePath}
            alt={entry.title}
            width={160}
            height={112}
            className="h-20 w-full object-cover"
          />
        </div>

        <div className="min-w-0 flex-1 space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            {titleNode}
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
              <span className="inline-flex items-center gap-1">
                <Clock className="size-3" />
                {formatTimeFromIso(entry.scheduledTime)}
              </span>
              <span aria-hidden="true">&middot;</span>
              <span className="capitalize">{formatMealTypeLabel(entry.mealType)}</span>
              {entry.servings != null && (
                <>
                  <span aria-hidden="true">&middot;</span>
                  <span>{entry.servings} serving{entry.servings === 1 ? "" : "s"}</span>
                </>
              )}
              {entry.isManual && (
                <span className="rounded-full border border-border bg-muted/60 px-2.5 py-0.5 text-xs font-medium">
                  Manual
                </span>
              )}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <MacroChip label="kcal" value={`${Math.round(scaled.calories)}`} />
            <span className="inline-flex items-center rounded-full border border-border bg-muted/60 px-2.5 py-0.5 text-xs font-medium text-foreground">
              {formatMacroSummary(scaled)}
            </span>
          </div>

          {entry.summary && (
            <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">{entry.summary}</p>
          )}

          <div className="flex flex-wrap items-center gap-2 pt-1">
            {isSwapActive ? (
              isSwapSource ? (
                <Button type="button" variant="outline" size="sm" disabled={isBusy} onClick={onCancelSwap}>
                  <X className="size-3.5" />
                  Cancel Swap
                </Button>
              ) : (
                <Button type="button" variant="secondary" size="sm" disabled={isBusy} onClick={onSwapHere}>
                  <ArrowRightLeft className="size-3.5" />
                  Swap Here
                </Button>
              )
            ) : (
              <Button type="button" variant="outline" size="sm" disabled={isBusy} onClick={onBeginSwap}>
                <ArrowRightLeft className="size-3.5" />
                Swap
              </Button>
            )}

            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={isBusy}
              onClick={onRegenerate}
            >
              {busyAction === `regenerate-${entry.id}` ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <RefreshCw className="size-3.5" />
              )}
              Regenerate
            </Button>

            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={isBusy}
              onClick={onShoppingList}
            >
              <ShoppingCart className="size-3.5" />
              Shopping List
            </Button>
          </div>

          {alternatives.length > 0 && (
            <div className="flex flex-col gap-1.5 pt-1">
              <span className="text-sm font-semibold text-foreground">
                Alternatives ({alternatives.length})
              </span>
              <div className="flex flex-wrap gap-1.5">
                {alternatives.map((alternative, index) => (
                  <AlternativeButton
                    key={`${alternative.recipeId ?? "alt"}-${index}`}
                    alternative={alternative}
                    disabled={isBusy}
                    onClick={() => {
                      if (alternative.recipeId) {
                        onSelectAlternative(alternative.recipeId)
                      }
                    }}
                  />
                ))}
              </div>
            </div>
          )}
        </div>
      </div>
    </article>
  )
}

function AlternativeButton({
  alternative,
  disabled,
  onClick,
}: {
  alternative: MealPlanAlternative
  disabled: boolean
  onClick: () => void
}) {
  // Defensive guard: never render a pill for an alternative with a blank title.
  if (alternative.title.trim().length === 0) {
    return null
  }
  const enabled = Boolean(alternative.recipeId) && !disabled
  const scaledNutrition = alternative.nutrition
    ? computeScaledMealNutrition(alternative.nutrition, alternative.servings ?? 1)
    : null
  const macroSummary = scaledNutrition ? formatMacroSummary(scaledNutrition) : null

  const tooltipParts: string[] = []
  if (alternative.summary) {
    tooltipParts.push(alternative.summary)
  }
  if (macroSummary) {
    tooltipParts.push(macroSummary)
  }

  return (
    <button
      type="button"
      disabled={!enabled}
      onClick={onClick}
      title={tooltipParts.length > 0 ? tooltipParts.join(" · ") : alternative.title}
      className="inline-flex min-h-7 max-w-full items-center gap-1.5 rounded-full border border-border/70 bg-background px-2.5 py-1 text-sm text-muted-foreground transition-colors hover:border-primary hover:text-foreground disabled:cursor-not-allowed disabled:opacity-50"
    >
      <CheckCircle2 className="size-3 shrink-0" />
      <span className="truncate">{alternative.title}</span>
      {macroSummary && (
        <span className="shrink-0 text-xs text-muted-foreground/80">{macroSummary}</span>
      )}
    </button>
  )
}
