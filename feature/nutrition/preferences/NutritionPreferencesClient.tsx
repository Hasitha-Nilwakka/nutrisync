// Interactive client module for /nutrition/preferences (Slice 1A).
// Fetches GET /api/nutrition/preferences (with Part 1 HealthProfile pre-fill detection),
// supports POST /api/nutrition/preferences/suggest-defaults, and saves via PUT /api/nutrition/preferences.
"use client"

import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type KeyboardEvent,
  type MouseEvent,
} from "react"
import Link from "next/link"
import { useRouter } from "next/navigation"
import axios from "axios"
import { useForm, useWatch } from "react-hook-form"
import { zodResolver } from "@hookform/resolvers/zod"
import {
  AlertCircle,
  CheckCircle2,
  Clock,
  Flame,
  Globe,
  Info,
  Loader2,
  Plus,
  RefreshCw,
  Save,
  ShieldAlert,
  Sparkles,
  X,
} from "lucide-react"
import { AuthenticatedAppShell } from "@/components/layout/AuthenticatedAppShell"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { showAPIResponseToast } from "@/components/ui/showToast"
import {
  COMMON_IANA_TIMEZONES,
  MAX_CALORIE_TARGET,
  MAX_CARBS_GRAMS,
  MAX_FATS_GRAMS,
  MAX_MEAL_STRUCTURE_SLOTS,
  MAX_MEALS_PER_DAY,
  MAX_NUTRITION_TAG_COUNT,
  MAX_PROTEIN_GRAMS,
  MAX_SNACKS_PER_DAY,
  MIN_CALORIE_TARGET,
  MIN_CARBS_GRAMS,
  MIN_FATS_GRAMS,
  MIN_MEALS_PER_DAY,
  MIN_PROTEIN_GRAMS,
  MIN_SNACKS_PER_DAY,
  NUTRITION_ALLERGY_LABELS,
  NUTRITION_ALLERGY_OPTIONS,
  NUTRITION_DIETARY_PREFERENCE_LABELS,
  NUTRITION_DIETARY_PREFERENCE_OPTIONS,
  SUGGESTED_CUISINE_OPTIONS,
  buildDefaultMealStructure,
  buildIso8601MealTimeFromHHMM,
  calculateMacroCalorieSummary,
  defaultTimeHHMMForMealSlot,
  extractTimeHHMMFromIso8601,
  isValidIanaTimezone,
  isValidIso8601TimestampWithTimezone,
  nutritionCustomTagSchema,
  nutritionPreferencesInputSchema,
  nutritionPreferencesResponseSchema,
  nutritionSuggestedDefaultsResponseSchema,
  type NutritionAllergy,
  type NutritionDietaryPreference,
  type NutritionPreferencesInput,
  type NutritionPreferencesResponse,
  type NutritionProfileSummary,
} from "@/lib/schemas/nutritionPreferencesSchema"

export interface NutritionPreferencesClientProps {
  userEmail: string
}

interface AiSuggestionBannerState {
  rationale: string
  fallbackUsed: boolean
}

const DEFAULT_FORM_VALUES: NutritionPreferencesInput = {
  timezone: "UTC",
  dietaryPreferences: [],
  allergies: [],
  dislikedIngredients: [],
  cuisinePreferences: [],
  calorieTarget: 2000,
  macronutrientTargets: {
    protein: 120,
    carbs: 220,
    fats: 67,
  },
  mealsPerDay: 3,
  snacksPerDay: 1,
  mealStructure: ["breakfast", "lunch", "snack", "dinner"],
  preferredMealTimes: {
    breakfast: "2026-01-01T08:00:00Z",
    lunch: "2026-01-01T12:30:00Z",
    snack: "2026-01-01T16:00:00Z",
    dinner: "2026-01-01T19:00:00Z",
  },
}

function formatSnakeOrKebabLabel(raw: string): string {
  if (!raw) return "—"
  return raw
    .split(/[_-]/)
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(" ")
}

function resolveBrowserIanaTimezone(): string | null {
  try {
    const candidate = Intl.DateTimeFormat().resolvedOptions().timeZone
    if (candidate && isValidIanaTimezone(candidate)) {
      return candidate
    }
  } catch {
    return null
  }
  return null
}

function normalizeMealTimesForStructure(
  mealStructure: string[],
  existingTimes: Record<string, string>,
  timezone: string,
  reanchorOffsets = false
): Record<string, string> {
  const normalized: Record<string, string> = {}
  mealStructure.forEach((slot, index) => {
    const trimmedSlot = slot.trim()
    if (!trimmedSlot) {
      return
    }
    const currentIso = existingTimes[trimmedSlot]
    if (!reanchorOffsets && currentIso && isValidIso8601TimestampWithTimezone(currentIso)) {
      normalized[trimmedSlot] = currentIso
      return
    }
    const hhmm = extractTimeHHMMFromIso8601(
      currentIso,
      defaultTimeHHMMForMealSlot(trimmedSlot, index)
    )
    normalized[trimmedSlot] = buildIso8601MealTimeFromHHMM(hhmm, timezone)
  })
  return normalized
}

function mapResponseToFormValues(
  payload: NutritionPreferencesResponse,
  detectedBrowserTimezone: string | null
): NutritionPreferencesInput {
  const shouldAdoptBrowserTimezone =
    payload.needsConfirmation &&
    payload.timezone.toUpperCase() === "UTC" &&
    detectedBrowserTimezone !== null &&
    isValidIanaTimezone(detectedBrowserTimezone)

  const resolvedTimezone = shouldAdoptBrowserTimezone
    ? detectedBrowserTimezone
    : isValidIanaTimezone(payload.timezone)
      ? payload.timezone
      : detectedBrowserTimezone ?? "UTC"

  const resolvedMealStructure =
    payload.mealStructure.length > 0
      ? payload.mealStructure.slice(0, MAX_MEAL_STRUCTURE_SLOTS)
      : buildDefaultMealStructure(payload.mealsPerDay, payload.snacksPerDay)

  const resolvedMealTimes = normalizeMealTimesForStructure(
    resolvedMealStructure,
    payload.preferredMealTimes,
    resolvedTimezone,
    shouldAdoptBrowserTimezone
  )

  return {
    timezone: resolvedTimezone,
    dietaryPreferences: payload.dietaryPreferences,
    allergies: payload.allergies,
    dislikedIngredients: payload.dislikedIngredients,
    cuisinePreferences: payload.cuisinePreferences,
    calorieTarget: Math.min(
      MAX_CALORIE_TARGET,
      Math.max(MIN_CALORIE_TARGET, Math.round(payload.calorieTarget))
    ),
    macronutrientTargets: {
      protein: Math.min(
        MAX_PROTEIN_GRAMS,
        Math.max(MIN_PROTEIN_GRAMS, Math.round(payload.macronutrientTargets.protein))
      ),
      carbs: Math.min(
        MAX_CARBS_GRAMS,
        Math.max(MIN_CARBS_GRAMS, Math.round(payload.macronutrientTargets.carbs))
      ),
      fats: Math.min(
        MAX_FATS_GRAMS,
        Math.max(MIN_FATS_GRAMS, Math.round(payload.macronutrientTargets.fats))
      ),
    },
    mealsPerDay: Math.min(
      MAX_MEALS_PER_DAY,
      Math.max(MIN_MEALS_PER_DAY, Math.round(payload.mealsPerDay))
    ),
    snacksPerDay: Math.min(
      MAX_SNACKS_PER_DAY,
      Math.max(MIN_SNACKS_PER_DAY, Math.round(payload.snacksPerDay))
    ),
    mealStructure: resolvedMealStructure,
    preferredMealTimes: resolvedMealTimes,
  }
}

