// Recipe Detail client (Slice 3B). Fetches GET /api/nutrition/recipes/{id}, renders the hero,
// an interactive macro pie chart, canonical/friendly ingredient display with AI substitution, and
// a live portion adjuster backed by POST /api/nutrition/recipes/{id}/adjust-portions.
"use client"

import { useCallback, useEffect, useState, type FormEvent } from "react"
import Image from "next/image"
import Link from "next/link"
import { useRouter } from "next/navigation"
import axios from "axios"
import {
  AlertCircle,
  ArrowLeft,
  BookmarkPlus,
  CheckCircle2,
  Clock,
  Info,
  Loader2,
  Minus,
  Plus,
  RefreshCw,
  Scale,
  Sparkles,
  Utensils,
  X,
} from "lucide-react"

import { AuthenticatedAppShell } from "@/components/layout/AuthenticatedAppShell"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { showAPIResponseToast } from "@/components/ui/showToast"
import {
  NUTRITION_ALLERGY_LABELS,
  NUTRITION_DIETARY_PREFERENCE_OPTIONS,
  type NutritionAllergy,
} from "@/lib/schemas/nutritionPreferencesSchema"
import {
  RECIPE_DIFFICULTY_OPTIONS,
  RECIPE_MEAL_OPTIONS,
  adjustRecipePortionsRequestSchema,
  adjustRecipePortionsResponseSchema,
  formatFriendlyIngredientQuantity,
  inferRecipeIngredientUnit,
  recipeSchema,
  resolveRecipeImagePath,
  substituteIngredientRequestSchema,
  substituteIngredientResponseSchema,
  type IngredientSubstitute,
  type NutritionDelta,
  type NutritionValues,
  type Recipe,
  type RecipeIngredient,
  type SubstituteIngredientResponse,
} from "@/lib/schemas/nutritionRecipeSchema"
import { RecipeMacroPieChart } from "@/feature/nutrition/recipes/RecipeMacroPieChart"
import { EnhancedRecipeNutritionCard } from "@/feature/nutrition/recipes/EnhancedRecipeNutritionCard"
import { RecipeReviewsSection } from "@/feature/nutrition/recipes/RecipeReviewsSection"

export interface RecipeDetailClientProps {
  recipeId: string
  userEmail: string
}

interface AdjustMeta {
  toolCallCount: number
  fallbackUsed: boolean
}

interface AppliedSubstitution {
  targetIngredientName: string
  substituteName: string
}

interface RecipeCustomizationSnapshot {
  ingredients: RecipeIngredient[]
  perServing: NutritionValues
  total: NutritionValues
}

interface CreateCustomRecipeIngredientPayload {
  id?: string
  name: string
  quantity: number
  unit: "gram" | "milliliter"
}

interface CreateCustomRecipeRequestPayload {
  title: string
  cuisine: string
  meal: string
  servings: number
  ingredients: CreateCustomRecipeIngredientPayload[]
  summary: string
  time: number
  difficulty_level: string
  dietary_tags: string[]
  preparation: Array<{ step: string; description: string; ingredients: string[] }>
}

const RECIPE_SOURCE_LABELS: Record<string, string> = {
  "my-rag-database": "Cookbook Catalog",
  "ai-generated": "AI Generated",
  "user-custom": "My Custom Recipe",
}

const CANONICAL_MEAL_VALUES = new Set<string>(RECIPE_MEAL_OPTIONS)
const CANONICAL_DIFFICULTY_VALUES = new Set<string>(RECIPE_DIFFICULTY_OPTIONS)
const CANONICAL_DIETARY_TAG_VALUES = new Set<string>(NUTRITION_DIETARY_PREFERENCE_OPTIONS)

function formatRecipeSourceLabel(source: string): string {
  const normalizedSource = source.trim().toLowerCase()
  return (
    RECIPE_SOURCE_LABELS[normalizedSource] ??
    source
      .trim()
      .replace(/[-_]+/g, " ")
      .replace(/\b\w/g, (character) => character.toUpperCase())
  )
}

function formatAllergenLabel(allergen: string): string {
  const normalizedAllergen = allergen.trim().toLowerCase()
  if (normalizedAllergen in NUTRITION_ALLERGY_LABELS) {
    return NUTRITION_ALLERGY_LABELS[normalizedAllergen as NutritionAllergy]
  }
  return allergen
    .trim()
    .replace(/[-_]+/g, " ")
    .replace(/\b\w/g, (character) => character.toUpperCase())
}

function formatMacroSummary(nutrition: NutritionValues): string {
  return `${Math.round(nutrition.calories)} kcal · Protein ${Math.round(nutrition.protein)}g · Carbs ${Math.round(nutrition.carbs)}g · Fats ${Math.round(nutrition.fats)}g`
}