function parseCommaSeparatedTags(
  rawInput: string,
  existingItems: string[],
  maxItemLength: number,
  maxCount: number
): string[] {
  const candidates = rawInput
    .split(",")
    .map((entry) => entry.trim())
    .filter((entry) => entry.length > 0 && entry.length <= maxItemLength)

  if (candidates.length === 0) {
    return existingItems
  }

  const next = [...existingItems]
  const seenLower = new Set(existingItems.map((item) => item.toLowerCase()))

  for (const candidate of candidates) {
    if (next.length >= maxCount) {
      break
    }
    const lower = candidate.toLowerCase()
    if (!seenLower.has(lower)) {
      seenLower.add(lower)
      next.push(candidate)
    }
  }

  return next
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

export function NutritionPreferencesClient({ userEmail }: NutritionPreferencesClientProps) {
  const router = useRouter()
  const [isLoading, setIsLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [needsConfirmation, setNeedsConfirmation] = useState(false)
  const [confirmedFromProfileAt, setConfirmedFromProfileAt] = useState<string | null>(null)
  const [lastUpdatedAt, setLastUpdatedAt] = useState<string | null>(null)
  const [profileSummary, setProfileSummary] = useState<NutritionProfileSummary | null>(null)
  const [isSuggestingDefaults, setIsSuggestingDefaults] = useState(false)
  const [aiSuggestionBanner, setAiSuggestionBanner] = useState<AiSuggestionBannerState | null>(null)
  const [saveSuccessMessage, setSaveSuccessMessage] = useState<string | null>(null)

  const [dislikedDraft, setDislikedDraft] = useState("")
  const [cuisineDraft, setCuisineDraft] = useState("")
  const [customDietaryDraft, setCustomDietaryDraft] = useState("")
  const [customAllergyDraft, setCustomAllergyDraft] = useState("")
  const [customDietaryError, setCustomDietaryError] = useState<string | null>(null)
  const [customAllergyError, setCustomAllergyError] = useState<string | null>(null)
  const [newMealSlotDraft, setNewMealSlotDraft] = useState("")
  const [pendingNavigationHref, setPendingNavigationHref] = useState<string | null>(null)

  const {
    register,
    handleSubmit,
    reset,
    setValue,
    setError,
    clearErrors,
    getValues,
    control,
    formState: { errors, isSubmitting, isDirty },
  } = useForm<NutritionPreferencesInput>({
    resolver: zodResolver(nutritionPreferencesInputSchema),
    defaultValues: DEFAULT_FORM_VALUES,
    mode: "onChange",
  })

  const watchedTimezone = useWatch({ control, name: "timezone" }) ?? "UTC"
  const watchedDietaryPreferences = useWatch({ control, name: "dietaryPreferences" }) ?? []
  const watchedAllergies = useWatch({ control, name: "allergies" }) ?? []
  const watchedDislikedIngredients = useWatch({ control, name: "dislikedIngredients" }) ?? []
  const watchedCuisinePreferences = useWatch({ control, name: "cuisinePreferences" }) ?? []
  const watchedCalorieTarget = useWatch({ control, name: "calorieTarget" }) ?? 2000
  const watchedProtein = useWatch({ control, name: "macronutrientTargets.protein" }) ?? 120
  const watchedCarbs = useWatch({ control, name: "macronutrientTargets.carbs" }) ?? 220
  const watchedFats = useWatch({ control, name: "macronutrientTargets.fats" }) ?? 67
  const watchedMealsPerDay = useWatch({ control, name: "mealsPerDay" }) ?? 3
  const watchedSnacksPerDay = useWatch({ control, name: "snacksPerDay" }) ?? 1
  const watchedMealStructure = useWatch({ control, name: "mealStructure" }) ?? []
  const watchedPreferredMealTimes = useWatch({ control, name: "preferredMealTimes" }) ?? {}

  const selectableTimezones = useMemo(() => {
    const ordered = new Set<string>()
    const browserTz = resolveBrowserIanaTimezone()
    if (browserTz) {
      ordered.add(browserTz)
    }
    if (watchedTimezone && isValidIanaTimezone(watchedTimezone)) {
      ordered.add(watchedTimezone)
    }
    for (const commonTz of COMMON_IANA_TIMEZONES) {
      ordered.add(commonTz)
    }
    try {
      if (typeof Intl.supportedValuesOf === "function") {
        for (const tz of Intl.supportedValuesOf("timeZone")) {
          if (isValidIanaTimezone(tz)) {
            ordered.add(tz)
          }
        }
      }
    } catch {
      // Fallback to COMMON_IANA_TIMEZONES if Intl.supportedValuesOf is unavailable
    }
    return Array.from(ordered)
  }, [watchedTimezone])

  const macroSummary = useMemo(
    () =>
      calculateMacroCalorieSummary(
        {
          protein: Number(watchedProtein),
          carbs: Number(watchedCarbs),
          fats: Number(watchedFats),
        },
        Number(watchedCalorieTarget)
      ),
    [watchedProtein, watchedCarbs, watchedFats, watchedCalorieTarget]
  )

  const applyFetchedPreferencesPayload = useCallback(
    (rawPayload: unknown) => {
      const parsed = nutritionPreferencesResponseSchema.safeParse(rawPayload)
      if (!parsed.success) {
        setLoadError("Received an unexpected nutrition preferences payload from the server.")
        return
      }

      const browserTz = resolveBrowserIanaTimezone()
      const mappedValues = mapResponseToFormValues(parsed.data, browserTz)
      reset(mappedValues)
      setNeedsConfirmation(parsed.data.needsConfirmation)
      setConfirmedFromProfileAt(parsed.data.confirmedFromProfileAt)
      setLastUpdatedAt(parsed.data.updatedAt)
      setProfileSummary(parsed.data.profileSummary)
      setLoadError(null)
    },
    [reset]
  )

  const fetchPreferences = useCallback(async () => {
    setIsLoading(true)
    setLoadError(null)

    try {
      const response = await axios.get<unknown>("/api/nutrition/preferences", {
        withCredentials: true,
      })
      applyFetchedPreferencesPayload(response.data)
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      setLoadError(
        extractApiErrorMessage(error, "Unable to load your nutrition preferences right now.")
      )
    } finally {
      setIsLoading(false)
    }
  }, [applyFetchedPreferencesPayload, router])

  useEffect(() => {
    let cancelled = false

    axios
      .get<unknown>("/api/nutrition/preferences", {
        withCredentials: true,
      })
      .then((response) => {
        if (!cancelled) {
          applyFetchedPreferencesPayload(response.data)
        }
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
        setLoadError(
          extractApiErrorMessage(error, "Unable to load your nutrition preferences right now.")
        )
      })
      .finally(() => {
        if (!cancelled) {
          setIsLoading(false)
        }
      })

    return () => {
      cancelled = true
    }
  }, [applyFetchedPreferencesPayload, router])

  const handleTimezoneChange = (nextTimezone: string) => {
    setValue("timezone", nextTimezone, { shouldDirty: true, shouldValidate: true })
    if (isValidIanaTimezone(nextTimezone)) {
      const currentStructure = getValues("mealStructure")
      const currentTimes = getValues("preferredMealTimes")
      const updatedTimes = normalizeMealTimesForStructure(
        currentStructure,
        currentTimes,
        nextTimezone,
        true
      )
      setValue("preferredMealTimes", updatedTimes, { shouldDirty: true, shouldValidate: true })
    }
  }

  const toggleDietaryPreference = (slug: NutritionDietaryPreference) => {
    const next = watchedDietaryPreferences.includes(slug)
      ? watchedDietaryPreferences.filter((item) => item !== slug)
      : [...watchedDietaryPreferences, slug]
    setValue("dietaryPreferences", next, { shouldDirty: true, shouldValidate: true })
  }

  const toggleAllergy = (slug: NutritionAllergy) => {
    const next = watchedAllergies.includes(slug)
      ? watchedAllergies.filter((item) => item !== slug)
      : [...watchedAllergies, slug]
    setValue("allergies", next, { shouldDirty: true, shouldValidate: true })
  }

  const isCanonicalDietaryPreference = (value: string): boolean =>
    (NUTRITION_DIETARY_PREFERENCE_OPTIONS as readonly string[]).includes(value)

  const isCanonicalAllergy = (value: string): boolean =>
    (NUTRITION_ALLERGY_OPTIONS as readonly string[]).includes(value)

  const customDietaryPreferences = watchedDietaryPreferences.filter(
    (item) => !isCanonicalDietaryPreference(item)
  )
  const customAllergies = watchedAllergies.filter((item) => !isCanonicalAllergy(item))

  const addCustomTag = (
    rawDraft: string,
    currentValues: string[],
    canonicalCheck: (value: string) => boolean,
    field: "dietaryPreferences" | "allergies"
  ) => {
    const parsed = nutritionCustomTagSchema.safeParse(rawDraft)
    if (!parsed.success) {
      return parsed.error.issues[0]?.message ?? "Invalid custom tag"
    }
    const cleaned = parsed.data
    if (currentValues.length >= MAX_NUTRITION_TAG_COUNT) {
      return `Select at most ${MAX_NUTRITION_TAG_COUNT} items`
    }
    if (canonicalCheck(cleaned)) {
      return "This option is already available in the list above"
    }
    if (currentValues.some((item) => item.toLowerCase() === cleaned.toLowerCase())) {
      return "This custom tag is already selected"
    }
    setValue(field, [...currentValues, cleaned], { shouldDirty: true, shouldValidate: true })
    return null
  }

  const commitCustomDietaryDraft = () => {
    if (!customDietaryDraft.trim()) return
    const errorMessage = addCustomTag(
      customDietaryDraft,
      watchedDietaryPreferences,
      isCanonicalDietaryPreference,
      "dietaryPreferences"
    )
    setCustomDietaryError(errorMessage)
    if (!errorMessage) {
      setCustomDietaryDraft("")
    }
  }

  const commitCustomAllergyDraft = () => {
    if (!customAllergyDraft.trim()) return
    const errorMessage = addCustomTag(
      customAllergyDraft,
      watchedAllergies,
      isCanonicalAllergy,
      "allergies"
    )
    setCustomAllergyError(errorMessage)
    if (!errorMessage) {
      setCustomAllergyDraft("")
    }
  }

  const removeCustomTag = (
    target: string,
    field: "dietaryPreferences" | "allergies"
  ) => {
    const currentValues = field === "dietaryPreferences" ? watchedDietaryPreferences : watchedAllergies
    setValue(
      field,
      currentValues.filter((item) => item !== target),
      { shouldDirty: true, shouldValidate: true }
    )
  }

  const handleCustomDietaryKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Enter") {
      event.preventDefault()
      commitCustomDietaryDraft()
    }
  }

  const handleCustomAllergyKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Enter") {
      event.preventDefault()
      commitCustomAllergyDraft()
    }
  }

  const commitDislikedDraft = () => {
    if (!dislikedDraft.trim()) return
    const next = parseCommaSeparatedTags(dislikedDraft, watchedDislikedIngredients, 64, 50)
    setValue("dislikedIngredients", next, { shouldDirty: true, shouldValidate: true })
    setDislikedDraft("")
  }

  const handleDislikedKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Enter" || event.key === ",") {
      event.preventDefault()
      commitDislikedDraft()
    }
  }

  const removeDislikedIngredient = (target: string) => {
    setValue(
      "dislikedIngredients",
      watchedDislikedIngredients.filter((item) => item !== target),
      { shouldDirty: true, shouldValidate: true }
    )
  }

  const commitCuisineDraft = () => {
    if (!cuisineDraft.trim()) return
    const next = parseCommaSeparatedTags(cuisineDraft, watchedCuisinePreferences, 64, 30)
    setValue("cuisinePreferences", next, { shouldDirty: true, shouldValidate: true })
    setCuisineDraft("")
  }

  const handleCuisineKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Enter" || event.key === ",") {
      event.preventDefault()
      commitCuisineDraft()
    }
  }

  const toggleSuggestedCuisine = (cuisine: string) => {
    const exists = watchedCuisinePreferences.some(
      (item) => item.toLowerCase() === cuisine.toLowerCase()
    )
    const next = exists
      ? watchedCuisinePreferences.filter((item) => item.toLowerCase() !== cuisine.toLowerCase())
      : watchedCuisinePreferences.length < 30
        ? [...watchedCuisinePreferences, cuisine]
        : watchedCuisinePreferences
    setValue("cuisinePreferences", next, { shouldDirty: true, shouldValidate: true })
  }

  const removeCuisinePreference = (target: string) => {
    setValue(
      "cuisinePreferences",
      watchedCuisinePreferences.filter((item) => item !== target),
      { shouldDirty: true, shouldValidate: true }
    )
  }

  const handleBalanceMacrosToTarget = () => {
    const safeCalories = Math.min(
      MAX_CALORIE_TARGET,
      Math.max(MIN_CALORIE_TARGET, Math.round(Number(watchedCalorieTarget) || 2000))
    )
    // Balanced 30% protein / 40% carbs / 30% fats split clamped to schema bounds
    const balancedProtein = Math.min(
      MAX_PROTEIN_GRAMS,
      Math.max(MIN_PROTEIN_GRAMS, Math.round((safeCalories * 0.3) / 4))
    )
    const balancedFats = Math.min(
      MAX_FATS_GRAMS,
      Math.max(MIN_FATS_GRAMS, Math.round((safeCalories * 0.3) / 9))
    )
    const remainingCalories = Math.max(0, safeCalories - balancedProtein * 4 - balancedFats * 9)
    const balancedCarbs = Math.min(
      MAX_CARBS_GRAMS,
      Math.max(MIN_CARBS_GRAMS, Math.round(remainingCalories / 4))
    )

    setValue(
      "macronutrientTargets",
      {
        protein: balancedProtein,
        carbs: balancedCarbs,
        fats: balancedFats,
      },
      { shouldDirty: true, shouldValidate: true }
    )
  }

  const handleSyncMealSlotsFromCounts = () => {
    const generatedSlots = buildDefaultMealStructure(
      Number(watchedMealsPerDay) || 3,
      Number(watchedSnacksPerDay) || 0
    )
    const updatedTimes = normalizeMealTimesForStructure(
      generatedSlots,
      watchedPreferredMealTimes,
      watchedTimezone,
      true
    )
    setValue("mealStructure", generatedSlots, { shouldDirty: true, shouldValidate: true })
    setValue("preferredMealTimes", updatedTimes, { shouldDirty: true, shouldValidate: true })
  }

  const handleAddMealSlot = () => {
    const cleaned = newMealSlotDraft.trim().toLowerCase().replace(/\s+/g, "-")
    if (!cleaned || cleaned.length > 40) {
      return
    }
    if (watchedMealStructure.length >= MAX_MEAL_STRUCTURE_SLOTS) {
      return
    }
    if (watchedMealStructure.some((slot) => slot.toLowerCase() === cleaned)) {
      setNewMealSlotDraft("")
      return
    }

    const nextStructure = [...watchedMealStructure, cleaned]
    const defaultHHMM = defaultTimeHHMMForMealSlot(cleaned, nextStructure.length - 1)
    const nextTimes = {
      ...watchedPreferredMealTimes,
      [cleaned]: buildIso8601MealTimeFromHHMM(defaultHHMM, watchedTimezone),
    }
    setValue("mealStructure", nextStructure, { shouldDirty: true, shouldValidate: true })
    setValue("preferredMealTimes", nextTimes, { shouldDirty: true, shouldValidate: true })
    setNewMealSlotDraft("")
  }

  const handleRemoveMealSlot = (slotToRemove: string) => {
    if (watchedMealStructure.length <= 1) {
      return
    }
    const nextStructure = watchedMealStructure.filter((slot) => slot !== slotToRemove)
    const nextTimes = normalizeMealTimesForStructure(
      nextStructure,
      watchedPreferredMealTimes,
      watchedTimezone
    )
    setValue("mealStructure", nextStructure, { shouldDirty: true, shouldValidate: true })
    setValue("preferredMealTimes", nextTimes, { shouldDirty: true, shouldValidate: true })
  }

  const handleSlotTimeChange = (slotName: string, hhmmValue: string) => {
    if (!hhmmValue) {
      return
    }
    const nextIso = buildIso8601MealTimeFromHHMM(hhmmValue, watchedTimezone)
    setValue(
      "preferredMealTimes",
      {
        ...watchedPreferredMealTimes,
        [slotName]: nextIso,
      },
      { shouldDirty: true, shouldValidate: true }
    )
  }

  const handleSuggestDefaultsWithAi = async () => {
    setIsSuggestingDefaults(true)
    setSaveSuccessMessage(null)
    clearErrors("root")

    const activeTimezone = isValidIanaTimezone(watchedTimezone)
      ? watchedTimezone
      : resolveBrowserIanaTimezone() ?? "UTC"

    try {
      const response = await axios.post<unknown>(
        "/api/nutrition/preferences/suggest-defaults",
        { timezone: activeTimezone },
        { withCredentials: true }
      )

      const parsed = nutritionSuggestedDefaultsResponseSchema.safeParse(response.data)
      if (!parsed.success) {
        showAPIResponseToast({
          type: "error",
          title: "Invalid Suggestion Payload",
          message: "Could not parse suggested nutrition defaults from the server.",
        })
        return
      }

      const suggestion = parsed.data
      const nextStructure = suggestion.mealStructure.slice(0, MAX_MEAL_STRUCTURE_SLOTS)
      const nextTimes = normalizeMealTimesForStructure(
        nextStructure,
        suggestion.preferredMealTimes,
        activeTimezone
      )

      setValue("timezone", activeTimezone, { shouldDirty: true, shouldValidate: true })
      setValue(
        "calorieTarget",
        Math.min(MAX_CALORIE_TARGET, Math.max(MIN_CALORIE_TARGET, Math.round(suggestion.calorieTarget))),
        { shouldDirty: true, shouldValidate: true }
      )
      setValue(
        "macronutrientTargets",
        {
          protein: Math.min(
            MAX_PROTEIN_GRAMS,
            Math.max(MIN_PROTEIN_GRAMS, Math.round(suggestion.macronutrientTargets.protein))
          ),
          carbs: Math.min(
            MAX_CARBS_GRAMS,
            Math.max(MIN_CARBS_GRAMS, Math.round(suggestion.macronutrientTargets.carbs))
          ),
          fats: Math.min(
            MAX_FATS_GRAMS,
            Math.max(MIN_FATS_GRAMS, Math.round(suggestion.macronutrientTargets.fats))
          ),
        },
        { shouldDirty: true, shouldValidate: true }
      )
      setValue(
        "mealsPerDay",
        Math.min(MAX_MEALS_PER_DAY, Math.max(MIN_MEALS_PER_DAY, suggestion.mealsPerDay)),
        { shouldDirty: true, shouldValidate: true }
      )
      setValue(
        "snacksPerDay",
        Math.min(MAX_SNACKS_PER_DAY, Math.max(MIN_SNACKS_PER_DAY, suggestion.snacksPerDay)),
        { shouldDirty: true, shouldValidate: true }
      )
      setValue("mealStructure", nextStructure, { shouldDirty: true, shouldValidate: true })
      setValue("preferredMealTimes", nextTimes, { shouldDirty: true, shouldValidate: true })
      setValue("cuisinePreferences", suggestion.cuisinePreferences.slice(0, 30), {
        shouldDirty: true,
        shouldValidate: true,
      })

      setAiSuggestionBanner({
        rationale: suggestion.rationale,
        fallbackUsed: suggestion.fallbackUsed,
      })

      showAPIResponseToast({
        type: "info",
        title: "Suggested Defaults Applied",
        message: "Review the calculated targets and meal schedule below, then save to confirm.",
      })
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      const message = extractApiErrorMessage(
        error,
        "Unable to generate suggested nutrition defaults right now."
      )
      showAPIResponseToast({
        type: "error",
        title: "Suggestion Unavailable",
        message,
      })
    } finally {
      setIsSuggestingDefaults(false)
    }
  }

  const onSubmit = async (formValues: NutritionPreferencesInput): Promise<boolean> => {
    clearErrors("root")
    setSaveSuccessMessage(null)

    const mergedDisliked = dislikedDraft.trim()
      ? parseCommaSeparatedTags(dislikedDraft, formValues.dislikedIngredients, 64, 50)
      : formValues.dislikedIngredients
    const mergedCuisines = cuisineDraft.trim()
      ? parseCommaSeparatedTags(cuisineDraft, formValues.cuisinePreferences, 64, 30)
      : formValues.cuisinePreferences

    const synchronizedMealTimes = normalizeMealTimesForStructure(
      formValues.mealStructure,
      formValues.preferredMealTimes,
      formValues.timezone
    )

    const candidatePayload: NutritionPreferencesInput = {
      ...formValues,
      dislikedIngredients: mergedDisliked,
      cuisinePreferences: mergedCuisines,
      calorieTarget: Math.round(formValues.calorieTarget),
      macronutrientTargets: {
        protein: Math.round(formValues.macronutrientTargets.protein),
        carbs: Math.round(formValues.macronutrientTargets.carbs),
        fats: Math.round(formValues.macronutrientTargets.fats),
      },
      mealsPerDay: Math.round(formValues.mealsPerDay),
      snacksPerDay: Math.round(formValues.snacksPerDay),
      preferredMealTimes: synchronizedMealTimes,
    }

    const validated = nutritionPreferencesInputSchema.safeParse(candidatePayload)
    if (!validated.success) {
      const firstIssue = validated.error.issues[0]?.message ?? "Please review your inputs."
      setError("root", { message: firstIssue })
      showAPIResponseToast({
        type: "error",
        title: "Validation Error",
        message: firstIssue,
      })
      return false
    }

    try {
      const response = await axios.put<unknown>("/api/nutrition/preferences", validated.data, {
        withCredentials: true,
      })

      setDislikedDraft("")
      setCuisineDraft("")

      const parsedResponse = nutritionPreferencesResponseSchema.safeParse(response.data)
      if (parsedResponse.success) {
        const mapped = mapResponseToFormValues(parsedResponse.data, null)
        reset(mapped)
        setNeedsConfirmation(parsedResponse.data.needsConfirmation)
        setConfirmedFromProfileAt(parsedResponse.data.confirmedFromProfileAt)
        setLastUpdatedAt(parsedResponse.data.updatedAt)
        if (parsedResponse.data.profileSummary) {
          setProfileSummary(parsedResponse.data.profileSummary)
        }
      } else {
        reset(validated.data)
        setNeedsConfirmation(false)
      }

      setSaveSuccessMessage("Your nutrition preferences, macro targets, and meal schedule are saved.")
      showAPIResponseToast({
        type: "success",
        title: "Nutrition Preferences Saved",
        message: "Your dietary targets and preferred meal times have been confirmed.",
      })
      return true
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return false
      }
      const message = extractApiErrorMessage(
        error,
        "Unable to save your nutrition preferences. Please check your inputs."
      )
      setError("root", { message })
      showAPIResponseToast({
        type: "error",
        title: "Save Failed",
        message,
      })
      return false
    }
  }

  const hasUnsavedChanges = isDirty

  useEffect(() => {
    if (!hasUnsavedChanges) {
      return
    }
    const handleBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = ""
    }
    window.addEventListener("beforeunload", handleBeforeUnload)
    return () => {
      window.removeEventListener("beforeunload", handleBeforeUnload)
    }
  }, [hasUnsavedChanges])

  const handleGuardedNavigationClick = (
    event: MouseEvent<HTMLAnchorElement>,
    destinationHref: string
  ) => {
    if (!hasUnsavedChanges) {
      return
    }
    event.preventDefault()
    setPendingNavigationHref(destinationHref)
  }

  const handleStayOnPage = () => {
    setPendingNavigationHref(null)
  }

  const handleDiscardAndLeave = () => {
    const destinationHref = pendingNavigationHref
    setPendingNavigationHref(null)
    if (destinationHref) {
      router.push(destinationHref)
    }
  }

  const handleSaveAndLeave = async () => {
    const destinationHref = pendingNavigationHref
    if (!destinationHref) {
      return
    }
    let didSaveSucceed = false
    await handleSubmit(async (formValues) => {
      didSaveSucceed = await onSubmit(formValues)
    })()
    setPendingNavigationHref(null)
    if (didSaveSucceed) {
      router.push(destinationHref)
    }
  }

  return (
    <AuthenticatedAppShell
      pageTitle="Nutrition Preferences"
      pageSubtitle="Set your dietary preferences, food allergies, daily nutrition targets, and meal schedule."
      userEmail={userEmail}
      onNavigate={handleGuardedNavigationClick}
      headerActions={
        !isLoading && !loadError ? (
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={isSuggestingDefaults || isSubmitting}
            onClick={() => void handleSuggestDefaultsWithAi()}
          >
            {isSuggestingDefaults ? (
              <Loader2 className="size-4 animate-spin text-primary" aria-hidden="true" />
            ) : (
              <Sparkles className="size-4 text-primary" aria-hidden="true" />
            )}
            <span className="hidden md:inline">
              {isSuggestingDefaults ? "Calculating..." : "Suggest Defaults with AI"}
            </span>
          </Button>
        ) : undefined
      }
    >
      {/* Section anchor links & confirmation status bar */}
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border/60 pb-4">
        <nav
          aria-label="Nutrition preference sections"
          className="flex flex-wrap items-center gap-2 text-xs font-medium text-muted-foreground"
        >
          <a
            href="#dietary-allergies"
            className="rounded-full border border-border/80 bg-background/70 px-3 py-1 transition-colors hover:bg-muted hover:text-foreground"
          >
            Dietary &amp; Allergies
          </a>
          <a
            href="#targets-macros"
            className="rounded-full border border-border/80 bg-background/70 px-3 py-1 transition-colors hover:bg-muted hover:text-foreground"
          >
            Targets &amp; Macros
          </a>
          <a
            href="#schedule-timezone"
            className="rounded-full border border-border/80 bg-background/70 px-3 py-1 transition-colors hover:bg-muted hover:text-foreground"
          >
            Schedule &amp; Timezone
          </a>
        </nav>

        <div className="flex flex-wrap items-center gap-2">
          {!isLoading && !loadError && !needsConfirmation && (
            <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/10 px-2.5 py-0.5 text-xs font-medium text-emerald-700 dark:text-emerald-300">
              <CheckCircle2 className="size-3.5" aria-hidden="true" />
              Confirmed
            </span>
          )}
          {profileSummary && !profileSummary.allowAiProcessing && (
            <span className="text-xs text-muted-foreground">
              Deterministic Mifflin-St Jeor mode
            </span>
          )}
        </div>
      </div>

        {isLoading ? (
          <div className="flex min-h-64 flex-col items-center justify-center gap-3 rounded-2xl border border-border/80 bg-card p-8 shadow-sm">
            <Loader2 className="size-6 animate-spin text-primary" />
            <p className="text-sm text-muted-foreground">
              Loading your nutrition preferences and Health Profile baseline...
            </p>
          </div>
        ) : loadError ? (
          <div className="flex flex-col items-center justify-center gap-4 rounded-2xl border border-destructive/40 bg-card p-8 text-center shadow-sm">
            <div className="flex items-center gap-2 text-sm text-destructive">
              <AlertCircle className="size-4 shrink-0" />
              <span>{loadError}</span>
            </div>
            <Button type="button" variant="outline" size="sm" onClick={() => void fetchPreferences()}>
              <RefreshCw className="size-4" />
              Try Again
            </Button>
          </div>
        ) : (
          <form
            className="flex flex-col gap-8"
            onSubmit={handleSubmit(async (formValues) => {
              await onSubmit(formValues)
            })}
            noValidate
          >
            {/* Zero-Duplicate-Input Pre-Fill Confirmation Banner */}
            {needsConfirmation && (
              <section
                aria-label="Confirm pre-filled nutrition preferences"
                className="rounded-2xl border border-primary/35 bg-primary/5 p-5 shadow-xs"
              >
                <div className="flex flex-col justify-between gap-4 md:flex-row md:items-center">
                  <div className="space-y-2">
                    <div className="flex items-center gap-2 text-base font-semibold text-balance text-foreground">
                      <Info className="size-4 shrink-0 text-primary" />
                      <span>Pre-filled from your Health Profile — no duplicate input required</span>
                    </div>
                    <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                      We imported your existing dietary selections and calculated baseline calorie and macro targets
                      from your Health Profile. Review or fine-tune any setting below, then click{" "}
                      <strong className="font-medium text-foreground">Confirm &amp; Save Preferences</strong>.
                    </p>
                    <div className="flex flex-wrap items-center gap-2 pt-1 text-xs text-muted-foreground">
                      {profileSummary && (
                        <>
                          {typeof profileSummary.bmi === "number" && (
                            <span className="rounded-md border border-border/80 bg-background/80 px-2 py-0.5">
                              BMI: <strong className="text-foreground">{profileSummary.bmi.toFixed(1)}</strong>
                            </span>
                          )}
                          {profileSummary.primaryGoal && (
                            <span className="rounded-md border border-border/80 bg-background/80 px-2 py-0.5">
                              Goal:{" "}
                              <strong className="text-foreground">
                                {formatSnakeOrKebabLabel(profileSummary.primaryGoal)}
                              </strong>
                            </span>
                          )}
                          {profileSummary.activityLevel && (
                            <span className="rounded-md border border-border/80 bg-background/80 px-2 py-0.5">
                              Activity:{" "}
                              <strong className="text-foreground">
                                {formatSnakeOrKebabLabel(profileSummary.activityLevel)}
                              </strong>
                            </span>
                          )}
                        </>
                      )}
                      <Link
                        href="/profile"
                        onClick={(event) => handleGuardedNavigationClick(event, "/profile")}
                        className="inline-flex items-center gap-1 rounded-sm font-medium text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-ring"
                      >
                        Edit biometrics &amp; goal
                      </Link>
                    </div>
                  </div>

                  <Button type="submit" disabled={isSubmitting} className="shrink-0">
                    {isSubmitting ? <Loader2 className="size-4 animate-spin" /> : <CheckCircle2 className="size-4" />}
                    {isSubmitting ? "Confirming..." : "Confirm & Save Preferences"}
                  </Button>
                </div>
              </section>
            )}

            {/* AI / Mifflin-St Jeor Rationale Banner */}
            {aiSuggestionBanner && (
              <section
                aria-label="Suggested defaults rationale"
                className="rounded-2xl border border-emerald-500/30 bg-emerald-500/5 p-4 shadow-xs"
              >
                <div className="flex items-start justify-between gap-3">
                  <div className="space-y-1.5">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="inline-flex items-center gap-1.5 text-base font-semibold text-balance text-foreground">
                        <Sparkles className="size-4 text-emerald-600 dark:text-emerald-400" />
                        Suggested Daily Targets
                      </span>
                      {aiSuggestionBanner.fallbackUsed && (
                        <span className="rounded-full border border-border bg-background px-2.5 py-0.5 text-xs text-muted-foreground">
                          {profileSummary && !profileSummary.allowAiProcessing
                            ? "Based on your Health Profile (AI disabled)"
                            : "Estimated from your Health Profile"}
                        </span>
                      )}
                    </div>
                    <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                      {aiSuggestionBanner.rationale}
                    </p>
                  </div>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Dismiss suggestion rationale"
                    onClick={() => setAiSuggestionBanner(null)}
                  >
                    <X className="size-3.5" />
                  </Button>
                </div>
              </section>
            )}

            {/* Save Confirmation Feedback */}
            {saveSuccessMessage && (
              <div
                role="status"
                className="flex items-center justify-between gap-3 rounded-xl border border-emerald-500/35 bg-emerald-500/10 px-4 py-3 text-sm text-emerald-800 dark:text-emerald-200"
              >
                <div className="flex items-center gap-2">
                  <CheckCircle2 className="size-4 shrink-0" />
                  <span>{saveSuccessMessage}</span>
                </div>
                {(lastUpdatedAt || confirmedFromProfileAt) && (
                  <span className="hidden text-xs opacity-80 sm:inline">
                    Updated {new Date(lastUpdatedAt ?? confirmedFromProfileAt ?? "").toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}
                  </span>
                )}
              </div>
            )}

            {/* Section 01: Dietary Preferences, Allergies, Disliked Ingredients & Cuisines */}
            <section
              id="dietary-allergies"
              aria-labelledby="section-dietary-heading"
              className="scroll-mt-24 space-y-4 rounded-2xl border border-border/80 bg-card p-6 shadow-sm"
            >
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/60 pb-4">
                <div>
                  <p
                    id="section-dietary-heading"
                    className="text-xs font-semibold tracking-wider text-muted-foreground uppercase"
                  >
                    01 · Diet, Allergies &amp; Taste Profile
                  </p>
                  <h2 className="mt-1 text-xl font-bold tracking-tight text-balance text-foreground">
                    Dietary Preferences, Allergies &amp; Cuisines
                  </h2>
                </div>
                <span className="text-xs text-muted-foreground">
                  {watchedDietaryPreferences.length} diet{watchedDietaryPreferences.length === 1 ? "" : "s"} ·{" "}
                  {watchedAllergies.length} allerg{watchedAllergies.length === 1 ? "y" : "ies"} active
                </span>
              </div>

              <FieldSet>
                <FieldGroup>
                  {/* 16 Canonical Dietary Preferences */}
                  <Field>
                    <div className="flex items-center justify-between">
                      <FieldLabel>Dietary Preferences (16 options)</FieldLabel>
                      {watchedDietaryPreferences.length > 0 && (
                        <button
                          type="button"
                          onClick={() =>
                            setValue("dietaryPreferences", [], {
                              shouldDirty: true,
                              shouldValidate: true,
                            })
                          }
                          className="text-sm text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
                        >
                          Clear all
                        </button>
                      )}
                    </div>
                    <FieldDescription className="text-sm leading-relaxed text-muted-foreground">
                      Select any dietary patterns you follow. Meal recommendations and recipes will align with these
                      patterns.
                    </FieldDescription>
                    <div className="grid grid-cols-2 gap-2.5 pt-1 sm:grid-cols-3 lg:grid-cols-4">
                      {NUTRITION_DIETARY_PREFERENCE_OPTIONS.map((slug) => {
                        const isSelected = watchedDietaryPreferences.includes(slug)
                        const checkboxId = `nutrition-diet-${slug}`
                        return (
                          <label
                            key={slug}
                            htmlFor={checkboxId}
                            className={`flex cursor-pointer items-center gap-2.5 rounded-xl border px-3 py-2.5 text-sm transition-colors ${
                              isSelected
                                ? "border-primary bg-primary/10 font-medium text-foreground"
                                : "border-border/80 bg-background/60 text-foreground hover:bg-muted/60"
                            }`}
                          >
                            <Checkbox
                              id={checkboxId}
                              checked={isSelected}
                              onCheckedChange={() => toggleDietaryPreference(slug)}
                            />
                            <span>{NUTRITION_DIETARY_PREFERENCE_LABELS[slug]}</span>
                          </label>
                        )
                      })}
                    </div>
                    <div className="space-y-2 pt-2">
                      <FieldLabel htmlFor="custom-dietary-preference-input">
                        Add custom preference
                      </FieldLabel>
                      <div className="flex gap-2">
                        <Input
                          id="custom-dietary-preference-input"
                          value={customDietaryDraft}
                          maxLength={64}
                          placeholder="e.g., low-fodmap, raw vegan"
                          onChange={(event) => {
                            setCustomDietaryDraft(event.target.value)
                            if (customDietaryError) setCustomDietaryError(null)
                          }}
                          onKeyDown={handleCustomDietaryKeyDown}
                        />
                        <Button
                          type="button"
                          variant="outline"
                          disabled={!customDietaryDraft.trim()}
                          onClick={commitCustomDietaryDraft}
                        >
                          <Plus className="size-4" />
                          Add
                        </Button>
                      </div>
                      {customDietaryError && <FieldError>{customDietaryError}</FieldError>}
                      {customDietaryPreferences.length > 0 && (
                        <div className="flex flex-wrap gap-1.5 pt-1">
                          {customDietaryPreferences.map((preference) => (
                            <span
                              key={preference}
                              className="inline-flex items-center gap-1 rounded-full border border-primary/50 bg-primary/10 px-2.5 py-1 text-xs font-medium text-foreground"
                            >
                              {preference}
                              <button
                                type="button"
                                aria-label={`Remove ${preference}`}
                                onClick={() => removeCustomTag(preference, "dietaryPreferences")}
                                className="rounded-full p-0.5 text-muted-foreground hover:bg-background hover:text-foreground"
                              >
                                <X className="size-3" />
                              </button>
                            </span>
                          ))}
                        </div>
                      )}
                    </div>
                    {errors.dietaryPreferences && (
                      <FieldError>{errors.dietaryPreferences.message}</FieldError>
                    )}
                  </Field>

                  {/* 12 Canonical Allergies & Intolerances */}
                  <Field className="pt-2">
                    <div className="flex items-center justify-between">
                      <FieldLabel className="flex items-center gap-1.5">
                        <ShieldAlert className="size-4 text-amber-600 dark:text-amber-400" />
                        <span>Allergies &amp; Intolerances</span>
                      </FieldLabel>
                      {watchedAllergies.length > 0 && (
                        <button
                          type="button"
                          onClick={() =>
                            setValue("allergies", [], {
                              shouldDirty: true,
                              shouldValidate: true,
                            })
                          }
                          className="text-sm text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
                        >
                          Clear all
                        </button>
                      )}
                    </div>
                    <FieldDescription className="text-sm leading-relaxed text-muted-foreground">
                      Strict safety exclusions enforced across recipe retrieval and AI meal generation.
                    </FieldDescription>
                    <div className="grid grid-cols-2 gap-2.5 pt-1 sm:grid-cols-3 lg:grid-cols-4">
                      {NUTRITION_ALLERGY_OPTIONS.map((slug) => {
                        const isSelected = watchedAllergies.includes(slug)
                        const checkboxId = `nutrition-allergy-${slug}`
                        return (
                          <label
                            key={slug}
                            htmlFor={checkboxId}
                            className={`flex cursor-pointer items-center gap-2.5 rounded-xl border px-3 py-2.5 text-sm transition-colors ${
                              isSelected
                                ? "border-amber-500/70 bg-amber-500/10 font-medium text-foreground"
                                : "border-border/80 bg-background/60 text-foreground hover:bg-muted/60"
                            }`}
                          >
                            <Checkbox
                              id={checkboxId}
                              checked={isSelected}
                              onCheckedChange={() => toggleAllergy(slug)}
                            />
                            <span>{NUTRITION_ALLERGY_LABELS[slug]}</span>
                          </label>
                        )
                      })}
                    </div>
                    <div className="space-y-2 pt-2">
                      <FieldLabel htmlFor="custom-allergy-input">
                        Add custom allergy / intolerance
                      </FieldLabel>
                      <div className="flex gap-2">
                        <Input
                          id="custom-allergy-input"
                          value={customAllergyDraft}
                          maxLength={64}
                          placeholder="e.g. tomato, kiwi, garlic"
                          onChange={(event) => {
                            setCustomAllergyDraft(event.target.value)
                            if (customAllergyError) setCustomAllergyError(null)
                          }}
                          onKeyDown={handleCustomAllergyKeyDown}
                        />
                        <Button
                          type="button"
                          variant="outline"
                          disabled={!customAllergyDraft.trim()}
                          onClick={commitCustomAllergyDraft}
                        >
                          <Plus className="size-4" />
                          Add
                        </Button>
                      </div>
                      {customAllergyError && <FieldError>{customAllergyError}</FieldError>}
                      {customAllergies.length > 0 && (
                        <div className="flex flex-wrap gap-1.5 pt-1">
                          {customAllergies.map((allergy) => (
                            <span
                              key={allergy}
                              className="inline-flex items-center gap-1 rounded-full border border-amber-500/60 bg-amber-500/10 px-2.5 py-1 text-xs font-medium text-foreground"
                            >
                              {allergy}
                              <button
                                type="button"
                                aria-label={`Remove ${allergy}`}
                                onClick={() => removeCustomTag(allergy, "allergies")}
                                className="rounded-full p-0.5 text-muted-foreground hover:bg-background hover:text-foreground"
                              >
                                <X className="size-3" />
                              </button>
                            </span>
                          ))}
                        </div>
                      )}
                    </div>
                    {errors.allergies && <FieldError>{errors.allergies.message}</FieldError>}
                  </Field>

                  {/* Disliked Ingredients & Cuisine Preferences */}
                  <div className="grid grid-cols-1 gap-6 pt-2 lg:grid-cols-2">
                    <Field>
                      <div className="flex items-center justify-between">
                        <FieldLabel htmlFor="disliked-ingredients-input">
                          Disliked Ingredients ({watchedDislikedIngredients.length}/50)
                        </FieldLabel>
                        {watchedDislikedIngredients.length > 0 && (
                          <button
                            type="button"
                            onClick={() =>
                              setValue("dislikedIngredients", [], {
                                shouldDirty: true,
                                shouldValidate: true,
                              })
                            }
                            className="text-sm text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
                          >
                            Clear all
                          </button>
                        )}
                      </div>
                      <FieldDescription className="text-sm leading-relaxed text-muted-foreground">
                        Press Enter or type commas to exclude ingredients you dislike (e.g., mushrooms, cilantro).
                      </FieldDescription>
                      <div className="flex gap-2">
                        <Input
                          id="disliked-ingredients-input"
                          value={dislikedDraft}
                          maxLength={64}
                          placeholder="e.g., mushrooms, olives, cilantro"
                          onChange={(event) => setDislikedDraft(event.target.value)}
                          onKeyDown={handleDislikedKeyDown}
                        />
                        <Button
                          type="button"
                          variant="outline"
                          disabled={!dislikedDraft.trim()}
                          onClick={commitDislikedDraft}
                        >
                          <Plus className="size-4" />
                          Add
                        </Button>
                      </div>
                      {watchedDislikedIngredients.length > 0 && (
                        <div className="flex flex-wrap gap-1.5 pt-1.5">
                          {watchedDislikedIngredients.map((ingredient) => (
                            <span
                              key={ingredient}
                              className="inline-flex items-center gap-1 rounded-full border border-border bg-muted/70 px-2.5 py-1 text-xs font-medium text-foreground"
                            >
                              {ingredient}
                              <button
                                type="button"
                                aria-label={`Remove ${ingredient}`}
                                onClick={() => removeDislikedIngredient(ingredient)}
                                className="rounded-full p-0.5 text-muted-foreground hover:bg-background hover:text-foreground"
                              >
                                <X className="size-3" />
                              </button>
                            </span>
                          ))}
                        </div>
                      )}
                      {errors.dislikedIngredients && (
                        <FieldError>{errors.dislikedIngredients.message}</FieldError>
                      )}
                    </Field>

                    <Field>
                      <div className="flex items-center justify-between">
                        <FieldLabel htmlFor="cuisine-preferences-input">
                          Cuisine Preferences ({watchedCuisinePreferences.length}/30)
                        </FieldLabel>
                        {watchedCuisinePreferences.length > 0 && (
                          <button
                            type="button"
                            onClick={() =>
                              setValue("cuisinePreferences", [], {
                                shouldDirty: true,
                                shouldValidate: true,
                              })
                            }
                            className="text-sm text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
                          >
                            Clear all
                          </button>
                        )}
                      </div>
                      <FieldDescription className="text-sm leading-relaxed text-muted-foreground">
                        Add favorite culinary styles or click quick suggestions below.
                      </FieldDescription>
                      <div className="flex gap-2">
                        <Input
                          id="cuisine-preferences-input"
                          value={cuisineDraft}
                          maxLength={64}
                          placeholder="e.g., Mediterranean, Nordic, Japanese"
                          onChange={(event) => setCuisineDraft(event.target.value)}
                          onKeyDown={handleCuisineKeyDown}
                        />
                        <Button
                          type="button"
                          variant="outline"
                          disabled={!cuisineDraft.trim()}
                          onClick={commitCuisineDraft}
                        >
                          <Plus className="size-4" />
                          Add
                        </Button>
                      </div>

                      <div className="flex flex-wrap gap-1.5 pt-1">
                        {SUGGESTED_CUISINE_OPTIONS.map((cuisine) => {
                          const isSelected = watchedCuisinePreferences.some(
                            (item) => item.toLowerCase() === cuisine.toLowerCase()
                          )
                          return (
                            <button
                              key={cuisine}
                              type="button"
                              onClick={() => toggleSuggestedCuisine(cuisine)}
                              className={`rounded-full border px-2.5 py-0.5 text-xs transition-colors ${
                                isSelected
                                  ? "border-primary bg-primary/15 font-medium text-foreground"
                                  : "border-border/70 bg-background text-muted-foreground hover:border-border hover:text-foreground"
                              }`}
                            >
                              {isSelected ? `✓ ${cuisine}` : `+ ${cuisine}`}
                            </button>
                          )
                        })}
                      </div>

                      {watchedCuisinePreferences.length > 0 && (
                        <div className="flex flex-wrap gap-1.5 pt-1.5">
                          {watchedCuisinePreferences.map((cuisine) => (
                            <span
                              key={cuisine}
                              className="inline-flex items-center gap-1 rounded-full border border-primary/35 bg-primary/10 px-2.5 py-1 text-xs font-medium text-foreground"
                            >
                              {cuisine}
                              <button
                                type="button"
                                aria-label={`Remove ${cuisine}`}
                                onClick={() => removeCuisinePreference(cuisine)}
                                className="rounded-full p-0.5 text-muted-foreground hover:bg-background hover:text-foreground"
                              >
                                <X className="size-3" />
                              </button>
                            </span>
                          ))}
                        </div>
                      )}
                      {errors.cuisinePreferences && (
                        <FieldError>{errors.cuisinePreferences.message}</FieldError>
                      )}
                    </Field>
                  </div>
                </FieldGroup>
              </FieldSet>
            </section>

            {/* Section 02: Daily Calorie & Macronutrient Targets */}
            <section
              id="targets-macros"
              aria-labelledby="section-targets-heading"
              className="scroll-mt-24 space-y-4 rounded-2xl border border-border/80 bg-card p-6 shadow-sm"
            >
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/60 pb-4">
                <div>
                  <p
                    id="section-targets-heading"
                    className="text-xs font-semibold tracking-wider text-muted-foreground uppercase"
                  >
                    02 · Energy &amp; Macronutrient Targets
                  </p>
                  <h2 className="mt-1 text-xl font-bold tracking-tight text-balance text-foreground">
                    Daily Calorie &amp; Macro Budget
                  </h2>
                </div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={handleBalanceMacrosToTarget}
                  title="Sets Protein to 30%, Carbs to 40%, and Fats to 30% of your daily calorie target"
                >
                  <Flame className="size-3.5 text-primary" />
                  Auto-Balance Macros (30% P / 40% C / 30% F)
                </Button>
              </div>

              <FieldSet>
                <FieldLegend className="sr-only">Daily Calorie and Macronutrient Targets</FieldLegend>
                <FieldGroup>
                  <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
                    <Field>
                      <FieldLabel htmlFor="calorieTarget">Daily Calories (kcal)</FieldLabel>
                      <Input
                        id="calorieTarget"
                        type="number"
                        step={10}
                        min={MIN_CALORIE_TARGET}
                        max={MAX_CALORIE_TARGET}
                        {...register("calorieTarget", { setValueAs: (v: string) => (v === "" ? undefined : Number(v)) })}
                      />
                      <FieldDescription className="text-sm leading-relaxed text-muted-foreground">
                        Range: {MIN_CALORIE_TARGET}–{MAX_CALORIE_TARGET} kcal
                      </FieldDescription>
                      {errors.calorieTarget && (
                        <FieldError>{errors.calorieTarget.message}</FieldError>
                      )}
                    </Field>

                    <Field>
                      <FieldLabel htmlFor="macro-protein">Protein (g)</FieldLabel>
                      <Input
                        id="macro-protein"
                        type="number"
                        step={1}
                        min={MIN_PROTEIN_GRAMS}
                        max={MAX_PROTEIN_GRAMS}
                        {...register("macronutrientTargets.protein", { setValueAs: (v: string) => (v === "" ? undefined : Number(v)) })}
                      />
                      <FieldDescription className="text-sm leading-relaxed text-muted-foreground">
                        {MIN_PROTEIN_GRAMS}–{MAX_PROTEIN_GRAMS} g ({macroSummary.proteinCalories} kcal)
                      </FieldDescription>
                      {errors.macronutrientTargets?.protein && (
                        <FieldError>{errors.macronutrientTargets.protein.message}</FieldError>
                      )}
                    </Field>

                    <Field>
                      <FieldLabel htmlFor="macro-carbs">Carbohydrates (g)</FieldLabel>
                      <Input
                        id="macro-carbs"
                        type="number"
                        step={1}
                        min={MIN_CARBS_GRAMS}
                        max={MAX_CARBS_GRAMS}
                        {...register("macronutrientTargets.carbs", { setValueAs: (v: string) => (v === "" ? undefined : Number(v)) })}
                      />
                      <FieldDescription className="text-sm leading-relaxed text-muted-foreground">
                        {MIN_CARBS_GRAMS}–{MAX_CARBS_GRAMS} g ({macroSummary.carbsCalories} kcal)
                      </FieldDescription>
                      {errors.macronutrientTargets?.carbs && (
                        <FieldError>{errors.macronutrientTargets.carbs.message}</FieldError>
                      )}
                    </Field>

                    <Field>
                      <FieldLabel htmlFor="macro-fats">Fats (g)</FieldLabel>
                      <Input
                        id="macro-fats"
                        type="number"
                        step={1}
                        min={MIN_FATS_GRAMS}
                        max={MAX_FATS_GRAMS}
                        {...register("macronutrientTargets.fats", { setValueAs: (v: string) => (v === "" ? undefined : Number(v)) })}
                      />
                      <FieldDescription className="text-sm leading-relaxed text-muted-foreground">
                        {MIN_FATS_GRAMS}–{MAX_FATS_GRAMS} g ({macroSummary.fatsCalories} kcal)
                      </FieldDescription>
                      {errors.macronutrientTargets?.fats && (
                        <FieldError>{errors.macronutrientTargets.fats.message}</FieldError>
                      )}
                    </Field>
                  </div>

                  {/* Live Macro Calorie Preview Card */}
                  <div className="rounded-xl border border-border/80 bg-muted/35 p-4">
                    <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
                      <div className="font-medium text-foreground">
                        Macro Energy Preview:{" "}
                        <span className="font-semibold">{macroSummary.totalMacroCalories} kcal</span>
                      </div>
                      <span
                        className={`text-sm font-medium ${
                          Math.abs(macroSummary.calorieDelta) <= 100
                            ? "text-emerald-700 dark:text-emerald-400"
                            : "text-amber-700 dark:text-amber-400"
                        }`}
                      >
                        {macroSummary.calorieDelta === 0
                          ? "Exact match with daily calorie target"
                          : macroSummary.calorieDelta > 0
                            ? `+${macroSummary.calorieDelta} kcal above calorie target`
                            : `${macroSummary.calorieDelta} kcal below calorie target`}
                      </span>
                    </div>

                    <div
                      aria-hidden="true"
                      className="mt-3 flex h-2.5 w-full overflow-hidden rounded-full bg-muted"
                    >
                      <div
                        style={{ width: `${macroSummary.proteinPct}%` }}
                        className="bg-emerald-500 transition-all"
                      />
                      <div
                        style={{ width: `${macroSummary.carbsPct}%` }}
                        className="bg-sky-500 transition-all"
                      />
                      <div
                        style={{ width: `${macroSummary.fatsPct}%` }}
                        className="bg-amber-500 transition-all"
                      />
                    </div>

                    <div className="mt-2.5 flex flex-wrap items-center gap-4 text-sm leading-relaxed text-foreground/90">
                      <span className="inline-flex items-center gap-1.5">
                        <span className="size-2 rounded-full bg-emerald-500" />
                        Protein {macroSummary.proteinPct}% ({macroSummary.proteinCalories} kcal)
                      </span>
                      <span className="inline-flex items-center gap-1.5">
                        <span className="size-2 rounded-full bg-sky-500" />
                        Carbs {macroSummary.carbsPct}% ({macroSummary.carbsCalories} kcal)
                      </span>
                      <span className="inline-flex items-center gap-1.5">
                        <span className="size-2 rounded-full bg-amber-500" />
                        Fats {macroSummary.fatsPct}% ({macroSummary.fatsCalories} kcal)
                      </span>
                    </div>
                  </div>
                </FieldGroup>
              </FieldSet>
            </section>

            {/* Section 03: Timezone, Meal Frequency & ISO 8601 Meal Schedule */}
            <section
              id="schedule-timezone"
              aria-labelledby="section-schedule-heading"
              className="scroll-mt-24 space-y-4 rounded-2xl border border-border/80 bg-card p-6 shadow-sm"
            >
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/60 pb-4">
                <div>
                  <p
                    id="section-schedule-heading"
                    className="text-xs font-semibold tracking-wider text-muted-foreground uppercase"
                  >
                    03 · Meal Schedule &amp; Timezone
                  </p>
                  <h2 className="mt-1 text-xl font-bold tracking-tight text-balance text-foreground">
                    Daily Meal Structure &amp; Preferred Times
                  </h2>
                </div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={handleSyncMealSlotsFromCounts}
                >
                  <RefreshCw className="size-3.5" />
                  Update Meal Slots
                </Button>
              </div>

              <FieldSet>
                <FieldGroup>
                  <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
                    <Field>
                      <FieldLabel htmlFor="timezone" className="flex items-center gap-1.5">
                        <Globe className="size-4 text-primary" />
                        <span>Your Timezone</span>
                      </FieldLabel>
                      <select
                        id="timezone"
                        value={watchedTimezone}
                        onChange={(event) => handleTimezoneChange(event.target.value)}
                        className="min-h-9 w-full rounded-lg border border-input bg-transparent px-3 py-1 text-sm focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50"
                      >
                        {selectableTimezones.map((tz) => (
                          <option key={tz} value={tz}>
                            {tz}
                          </option>
                        ))}
                      </select>
                      <FieldDescription className="text-sm leading-relaxed text-muted-foreground">
                        Used to anchor your ISO 8601 meal times and daily nutrition logs.
                      </FieldDescription>
                      {errors.timezone && <FieldError>{errors.timezone.message}</FieldError>}
                    </Field>

                    <Field>
                      <FieldLabel htmlFor="mealsPerDay">Meals per Day (1–6)</FieldLabel>
                      <Input
                        id="mealsPerDay"
                        type="number"
                        step={1}
                        min={MIN_MEALS_PER_DAY}
                        max={MAX_MEALS_PER_DAY}
                        {...register("mealsPerDay", { setValueAs: (v: string) => (v === "" ? undefined : Number(v)) })}
                      />
                      {errors.mealsPerDay && <FieldError>{errors.mealsPerDay.message}</FieldError>}
                    </Field>

                    <Field>
                      <FieldLabel htmlFor="snacksPerDay">Snacks per Day (0–4)</FieldLabel>
                      <Input
                        id="snacksPerDay"
                        type="number"
                        step={1}
                        min={MIN_SNACKS_PER_DAY}
                        max={MAX_SNACKS_PER_DAY}
                        {...register("snacksPerDay", { setValueAs: (v: string) => (v === "" ? undefined : Number(v)) })}
                      />
                      {errors.snacksPerDay && <FieldError>{errors.snacksPerDay.message}</FieldError>}
                    </Field>
                  </div>

                  {/* Meal Structure & HH:MM -> ISO 8601 Time Inputs */}
                  <Field className="pt-2">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <FieldLabel className="flex items-center gap-1.5">
                        <Clock className="size-4 text-primary" />
                        <span>
                          Meal Slots &amp; Preferred Meal Times ({watchedMealStructure.length}/
                          {MAX_MEAL_STRUCTURE_SLOTS})
                        </span>
                      </FieldLabel>
                    </div>
                    <FieldDescription className="text-sm leading-relaxed text-muted-foreground">
                      Set a local 24-hour time for each meal slot. Times are automatically stored as ISO 8601
                      timestamps in <strong>{watchedTimezone}</strong>.
                    </FieldDescription>

                    <div className="grid grid-cols-1 gap-3 pt-1 sm:grid-cols-2">
                      {watchedMealStructure.map((slot, index) => {
                        const currentIso = watchedPreferredMealTimes[slot]
                        const hhmmValue = extractTimeHHMMFromIso8601(
                          currentIso,
                          defaultTimeHHMMForMealSlot(slot, index)
                        )
                        const inputId = `meal-time-${slot}-${index}`
                        return (
                          <div
                            key={`${slot}-${index}`}
                            className="flex items-center justify-between gap-3 rounded-xl border border-border/80 bg-background/70 p-3"
                          >
                            <div className="min-w-0 flex-1">
                              <label
                                htmlFor={inputId}
                                className="block truncate text-sm font-medium text-foreground"
                              >
                                {index + 1}. {formatSnakeOrKebabLabel(slot)}
                              </label>
                              <p className="truncate font-mono text-xs text-muted-foreground">
                                {currentIso ?? buildIso8601MealTimeFromHHMM(hhmmValue, watchedTimezone)}
                              </p>
                            </div>

                            <div className="flex items-center gap-1.5">
                              <Input
                                id={inputId}
                                type="time"
                                value={hhmmValue}
                                onChange={(event) => handleSlotTimeChange(slot, event.target.value)}
                                className="w-32"
                              />
                              {watchedMealStructure.length > 1 && (
                                <Button
                                  type="button"
                                  variant="ghost"
                                  size="icon-xs"
                                  aria-label={`Remove ${slot} slot`}
                                  onClick={() => handleRemoveMealSlot(slot)}
                                >
                                  <X className="size-3.5" />
                                </Button>
                              )}
                            </div>
                          </div>
                        )
                      })}
                    </div>

                    {watchedMealStructure.length < MAX_MEAL_STRUCTURE_SLOTS && (
                      <div className="flex max-w-md gap-2 pt-2">
                        <Input
                          value={newMealSlotDraft}
                          maxLength={40}
                          placeholder="Add custom slot (e.g., pre-workout, evening-snack)"
                          onChange={(event) => setNewMealSlotDraft(event.target.value)}
                          onKeyDown={(event) => {
                            if (event.key === "Enter") {
                              event.preventDefault()
                              handleAddMealSlot()
                            }
                          }}
                        />
                        <Button
                          type="button"
                          variant="outline"
                          disabled={!newMealSlotDraft.trim()}
                          onClick={handleAddMealSlot}
                        >
                          <Plus className="size-4" />
                          Add Slot
                        </Button>
                      </div>
                    )}

                    {errors.mealStructure && (
                      <FieldError>{errors.mealStructure.message}</FieldError>
                    )}
                    {errors.preferredMealTimes && (
                      <FieldError>
                        {typeof errors.preferredMealTimes.message === "string"
                          ? errors.preferredMealTimes.message
                          : "Every meal slot must have a valid ISO 8601 timestamp."}
                      </FieldError>
                    )}
                  </Field>
                </FieldGroup>
              </FieldSet>
            </section>

            {errors.root && (
              <div className="rounded-xl border border-destructive/40 bg-destructive/10 px-4 py-3 text-sm text-destructive">
                {errors.root.message}
              </div>
            )}

            {/* Sticky / Bottom Action Footer */}
            <div className="flex flex-col-reverse items-stretch justify-between gap-3 rounded-2xl border border-border/80 bg-card p-5 shadow-sm sm:flex-row sm:items-center">
              <p className="text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                Sensitive dietary preferences, allergies, and disliked ingredients are encrypted at rest by NutriSync.
              </p>
              <div className="flex items-center justify-end gap-2.5">
                <Button
                  type="button"
                  variant="outline"
                  disabled={isSubmitting || isSuggestingDefaults}
                  onClick={() => void fetchPreferences()}
                >
                  Reset to Saved
                </Button>
                <Button type="submit" disabled={isSubmitting || isSuggestingDefaults}>
                  {isSubmitting ? <Loader2 className="size-4 animate-spin" /> : <Save className="size-4" />}
                  {isSubmitting
                    ? "Saving Preferences..."
                    : needsConfirmation
                      ? "Confirm & Save Preferences"
                      : "Save Nutrition Preferences"}
                </Button>
              </div>
            </div>
          </form>
        )}

      <Dialog
        open={pendingNavigationHref !== null}
        onOpenChange={(open) => {
          if (!open) {
            setPendingNavigationHref(null)
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2.5 text-xl font-bold tracking-tight text-balance">
              <AlertCircle className="size-4 text-amber-600 dark:text-amber-400" />
              Unsaved Changes
            </DialogTitle>
            <DialogDescription className="text-left leading-relaxed">
              You have unsaved changes to your nutrition preferences. Would you like to save them before
              leaving this page?
            </DialogDescription>
          </DialogHeader>
          <DialogFooter className="gap-2 sm:gap-2">
            <Button type="button" variant="outline" onClick={handleStayOnPage}>
              Stay
            </Button>
            <Button type="button" variant="destructive" onClick={handleDiscardAndLeave}>
              Discard &amp; Leave
            </Button>
            <Button
              type="button"
              disabled={isSubmitting}
              onClick={() => void handleSaveAndLeave()}
            >
              {isSubmitting && <Loader2 className="size-4 animate-spin" />}
              Save &amp; Leave
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </AuthenticatedAppShell>
  )
}