function buildCustomizedRecipeRequestPayload(
  recipe: Recipe,
  ingredients: RecipeIngredient[],
  displayServings: number
): CreateCustomRecipeRequestPayload {
  const safeDisplayServings =
    Number.isFinite(displayServings) && displayServings > 0 ? displayServings : recipe.servings
  const saveServings = Math.min(24, Math.max(1, Math.round(safeDisplayServings || 1)))
  const quantityScaleBackFactor = safeDisplayServings > 0 ? saveServings / safeDisplayServings : 1

  const payloadIngredients: CreateCustomRecipeIngredientPayload[] = ingredients
    .map((ingredient) => {
      const name = ingredient.name.trim()
      const scaledQuantity = roundToTwoDecimals(ingredient.quantity * quantityScaleBackFactor)
      const quantity = Number.isFinite(scaledQuantity) && scaledQuantity > 0 ? scaledQuantity : 1
      const trimmedId = (ingredient.id ?? "").trim()
      const ingredientPayload: CreateCustomRecipeIngredientPayload = {
        name,
        quantity,
        unit: inferRecipeIngredientUnit(name),
      }
      if (trimmedId) {
        ingredientPayload.id = trimmedId
      }
      return ingredientPayload
    })
    .filter((ingredient) => ingredient.name.length > 0)

  const mealCandidate = recipe.meal.trim().toLowerCase()
  const difficultyCandidate = recipe.difficulty_level.trim().toLowerCase()
  const dietaryTags = Array.from(
    new Set(
      recipe.dietary_tags
        .map((tag) => tag.trim().toLowerCase())
        .filter((tag) => CANONICAL_DIETARY_TAG_VALUES.has(tag))
    )
  )
  const preparation =
    recipe.preparation.length > 0
      ? recipe.preparation.map((step, index) => ({
          step: step.step.trim() || String(index + 1),
          description: step.description.trim() || step.step.trim() || `Step ${index + 1}`,
          ingredients: step.ingredients ?? [],
        }))
      : [
          {
            step: "1",
            description:
              recipe.summary.trim() || "Prepare the ingredients and cook to your liking.",
            ingredients: [],
          },
        ]
  const rawTime = Number.isFinite(recipe.time) ? Math.round(recipe.time) : 0
  const time = rawTime > 0 ? Math.min(600, Math.max(1, rawTime)) : 15

  return {
    title: recipe.title.trim() || "Customized Recipe",
    cuisine: recipe.cuisine.trim() || "Other",
    meal: CANONICAL_MEAL_VALUES.has(mealCandidate) ? mealCandidate : "dinner",
    servings: saveServings,
    ingredients: payloadIngredients,
    summary: recipe.summary.trim(),
    time,
    difficulty_level: CANONICAL_DIFFICULTY_VALUES.has(difficultyCandidate)
      ? difficultyCandidate
      : "easy",
    dietary_tags: dietaryTags,
    preparation,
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

function roundToSingleDecimal(value: number): number {
  return Math.round(value * 10) / 10
}

function roundToTwoDecimals(value: number): number {
  return Math.round(value * 100) / 100
}

function scaleNutritionValues(nutrition: NutritionValues, factor: number): NutritionValues {
  return {
    calories: roundToTwoDecimals(nutrition.calories * factor),
    carbs: roundToTwoDecimals(nutrition.carbs * factor),
    protein: roundToTwoDecimals(nutrition.protein * factor),
    fats: roundToTwoDecimals(nutrition.fats * factor),
  }
}

function formatDifficultyLabel(difficulty: string): string {
  return difficulty.charAt(0).toUpperCase() + difficulty.slice(1)
}

function formatIngredientQuantity(
  ingredient: RecipeIngredient,
  friendlyUnits: boolean
): string {
  const unit = inferRecipeIngredientUnit(ingredient.name)
  if (friendlyUnits) {
    return formatFriendlyIngredientQuantity(ingredient.quantity, unit)
  }
  const rounded = roundToSingleDecimal(ingredient.quantity)
  const suffix = unit === "milliliter" ? "ml" : "g"
  return `${rounded} ${suffix}`
}

function formatSignedNumber(value: number): string {
  const rounded = Math.round(value * 10) / 10
  return rounded > 0 ? `+${rounded}` : `${rounded}`
}

function deltaToneClass(value: number): string {
  if (value > 0) return "text-rose-600 dark:text-rose-400"
  if (value < 0) return "text-emerald-600 dark:text-emerald-400"
  return "text-muted-foreground"
}

function MacroCard({
  label,
  value,
  unit,
}: {
  label: string
  value: number
  unit: string
}) {
  return (
    <div className="rounded-xl border border-border/80 bg-card p-3 text-center shadow-sm">
      <p className="text-xs font-medium text-muted-foreground">{label}</p>
      <p className="mt-1 text-lg font-semibold text-foreground">
        {Math.round(value)}
        <span className="ml-1 text-xs font-normal text-muted-foreground">{unit}</span>
      </p>
    </div>
  )
}

function DeltaRow({ label, delta }: { label: string; delta: NutritionDelta }) {
  return (
    <div className="flex flex-wrap items-center gap-2 text-sm leading-relaxed">
      <span className="w-28 text-foreground/90">{label}</span>
      <span className={deltaToneClass(delta.calories)}>{formatSignedNumber(delta.calories)} kcal</span>
      <span className={deltaToneClass(delta.protein)}>Protein {formatSignedNumber(delta.protein)}g</span>
      <span className={deltaToneClass(delta.carbs)}>Carbs {formatSignedNumber(delta.carbs)}g</span>
      <span className={deltaToneClass(delta.fats)}>Fats {formatSignedNumber(delta.fats)}g</span>
    </div>
  )
}

function SubstituteCard({
  substitute,
  onApplyToRecipe,
}: {
  substitute: IngredientSubstitute
  onApplyToRecipe: () => void
}) {
  return (
    <div className="rounded-xl border border-border bg-background/60 p-3 shadow-xs">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <span className="text-sm font-semibold text-foreground">{substitute.name}</span>
          <span className="rounded-full border border-border bg-muted/60 px-2 py-0.5 text-xs text-muted-foreground">
            {roundToSingleDecimal(substitute.quantity)} {substitute.unit === "milliliter" ? "ml" : "g"}
          </span>
        </div>
        {substitute.usesAvailableIngredient && (
          <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/10 px-2 py-0.5 text-xs font-medium text-emerald-700 dark:text-emerald-300">
            <CheckCircle2 className="size-3" />
            In your pantry
          </span>
        )}
      </div>
      <p className="mt-1 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">{substitute.reason}</p>
      <div className="mt-2 border-t border-border/60 pt-2">
        <p className="text-sm font-semibold text-foreground">Updated nutrition</p>
        <p className="mt-1 text-sm leading-relaxed text-foreground/90">
          {formatMacroSummary(substitute.updatedNutrition)}
        </p>
        <div className="mt-1.5 space-y-0.5">
          <DeltaRow label="Nutrition change" delta={substitute.nutritionDelta} />
        </div>
      </div>
      <div className="mt-3 flex justify-end border-t border-border/60 pt-2">
        <Button type="button" size="sm" onClick={onApplyToRecipe}>
          <CheckCircle2 className="size-3.5" />
          Apply to Recipe
        </Button>
      </div>
    </div>
  )
}

export function RecipeDetailClient({ recipeId, userEmail }: RecipeDetailClientProps) {
  const router = useRouter()
  const [recipe, setRecipe] = useState<Recipe | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)

  const [displayServings, setDisplayServings] = useState(0)
  const [servingsDraft, setServingsDraft] = useState("")
  const [adjustedIngredients, setAdjustedIngredients] = useState<RecipeIngredient[]>([])
  const [perServing, setPerServing] = useState<NutritionValues | null>(null)
  const [total, setTotal] = useState<NutritionValues | null>(null)
  const [isAdjusting, setIsAdjusting] = useState(false)
  const [adjustError, setAdjustError] = useState<string | null>(null)
  const [adjustMeta, setAdjustMeta] = useState<AdjustMeta | null>(null)

  const [friendlyUnits, setFriendlyUnits] = useState(false)
  const [substituteTarget, setSubstituteTarget] = useState<string | null>(null)
  const [availableDraft, setAvailableDraft] = useState("")
  const [substituteResult, setSubstituteResult] = useState<SubstituteIngredientResponse | null>(null)
  const [substituteError, setSubstituteError] = useState<string | null>(null)
  const [isSubstituting, setIsSubstituting] = useState(false)

  const [appliedSubstitutions, setAppliedSubstitutions] = useState<AppliedSubstitution[]>([])
  const [originalSnapshot, setOriginalSnapshot] = useState<RecipeCustomizationSnapshot | null>(null)
  const [isSavingCustomizedRecipe, setIsSavingCustomizedRecipe] = useState(false)
  const [savedCustomRecipe, setSavedCustomRecipe] = useState<{ id: string | null } | null>(null)
  const [saveCustomizedRecipeError, setSaveCustomizedRecipeError] = useState<string | null>(null)

  const applyRecipePayload = useCallback((rawPayload: unknown) => {
    const parsed = recipeSchema.safeParse(rawPayload)
    if (!parsed.success) {
      setLoadError("Received an unexpected recipe payload from the server.")
      return
    }
    const data = parsed.data
    setRecipe(data)
    setDisplayServings(data.servings)
    setServingsDraft(String(data.servings))
    setAdjustedIngredients(data.ingredients)
    setPerServing(data.nutrition)
    setTotal(scaleNutritionValues(data.nutrition, data.servings))
    setAppliedSubstitutions([])
    setOriginalSnapshot(null)
    setSavedCustomRecipe(null)
    setSaveCustomizedRecipeError(null)
    setLoadError(null)
  }, [])

  const fetchRecipe = useCallback(async () => {
    setIsLoading(true)
    setLoadError(null)
    try {
      const response = await axios.get<unknown>(`/api/nutrition/recipes/${recipeId}`, {
        withCredentials: true,
      })
      applyRecipePayload(response.data)
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      setLoadError(extractApiErrorMessage(error, "Unable to load this recipe right now."))
    } finally {
      setIsLoading(false)
    }
  }, [recipeId, router, applyRecipePayload])

  useEffect(() => {
    let cancelled = false

    axios
      .get<unknown>(`/api/nutrition/recipes/${recipeId}`, { withCredentials: true })
      .then((response) => {
        if (!cancelled) applyRecipePayload(response.data)
      })
      .catch((error: unknown) => {
        if (cancelled) return
        if (axios.isAxiosError(error) && error.response?.status === 401) {
          router.replace("/")
          router.refresh()
          return
        }
        setLoadError(extractApiErrorMessage(error, "Unable to load this recipe right now."))
      })
      .finally(() => {
        if (!cancelled) setIsLoading(false)
      })

    return () => {
      cancelled = true
    }
  }, [recipeId, router, applyRecipePayload])

  async function applyServings(nextServings: number) {
    if (!recipe) return
    const parsed = adjustRecipePortionsRequestSchema.safeParse({ servings: nextServings })
    if (!parsed.success) {
      setAdjustError(parsed.error.issues[0]?.message ?? "Invalid servings.")
      return
    }

    setIsAdjusting(true)
    setAdjustError(null)
    try {
      const response = await axios.post<unknown>(
        `/api/nutrition/recipes/${recipe.id}/adjust-portions`,
        { servings: nextServings },
        { withCredentials: true }
      )
      const result = adjustRecipePortionsResponseSchema.safeParse(response.data)
      if (!result.success) {
        setAdjustError("Received an unexpected portion adjustment from the server.")
        return
      }
      setDisplayServings(result.data.servings)
      setServingsDraft(String(result.data.servings))
      setAdjustedIngredients(result.data.ingredients)
      setPerServing(result.data.perServing)
      setTotal(result.data.total)
      setAppliedSubstitutions([])
      setOriginalSnapshot(null)
      setSavedCustomRecipe(null)
      setSaveCustomizedRecipeError(null)
      setAdjustMeta({
        toolCallCount: result.data.toolCallCount,
        fallbackUsed: result.data.fallbackUsed,
      })
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      setAdjustError(extractApiErrorMessage(error, "Unable to adjust portions right now."))
    } finally {
      setIsAdjusting(false)
    }
  }

  function stepServings(delta: number) {
    const next = Math.min(24, Math.max(0.5, roundToSingleDecimal(displayServings + delta)))
    setServingsDraft(String(next))
    void applyServings(next)
  }

  function commitServingsDraft() {
    const value = Number(servingsDraft)
    if (!Number.isFinite(value)) {
      setServingsDraft(String(displayServings))
      return
    }
    const clamped = Math.min(24, Math.max(0.5, roundToSingleDecimal(value)))
    setServingsDraft(String(clamped))
    void applyServings(clamped)
  }

  function openSubstitutePanel(ingredientName: string) {
    setSubstituteTarget(ingredientName)
    setAvailableDraft("")
    setSubstituteResult(null)
    setSubstituteError(null)
  }

  function closeSubstitutePanel() {
    setSubstituteTarget(null)
    setSubstituteResult(null)
    setSubstituteError(null)
  }

  function applySubstituteToRecipe(substitute: IngredientSubstitute) {
    if (!substituteTarget || !perServing || !total) return

    const targetIngredientName = substituteTarget
    const targetIndex = adjustedIngredients.findIndex(
      (ingredient) => ingredient.name === targetIngredientName
    )
    if (targetIndex === -1) return

    if (!originalSnapshot) {
      setOriginalSnapshot({
        ingredients: adjustedIngredients,
        perServing,
        total,
      })
    }

    const targetIngredient = adjustedIngredients[targetIndex]
    const replacementIngredient: RecipeIngredient = {
      id: substitute.ingredientId?.trim() || targetIngredient.id,
      name: substitute.name,
      quantity: substitute.quantity,
    }
    const nextIngredients = adjustedIngredients.map((ingredient, index) =>
      index === targetIndex ? replacementIngredient : ingredient
    )

    setAdjustedIngredients(nextIngredients)
    setPerServing(substitute.updatedNutrition)
    setTotal(scaleNutritionValues(substitute.updatedNutrition, displayServings))
    setAppliedSubstitutions((previous) => [
      ...previous,
      {
        targetIngredientName,
        substituteName: substitute.name,
      },
    ])
    setSavedCustomRecipe(null)
    setSaveCustomizedRecipeError(null)
    closeSubstitutePanel()
  }

  function resetAppliedSubstitutions() {
    if (originalSnapshot) {
      setAdjustedIngredients(originalSnapshot.ingredients)
      setPerServing(originalSnapshot.perServing)
      setTotal(originalSnapshot.total)
    }
    setOriginalSnapshot(null)
    setAppliedSubstitutions([])
    setSavedCustomRecipe(null)
    setSaveCustomizedRecipeError(null)
  }

  async function handleSaveCustomizedRecipe() {
    if (!recipe || appliedSubstitutions.length === 0 || isSavingCustomizedRecipe) return

    const requestPayload = buildCustomizedRecipeRequestPayload(
      recipe,
      adjustedIngredients,
      displayServings
    )
    if (requestPayload.ingredients.length === 0) {
      showAPIResponseToast({
        type: "error",
        title: "Save Failed",
        message: "This customized recipe has no ingredients to save.",
      })
      return
    }

    setIsSavingCustomizedRecipe(true)
    setSaveCustomizedRecipeError(null)
    try {
      const response = await axios.post<unknown>("/api/nutrition/recipes", requestPayload, {
        withCredentials: true,
      })
      const parsedSavedRecipe = recipeSchema.safeParse(response.data)
      setSavedCustomRecipe({
        id: parsedSavedRecipe.success ? parsedSavedRecipe.data.id : null,
      })
      showAPIResponseToast({
        type: "success",
        title: "Recipe Saved",
        message: "Your customized recipe was saved as a new recipe.",
      })
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      const errorMessage = extractApiErrorMessage(
        error,
        "Unable to save this customized recipe right now."
      )
      setSaveCustomizedRecipeError(errorMessage)
      showAPIResponseToast({
        type: "error",
        title: "Save Failed",
        message: errorMessage,
      })
    } finally {
      setIsSavingCustomizedRecipe(false)
    }
  }

  async function handleSubstitute(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!recipe || !substituteTarget) return

    const availableIngredients = availableDraft
      .split(",")
      .map((item) => item.trim())
      .filter((item) => item.length > 0)

    const parsed = substituteIngredientRequestSchema.safeParse({
      targetIngredientName: substituteTarget,
      availableIngredients,
    })
    if (!parsed.success) {
      setSubstituteError(parsed.error.issues[0]?.message ?? "Invalid substitution request.")
      return
    }

    setIsSubstituting(true)
    setSubstituteError(null)
    try {
      const response = await axios.post<unknown>(
        `/api/nutrition/recipes/${recipe.id}/substitute`,
        parsed.data,
        { withCredentials: true }
      )
      const result = substituteIngredientResponseSchema.safeParse(response.data)
      if (!result.success) {
        setSubstituteError("Received an unexpected substitution from the server.")
        return
      }
      setSubstituteResult(result.data)
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      setSubstituteError(extractApiErrorMessage(error, "Unable to substitute this ingredient right now."))
    } finally {
      setIsSubstituting(false)
    }
  }

  return (
    <AuthenticatedAppShell
      pageTitle={recipe?.title ?? "Recipe Details"}
      userEmail={userEmail}
      contentMaxWidthClassName="max-w-5xl"
      breadcrumb={
        <Link
          href="/nutrition/recipes"
          className="inline-flex items-center gap-1 text-xs font-medium text-muted-foreground transition-colors hover:text-primary focus-visible:outline-2 focus-visible:outline-ring"
        >
          <ArrowLeft className="size-3.5" aria-hidden="true" />
          <span>Back to Cookbook</span>
        </Link>
      }
    >
      {isLoading ? (
          <div className="flex min-h-64 flex-col items-center justify-center gap-3 rounded-2xl border border-border/80 bg-card p-8 shadow-sm">
            <Loader2 className="size-6 animate-spin text-primary" />
            <p className="text-sm text-muted-foreground">Loading recipe...</p>
          </div>
        ) : loadError || !recipe ? (
          <div className="flex flex-col items-center justify-center gap-4 rounded-2xl border border-destructive/40 bg-card p-8 text-center shadow-sm">
            <div className="flex items-center gap-2 text-sm text-destructive">
              <AlertCircle className="size-4 shrink-0" />
              <span>{loadError ?? "Recipe not found."}</span>
            </div>
            <Button type="button" variant="outline" size="sm" onClick={() => void fetchRecipe()}>
              <RefreshCw className="size-4" />
              Try Again
            </Button>
          </div>
        ) : (
          <>
            {/* Hero */}
            <section className="overflow-hidden rounded-2xl border border-border/80 bg-card shadow-sm">
              <div className="relative aspect-[16/9] max-h-80 w-full overflow-hidden">
                <Image
                  src={resolveRecipeImagePath(recipe.img, recipe.meal, recipe.cuisine)}
                  alt={recipe.title}
                  width={1280}
                  height={720}
                  className="h-full w-full object-cover"
                />
              </div>
              <div className="flex flex-col gap-4 p-6">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="inline-flex items-center gap-1.5 rounded-full bg-primary/10 px-2.5 py-0.5 text-xs font-semibold text-primary">
                    <Utensils className="size-3.5" />
                    Smart Cookbook
                  </span>
                  <span className="rounded-full border border-border bg-muted/60 px-2.5 py-0.5 text-xs text-muted-foreground">
                    {formatRecipeSourceLabel(recipe.source)}
                  </span>
                </div>
                <h1 className="text-2xl font-bold tracking-tight text-foreground sm:text-3xl">
                  {recipe.title}
                </h1>
                {recipe.summary && (
                  <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                    {recipe.summary}
                  </p>
                )}
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-sm text-muted-foreground">
                  <span className="capitalize">{recipe.cuisine}</span>
                  <span aria-hidden="true">&middot;</span>
                  <span className="capitalize">{recipe.meal}</span>
                  <span aria-hidden="true">&middot;</span>
                  <span className="inline-flex items-center gap-1">
                    <Clock className="size-4" />
                    {recipe.time} min
                  </span>
                  <span aria-hidden="true">&middot;</span>
                  <span>{formatDifficultyLabel(recipe.difficulty_level)}</span>
                </div>
                {recipe.dietary_tags.length > 0 && (
                  <div className="flex flex-wrap gap-1.5">
                    {recipe.dietary_tags.map((tag) => (
                      <span
                        key={tag}
                        className="rounded-full border border-border bg-muted/60 px-2.5 py-0.5 text-xs font-medium text-muted-foreground capitalize"
                      >
                        {tag.replace(/-/g, " ")}
                      </span>
                    ))}
                  </div>
                )}
                {recipe.allergens.length > 0 && (
                  <div className="flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-sm text-amber-800 dark:text-amber-200">
                    <AlertCircle className="mt-0.5 size-4 shrink-0" />
                    <span>
                      Contains allergens:{" "}
                      <strong>{recipe.allergens.map(formatAllergenLabel).join(", ")}</strong>
                    </span>
                  </div>
                )}
              </div>
            </section>

            {/* Macros */}
            <section className="rounded-2xl border border-border/80 bg-card p-6 shadow-sm">
              <h2 className="text-xl font-bold tracking-tight text-balance text-foreground">Macronutrients</h2>
              <div className="mt-4 grid grid-cols-1 gap-6 md:grid-cols-2">
                {perServing && <RecipeMacroPieChart nutrition={perServing} />}
                <div className="flex flex-col justify-center gap-3">
                  <p className="text-sm font-semibold text-foreground">
                    Per serving
                  </p>
                  <div className="grid grid-cols-2 gap-3">
                    {perServing && (
                      <>
                        <MacroCard label="Calories" value={perServing.calories} unit="kcal" />
                        <MacroCard label="Protein" value={perServing.protein} unit="g" />
                        <MacroCard label="Carbs" value={perServing.carbs} unit="g" />
                        <MacroCard label="Fats" value={perServing.fats} unit="g" />
                      </>
                    )}
                  </div>
                  {total && (
                    <div className="mt-2 rounded-xl border border-border/60 bg-muted/30 p-3 text-center">
                      <p className="text-xs font-medium text-muted-foreground">Total for {displayServings} serving(s)</p>
                      <p className="mt-1 text-sm font-semibold text-foreground">
                        {formatMacroSummary(total)}
                      </p>
                    </div>
                  )}
                </div>
              </div>
            </section>

            {/* Enhanced nutrition (Q5) */}
            <EnhancedRecipeNutritionCard enhancedNutrition={recipe.enhanced_nutrition} />

            {/* Portion adjuster */}
            <section className="rounded-2xl border border-border/80 bg-card p-6 shadow-sm">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="flex items-center gap-2.5">
                  <span className="rounded-lg bg-primary/10 p-1.5 text-primary">
                    <Scale className="size-4" />
                  </span>
                  <h2 className="text-xl font-bold tracking-tight text-balance text-foreground">Portions</h2>
                </div>
                {adjustMeta && (
                  <span className="inline-flex min-h-7 items-center gap-1.5 rounded-full bg-emerald-500/10 px-3 py-1 text-xs font-medium text-emerald-700 dark:text-emerald-300">
                    <RefreshCw className="size-3" />
                    Nutrition updated (calculate_nutrition)
                  </span>
                )}
              </div>

              <div className="mt-4 flex flex-wrap items-center gap-3">
                <div className="flex items-center gap-2">
                  <Button
                    type="button"
                    variant="outline"
                    size="icon"
                    aria-label="Decrease servings"
                    disabled={isAdjusting || displayServings <= 0.5}
                    onClick={() => stepServings(-0.5)}
                  >
                    <Minus className="size-4" />
                  </Button>
                  <Input
                    type="number"
                    inputMode="decimal"
                    min={0.5}
                    max={24}
                    step={0.5}
                    value={servingsDraft}
                    className="w-24 text-center"
                    aria-label="Servings"
                    onChange={(event) => setServingsDraft(event.target.value)}
                    onBlur={commitServingsDraft}
                    onKeyDown={(event) => {
                      if (event.key === "Enter") {
                        event.preventDefault()
                        commitServingsDraft()
                      }
                    }}
                  />
                  <Button
                    type="button"
                    variant="outline"
                    size="icon"
                    aria-label="Increase servings"
                    disabled={isAdjusting || displayServings >= 24}
                    onClick={() => stepServings(0.5)}
                  >
                    <Plus className="size-4" />
                  </Button>
                </div>
                {isAdjusting && (
                  <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
                    <Loader2 className="size-3.5 animate-spin" />
                    Recalculating...
                  </span>
                )}
                {adjustMeta?.fallbackUsed && (
                  <span className="text-sm leading-relaxed text-amber-600 dark:text-amber-400">
                    Deterministic fallback used for nutrition.
                  </span>
                )}
              </div>
              {adjustError && (
                <div className="mt-3 flex items-center gap-2 text-sm text-destructive">
                  <AlertCircle className="size-4 shrink-0" />
                  <span>{adjustError}</span>
                </div>
              )}
            </section>

            {/* Ingredients */}
            <section className="rounded-2xl border border-border/80 bg-card p-6 shadow-sm">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <h2 className="text-xl font-bold tracking-tight text-balance text-foreground">Ingredients</h2>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => setFriendlyUnits((previous) => !previous)}
                >
                  {friendlyUnits
                    ? "Showing: Kitchen Measures (cups / oz)"
                    : "Showing: Metric (g / ml)"}
                </Button>
              </div>

              {appliedSubstitutions.length > 0 && (
                <div className="mt-4 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-emerald-500/30 bg-emerald-500/10 px-3 py-2">
                  <div className="flex flex-wrap items-center gap-2 text-sm font-medium text-emerald-800 dark:text-emerald-200">
                    <CheckCircle2 className="size-4 shrink-0" />
                    <span>Customized ingredients applied</span>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={resetAppliedSubstitutions}
                    >
                      <RefreshCw className="size-3.5" />
                      Reset to Original
                    </Button>
                    {savedCustomRecipe ? (
                      <>
                        <span className="inline-flex items-center gap-1.5 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-2.5 py-1 text-xs font-semibold text-emerald-700 dark:text-emerald-300">
                          <CheckCircle2 className="size-3.5" />
                          Saved!
                        </span>
                        {savedCustomRecipe.id && (
                          <Link
                            href={`/nutrition/recipes/${savedCustomRecipe.id}`}
                            className="text-xs font-medium text-primary underline-offset-4 hover:underline"
                          >
                            View saved recipe
                          </Link>
                        )}
                      </>
                    ) : (
                      <Button
                        type="button"
                        size="sm"
                        disabled={isSavingCustomizedRecipe}
                        onClick={() => void handleSaveCustomizedRecipe()}
                      >
                        {isSavingCustomizedRecipe ? (
                          <Loader2 className="size-3.5 animate-spin" />
                        ) : (
                          <BookmarkPlus className="size-3.5" />
                        )}
                        {isSavingCustomizedRecipe ? "Saving..." : "Save as My Recipe"}
                      </Button>
                    )}
                  </div>
                </div>
              )}
              {saveCustomizedRecipeError && (
                <div className="mt-3 flex items-center gap-2 text-sm text-destructive">
                  <AlertCircle className="size-4 shrink-0" />
                  <span>{saveCustomizedRecipeError}</span>
                </div>
              )}

              <ul className="mt-4 grid grid-cols-1 gap-2 sm:grid-cols-2">
                {adjustedIngredients.map((ingredient) => (
                  <li
                    key={ingredient.id || ingredient.name}
                    className="flex items-center justify-between gap-2 rounded-lg border border-border/60 bg-background/60 px-3 py-2"
                  >
                    <div className="flex flex-col">
                      <span className="text-sm font-medium text-foreground">{ingredient.name}</span>
                      <span className="text-xs text-muted-foreground">
                        {formatIngredientQuantity(ingredient, friendlyUnits)}
                      </span>
                    </div>
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => openSubstitutePanel(ingredient.name)}
                    >
                      <Sparkles className="size-3.5 text-primary" />
                      Substitute
                    </Button>
                  </li>
                ))}
              </ul>

              {substituteTarget && (
                <div className="mt-4 rounded-xl border border-primary/30 bg-primary/5 p-4">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2 text-base font-semibold text-balance text-foreground">
                      <Sparkles className="size-4 text-primary" />
                      Substitute &quot;{substituteTarget}&quot;
                    </div>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label="Close substitution panel"
                      onClick={closeSubstitutePanel}
                    >
                      <X className="size-3.5" />
                    </Button>
                  </div>

                  <form className="mt-3 flex flex-col gap-3" onSubmit={handleSubstitute} noValidate>
                    <div className="flex flex-col gap-1.5">
                      <label
                        htmlFor="available-ingredients"
                        className="text-sm leading-relaxed text-foreground/90 text-pretty break-words"
                      >
                        Optional: list ingredients you already have at home, separated by commas
                      </label>
                      <Input
                        id="available-ingredients"
                        value={availableDraft}
                        placeholder="e.g., tofu, cashews, nutritional yeast"
                        onChange={(event) => setAvailableDraft(event.target.value)}
                      />
                    </div>
                    <div className="flex justify-end">
                      <Button type="submit" disabled={isSubstituting}>
                        {isSubstituting ? (
                          <Loader2 className="size-4 animate-spin" />
                        ) : (
                          <Sparkles className="size-4" />
                        )}
                        {isSubstituting ? "Finding substitutes..." : "Find Substitutes"}
                      </Button>
                    </div>
                  </form>

                  {substituteError && (
                    <div className="mt-3 flex items-center gap-2 text-sm text-destructive">
                      <AlertCircle className="size-4 shrink-0" />
                      <span>{substituteError}</span>
                    </div>
                  )}

                  {substituteResult && (
                    <div className="mt-4 flex flex-col gap-3">
                      {substituteResult.fallbackUsed && (
                        <p className="max-w-[65ch] text-sm leading-relaxed text-pretty break-words text-amber-600 dark:text-amber-400">
                          Deterministic fallback used
                          {substituteResult.fallbackReason ? ` — ${substituteResult.fallbackReason}` : "."}
                        </p>
                      )}
                      {substituteResult.substitutes.length === 0 ? (
                        <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                          No safe substitutes were found for this ingredient.
                        </p>
                      ) : (
                        substituteResult.substitutes.map((substitute, index) => (
                          <SubstituteCard
                            key={`${substitute.name}-${index}`}
                            substitute={substitute}
                            onApplyToRecipe={() => applySubstituteToRecipe(substitute)}
                          />
                        ))
                      )}
                      <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
                        <Info className="size-3.5" />
                        Model: {substituteResult.modelUsed || "deterministic"}
                      </p>
                    </div>
                  )}
                </div>
              )}
            </section>

            {/* Preparation */}
            <section className="rounded-2xl border border-border/80 bg-card p-6 shadow-sm">
              <h2 className="text-xl font-bold tracking-tight text-balance text-foreground">Preparation</h2>
              <ol className="mt-4 flex flex-col gap-4">
                {recipe.preparation.map((step, index) => (
                  <li key={`${step.step}-${index}`} className="flex gap-3">
                    <span className="flex size-7 shrink-0 items-center justify-center rounded-full bg-primary/10 text-sm font-semibold text-primary">
                      {index + 1}
                    </span>
                    <div className="flex flex-col gap-1">
                      <p className="text-base font-semibold text-balance text-foreground">{step.step}</p>
                      {step.description && (
                        <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">{step.description}</p>
                      )}
                    </div>
                  </li>
                ))}
              </ol>
            </section>

            {/* Community reviews (Q4) */}
            <RecipeReviewsSection recipeId={recipe.id} />
          </>
        )}
    </AuthenticatedAppShell>
  )
}
