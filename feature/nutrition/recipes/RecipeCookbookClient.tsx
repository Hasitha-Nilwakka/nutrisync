// Smart Cookbook client (Slice 3B). Renders a searchable, filterable, paginated recipe list
// backed by GET /api/nutrition/recipes (with optional semantic RAG search) plus the AI recipe
// generator modal. Mirrors Part 1's sticky branded header and theme conventions.
"use client"

import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react"
import Image from "next/image"
import Link from "next/link"
import { useRouter } from "next/navigation"
import axios from "axios"
import {
  AlertCircle,
  ArrowLeft,
  ArrowRight,
  BadgeCheck,
  ChevronDown,
  ChevronUp,
  Clock,
  Flame,
  Search,
  SlidersHorizontal,
  Sparkles,
  Star,
  Utensils,
  X,
} from "lucide-react"

import { AuthenticatedAppShell } from "@/components/layout/AuthenticatedAppShell"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import {
  NUTRITION_ALLERGY_LABELS,
  NUTRITION_ALLERGY_OPTIONS,
  NUTRITION_DIETARY_PREFERENCE_LABELS,
  NUTRITION_DIETARY_PREFERENCE_OPTIONS,
  type NutritionAllergy,
  type NutritionDietaryPreference,
} from "@/lib/schemas/nutritionPreferencesSchema"
import {
  recipeFilterSchema,
  resolveRecipeImagePath,
  type RecipeFilter,
  type RecipeMeal,
} from "@/lib/schemas/nutritionRecipeSchema"
import {
  micronutrientFilterSchema,
  qualityRecipeSearchResponseSchema,
  type MicronutrientFilter,
  type QualityRecipe,
} from "@/lib/schemas/nutritionQualitySchema"
import { RecipeGeneratorModal } from "@/feature/nutrition/recipes/RecipeGeneratorModal"

export interface RecipeCookbookClientProps {
  userEmail: string
}

const PAGE_SIZE = 12

const SELECT_FIELD_CLASS =
  "h-8 w-full rounded-lg border border-input bg-transparent px-2.5 py-1 text-sm transition-colors outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 md:text-sm dark:bg-input/30"

interface RecipeFilterFormState {
  q: string
  semantic: boolean
  meal: string
  cuisine: string
  dietaryTags: NutritionDietaryPreference[]
  excludeAllergens: NutritionAllergy[]
  applyProfileRestrictions: boolean
  ingredient: string
  minCalories: string
  maxCalories: string
  minProtein: string
  maxProtein: string
  minCarbs: string
  maxCarbs: string
  minFats: string
  maxFats: string
  maxTime: string
  minFiber: string
  minIron: string
  minVitaminD: string
  minCalcium: string
}

const DEFAULT_FILTERS: RecipeFilterFormState = {
  q: "",
  semantic: false,
  meal: "all",
  cuisine: "",
  dietaryTags: [],
  excludeAllergens: [],
  applyProfileRestrictions: true,
  ingredient: "",
  minCalories: "",
  maxCalories: "",
  minProtein: "",
  maxProtein: "",
  minCarbs: "",
  maxCarbs: "",
  minFats: "",
  maxFats: "",
  maxTime: "",
  minFiber: "",
  minIron: "",
  minVitaminD: "",
  minCalcium: "",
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

function parseOptionalNumber(raw: string): number | undefined {
  const trimmed = raw.trim()
  if (trimmed === "") {
    return undefined
  }
  const parsed = Number(trimmed)
  return Number.isFinite(parsed) ? parsed : undefined
}

function buildFilterCandidate(state: RecipeFilterFormState): RecipeFilter {
  return {
    q: state.q.trim() || undefined,
    semantic: state.semantic,
    meal: state.meal === "all" ? undefined : (state.meal as RecipeMeal),
    cuisine: state.cuisine.trim() || undefined,
    dietaryTags: state.dietaryTags.length > 0 ? state.dietaryTags : undefined,
    excludeAllergens: state.excludeAllergens.length > 0 ? state.excludeAllergens : undefined,
    applyProfileRestrictions: state.applyProfileRestrictions,
    ingredient: state.ingredient.trim() || undefined,
    minCalories: parseOptionalNumber(state.minCalories),
    maxCalories: parseOptionalNumber(state.maxCalories),
    minProtein: parseOptionalNumber(state.minProtein),
    maxProtein: parseOptionalNumber(state.maxProtein),
    minCarbs: parseOptionalNumber(state.minCarbs),
    maxCarbs: parseOptionalNumber(state.maxCarbs),
    minFats: parseOptionalNumber(state.minFats),
    maxFats: parseOptionalNumber(state.maxFats),
    maxTime: parseOptionalNumber(state.maxTime),
  }
}

function buildRecipeQueryParams(
  filter: RecipeFilter,
  page: number,
  pageSize: number
): Record<string, string | number | boolean> {
  const params: Record<string, string | number | boolean> = { page, pageSize }
  if (filter.q) params.q = filter.q
  if (filter.semantic) params.semantic = true
  if (filter.meal) params.meal = filter.meal
  if (filter.cuisine) params.cuisine = filter.cuisine
  if (filter.dietaryTags && filter.dietaryTags.length > 0) {
    params.dietaryTags = filter.dietaryTags.join(",")
  }
  if (filter.excludeAllergens && filter.excludeAllergens.length > 0) {
    params.excludeAllergens = filter.excludeAllergens.join(",")
  }
  params.applyProfileRestrictions = filter.applyProfileRestrictions ?? true
  if (filter.ingredient) params.ingredient = filter.ingredient
  if (filter.minCalories !== undefined) params.minCalories = filter.minCalories
  if (filter.maxCalories !== undefined) params.maxCalories = filter.maxCalories
  if (filter.minProtein !== undefined) params.minProtein = filter.minProtein
  if (filter.maxProtein !== undefined) params.maxProtein = filter.maxProtein
  if (filter.minCarbs !== undefined) params.minCarbs = filter.minCarbs
  if (filter.maxCarbs !== undefined) params.maxCarbs = filter.maxCarbs
  if (filter.minFats !== undefined) params.minFats = filter.minFats
  if (filter.maxFats !== undefined) params.maxFats = filter.maxFats
  if (filter.maxTime !== undefined) params.maxTime = filter.maxTime
  return params
}

function buildMicronutrientQueryParams(
  filter: MicronutrientFilter
): Record<string, number> {
  const params: Record<string, number> = {}
  if (filter.minFiber !== undefined) params.minFiber = filter.minFiber
  if (filter.minIron !== undefined) params.minIron = filter.minIron
  if (filter.minVitaminD !== undefined) params.minVitaminD = filter.minVitaminD
  if (filter.minCalcium !== undefined) params.minCalcium = filter.minCalcium
  return params
}

function formatDifficultyLabel(difficulty: string): string {
  return difficulty.charAt(0).toUpperCase() + difficulty.slice(1)
}

function RecipeCard({ recipe }: { recipe: QualityRecipe }) {
  const imagePath = resolveRecipeImagePath(recipe.img, recipe.meal, recipe.cuisine)
  return (
    <Link
      href={`/nutrition/recipes/${recipe.id}`}
      className="group flex flex-col overflow-hidden rounded-2xl border border-border/80 bg-card shadow-sm transition-all hover:-translate-y-0.5 hover:border-ring/50 hover:shadow-md"
    >
      <div className="relative aspect-[16/10] w-full overflow-hidden bg-muted">
        <Image
          src={imagePath}
          alt={recipe.title}
          width={640}
          height={360}
          className="h-full w-full object-cover transition-transform group-hover:scale-105"
        />
      </div>
      <div className="flex flex-1 flex-col gap-2 p-4">
        <div className="flex flex-wrap items-center gap-1.5">
          {recipe.isVerified && (
            <span className="inline-flex min-h-6 items-center gap-1 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-2.5 py-0.5 text-xs font-semibold text-emerald-700 dark:text-emerald-300">
              <BadgeCheck className="size-3.5" />
              Verified
            </span>
          )}
          {((recipe.reviewCount ?? 0) > 0 || (recipe.averageRating ?? 0) > 0) && (
            <span className="inline-flex min-h-6 items-center gap-1 rounded-full border border-border bg-muted/60 px-2.5 py-0.5 text-xs font-medium text-foreground">
              <Star className="size-3 fill-amber-400 text-amber-400" />
              {(recipe.averageRating ?? 0).toFixed(1)}
              <span className="text-muted-foreground">({recipe.reviewCount ?? 0})</span>
            </span>
          )}
        </div>
        <h3 className="line-clamp-1 text-base font-semibold text-balance text-foreground group-hover:text-primary">
          {recipe.title}
        </h3>
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
          <span className="capitalize">{recipe.cuisine}</span>
          <span aria-hidden="true">&middot;</span>
          <span className="capitalize">{recipe.meal}</span>
          <span aria-hidden="true">&middot;</span>
          <span className="inline-flex items-center gap-1">
            <Clock className="size-3" />
            {recipe.time} min
          </span>
          <span aria-hidden="true">&middot;</span>
          <span>{formatDifficultyLabel(recipe.difficulty_level)}</span>
        </div>
        <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs font-medium text-foreground">
          <span className="inline-flex items-center gap-1 text-amber-600 dark:text-amber-400">
            <Flame className="size-3.5" />
            {Math.round(recipe.nutrition.calories)} kcal
          </span>
          <span className="text-muted-foreground">
            Protein {Math.round(recipe.nutrition.protein)}g · Carbs{" "}
            {Math.round(recipe.nutrition.carbs)}g · Fats {Math.round(recipe.nutrition.fats)}g
          </span>
        </p>
        {recipe.dietary_tags.length > 0 && (
          <div className="mt-auto flex flex-wrap gap-1 pt-1">
            {recipe.dietary_tags.slice(0, 4).map((tag) => (
              <span
                key={tag}
                className="rounded-full border border-border bg-muted/60 px-2 py-0.5 text-xs font-medium text-muted-foreground"
              >
                {tag.replace(/-/g, " ")}
              </span>
            ))}
            {recipe.dietary_tags.length > 4 && (
              <span className="rounded-full border border-border bg-muted/60 px-2 py-0.5 text-xs text-muted-foreground">
                +{recipe.dietary_tags.length - 4}
              </span>
            )}
          </div>
        )}
      </div>
    </Link>
  )
}

function NumberBoundField({
  label,
  minValue,
  maxValue,
  onMinChange,
  onMaxChange,
}: {
  label: string
  minValue: string
  maxValue: string
  onMinChange: (value: string) => void
  onMaxChange: (value: string) => void
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <span className="text-xs font-medium text-foreground">{label}</span>
      <div className="flex items-center gap-1.5">
        <Input
          type="number"
          inputMode="decimal"
          min={0}
          value={minValue}
          placeholder="min"
          aria-label={`${label} minimum`}
          onChange={(event) => onMinChange(event.target.value)}
        />
        <span className="text-xs text-muted-foreground">&ndash;</span>
        <Input
          type="number"
          inputMode="decimal"
          min={0}
          value={maxValue}
          placeholder="max"
          aria-label={`${label} maximum`}
          onChange={(event) => onMaxChange(event.target.value)}
        />
      </div>
    </div>
  )
}

export function RecipeCookbookClient({ userEmail }: RecipeCookbookClientProps) {
  const router = useRouter()
  const [filters, setFilters] = useState<RecipeFilterFormState>(DEFAULT_FILTERS)
  const [showMicronutrientFilters, setShowMicronutrientFilters] = useState(false)
  const [page, setPage] = useState(1)
  const [recipes, setRecipes] = useState<QualityRecipe[]>([])
  const [total, setTotal] = useState(0)
  const [pageSize, setPageSize] = useState(PAGE_SIZE)
  const [semanticUsed, setSemanticUsed] = useState(false)
  const [appliedProfileExclusions, setAppliedProfileExclusions] = useState<string[]>([])
  const [isLoading, setIsLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)

  const applyRecipesPayload = useCallback((rawPayload: unknown) => {
    const parsed = qualityRecipeSearchResponseSchema.safeParse(rawPayload)
    if (!parsed.success) {
      setLoadError("Received an unexpected recipe list from the server.")
      return
    }
    setRecipes(parsed.data.items)
    setTotal(parsed.data.total)
    setPage(parsed.data.page)
    setPageSize(parsed.data.pageSize)
    setSemanticUsed(parsed.data.semanticUsed)
    setAppliedProfileExclusions(parsed.data.appliedProfileExclusions ?? [])
    setLoadError(null)
  }, [])

  const fetchRecipes = useCallback(
    async (pageToLoad: number, filtersToUse: RecipeFilterFormState) => {
      const candidate = buildFilterCandidate(filtersToUse)
      const validated = recipeFilterSchema.safeParse(candidate)
      if (!validated.success) {
        setLoadError(
          validated.error.issues[0]?.message ?? "Please correct the filter ranges before searching."
        )
        return
      }

      const micronutrientCandidate: MicronutrientFilter = {
        minFiber: parseOptionalNumber(filtersToUse.minFiber),
        minIron: parseOptionalNumber(filtersToUse.minIron),
        minVitaminD: parseOptionalNumber(filtersToUse.minVitaminD),
        minCalcium: parseOptionalNumber(filtersToUse.minCalcium),
      }
      const validatedMicronutrients = micronutrientFilterSchema.safeParse(micronutrientCandidate)
      if (!validatedMicronutrients.success) {
        setLoadError(
          validatedMicronutrients.error.issues[0]?.message ??
            "Please correct the micronutrient filters before searching."
        )
        return
      }

      setIsLoading(true)
      setLoadError(null)
      try {
        const params = {
          ...buildRecipeQueryParams(validated.data, pageToLoad, PAGE_SIZE),
          ...buildMicronutrientQueryParams(validatedMicronutrients.data),
        }
        const response = await axios.get<unknown>("/api/nutrition/recipes", {
          params,
          withCredentials: true,
        })
        applyRecipesPayload(response.data)
      } catch (error: unknown) {
        if (axios.isAxiosError(error) && error.response?.status === 401) {
          router.replace("/")
          router.refresh()
          return
        }
        setLoadError(extractApiErrorMessage(error, "Unable to load recipes right now."))
      } finally {
        setIsLoading(false)
      }
    },
    [applyRecipesPayload, router]
  )

  useEffect(() => {
    let cancelled = false
    const initialFilter = buildFilterCandidate(DEFAULT_FILTERS)
    const params = buildRecipeQueryParams(initialFilter, 1, PAGE_SIZE)

    axios
      .get<unknown>("/api/nutrition/recipes", { params, withCredentials: true })
      .then((response) => {
        if (!cancelled) applyRecipesPayload(response.data)
      })
      .catch((error: unknown) => {
        if (cancelled) return
        if (axios.isAxiosError(error) && error.response?.status === 401) {
          router.replace("/")
          router.refresh()
          return
        }
        setLoadError(extractApiErrorMessage(error, "Unable to load recipes right now."))
      })
      .finally(() => {
        if (!cancelled) setIsLoading(false)
      })

    return () => {
      cancelled = true
    }
  }, [applyRecipesPayload, router])

  const totalPages = useMemo(() => Math.max(1, Math.ceil(total / pageSize)), [total, pageSize])

  function handleSearch(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    void fetchRecipes(1, filters)
  }

  function handleClearFilters() {
    setFilters(DEFAULT_FILTERS)
    void fetchRecipes(1, DEFAULT_FILTERS)
  }

  function handleApplyProfileRestrictionsChange(checked: boolean) {
    const nextFilters = { ...filters, applyProfileRestrictions: checked }
    setFilters(nextFilters)
    void fetchRecipes(1, nextFilters)
  }

  function toggleDietaryTag(slug: NutritionDietaryPreference) {
    setFilters((previous) => ({
      ...previous,
      dietaryTags: previous.dietaryTags.includes(slug)
        ? previous.dietaryTags.filter((item) => item !== slug)
        : [...previous.dietaryTags, slug],
    }))
  }

  function toggleAllergen(slug: NutritionAllergy) {
    setFilters((previous) => ({
      ...previous,
      excludeAllergens: previous.excludeAllergens.includes(slug)
        ? previous.excludeAllergens.filter((item) => item !== slug)
        : [...previous.excludeAllergens, slug],
    }))
  }

  const hasActiveFilters =
    filters.q.trim() !== "" ||
    filters.meal !== "all" ||
    filters.cuisine.trim() !== "" ||
    filters.ingredient.trim() !== "" ||
    filters.dietaryTags.length > 0 ||
    filters.excludeAllergens.length > 0 ||
    filters.minCalories.trim() !== "" ||
    filters.maxCalories.trim() !== "" ||
    filters.minProtein.trim() !== "" ||
    filters.maxProtein.trim() !== "" ||
    filters.minCarbs.trim() !== "" ||
    filters.maxCarbs.trim() !== "" ||
    filters.minFats.trim() !== "" ||
    filters.maxFats.trim() !== "" ||
    filters.maxTime.trim() !== "" ||
    filters.minFiber.trim() !== "" ||
    filters.minIron.trim() !== "" ||
    filters.minVitaminD.trim() !== "" ||
    filters.minCalcium.trim() !== ""

  return (
    <AuthenticatedAppShell
      pageTitle="Smart Cookbook"
      pageSubtitle="Discover, filter, and create recipes tailored to your goals and preferences."
      userEmail={userEmail}
      headerActions={<RecipeGeneratorModal onSaved={() => void fetchRecipes(1, filters)} />}
    >
      {/* Search & filters */}
        <form
          className="flex flex-col gap-4 rounded-2xl border border-border/80 bg-card p-4 shadow-sm"
          onSubmit={handleSearch}
          noValidate
        >
          <div className="flex flex-col gap-3 sm:flex-row sm:items-center">
            <div className="relative min-w-0 flex-1">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
              <Input
                value={filters.q}
                placeholder="Search by name, ingredient, or cuisine..."
                className="pl-8"
                onChange={(event) => setFilters((previous) => ({ ...previous, q: event.target.value }))}
              />
            </div>
            <div className="flex shrink-0 items-center gap-2">
              <Button type="submit">
                <Search className="size-4" />
                Search
              </Button>
              <Button type="button" variant="outline" onClick={handleClearFilters}>
                <X className="size-4" />
                Clear
              </Button>
            </div>
          </div>

          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
              Meal
              <select
                className={SELECT_FIELD_CLASS}
                value={filters.meal}
                onChange={(event) =>
                  setFilters((previous) => ({ ...previous, meal: event.target.value }))
                }
              >
                <option value="all">All meals</option>
                <option value="breakfast">Breakfast</option>
                <option value="lunch">Lunch</option>
                <option value="dinner">Dinner</option>
                <option value="snack">Snack</option>
              </select>
            </label>
            <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
              Cuisine
              <Input
                value={filters.cuisine}
                maxLength={64}
                placeholder="e.g., Mediterranean"
                onChange={(event) =>
                  setFilters((previous) => ({ ...previous, cuisine: event.target.value }))
                }
              />
            </label>
            <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
              Ingredient
              <Input
                value={filters.ingredient}
                maxLength={64}
                placeholder="e.g., chicken"
                onChange={(event) =>
                  setFilters((previous) => ({ ...previous, ingredient: event.target.value }))
                }
              />
            </label>
            <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
              Total time (prep + cook, min)
              <Input
                type="number"
                inputMode="numeric"
                min={0}
                value={filters.maxTime}
                placeholder="e.g., 45"
                onChange={(event) =>
                  setFilters((previous) => ({ ...previous, maxTime: event.target.value }))
                }
              />
            </label>
          </div>

          {/* Dietary tags */}
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between">
              <span className="text-sm font-semibold text-foreground">
                Dietary tags
              </span>
              {filters.dietaryTags.length > 0 && (
                <button
                  type="button"
                  onClick={() => setFilters((previous) => ({ ...previous, dietaryTags: [] }))}
                  className="text-sm text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
                >
                  Clear
                </button>
              )}
            </div>
            <div className="flex flex-wrap gap-1.5">
              {NUTRITION_DIETARY_PREFERENCE_OPTIONS.map((slug) => {
                const isSelected = filters.dietaryTags.includes(slug)
                return (
                  <button
                    key={slug}
                    type="button"
                    onClick={() => toggleDietaryTag(slug)}
                    className={`rounded-full border px-2.5 py-1 text-xs transition-colors ${
                      isSelected
                        ? "border-primary bg-primary/15 font-medium text-foreground"
                        : "border-border/70 bg-background text-muted-foreground hover:border-border hover:text-foreground"
                    }`}
                  >
                    {isSelected ? `✓ ${NUTRITION_DIETARY_PREFERENCE_LABELS[slug]}` : NUTRITION_DIETARY_PREFERENCE_LABELS[slug]}
                  </button>
                )
              })}
            </div>
          </div>

          {/* Excluded allergens */}
          <div className="flex flex-col gap-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-sm font-semibold text-foreground">
                Exclude allergens
              </span>
              <div className="flex flex-wrap items-center gap-2">
                <label className="flex cursor-pointer items-center gap-2 text-sm text-foreground">
                  <Checkbox
                    checked={filters.applyProfileRestrictions}
                    onCheckedChange={handleApplyProfileRestrictionsChange}
                  />
                  Apply my profile restrictions
                </label>
                {filters.applyProfileRestrictions && appliedProfileExclusions.length > 0 && (
                  <span className="text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                    Hiding recipes with: {appliedProfileExclusions.join(", ")}
                  </span>
                )}
              </div>
            </div>
            <div className="flex flex-wrap gap-1.5">
              {NUTRITION_ALLERGY_OPTIONS.map((slug) => {
                const isSelected = filters.excludeAllergens.includes(slug)
                return (
                  <button
                    key={slug}
                    type="button"
                    onClick={() => toggleAllergen(slug)}
                    className={`rounded-full border px-2.5 py-1 text-xs transition-colors ${
                      isSelected
                        ? "border-amber-500/70 bg-amber-500/10 font-medium text-foreground"
                        : "border-border/70 bg-background text-muted-foreground hover:border-border hover:text-foreground"
                    }`}
                  >
                    {isSelected ? `✓ ${NUTRITION_ALLERGY_LABELS[slug]}` : NUTRITION_ALLERGY_LABELS[slug]}
                  </button>
                )
              })}
            </div>
          </div>

          {/* Numeric bounds */}
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <NumberBoundField
              label="Calories (kcal)"
              minValue={filters.minCalories}
              maxValue={filters.maxCalories}
              onMinChange={(value) => setFilters((previous) => ({ ...previous, minCalories: value }))}
              onMaxChange={(value) => setFilters((previous) => ({ ...previous, maxCalories: value }))}
            />
            <NumberBoundField
              label="Protein (g)"
              minValue={filters.minProtein}
              maxValue={filters.maxProtein}
              onMinChange={(value) => setFilters((previous) => ({ ...previous, minProtein: value }))}
              onMaxChange={(value) => setFilters((previous) => ({ ...previous, maxProtein: value }))}
            />
            <NumberBoundField
              label="Carbs (g)"
              minValue={filters.minCarbs}
              maxValue={filters.maxCarbs}
              onMinChange={(value) => setFilters((previous) => ({ ...previous, minCarbs: value }))}
              onMaxChange={(value) => setFilters((previous) => ({ ...previous, maxCarbs: value }))}
            />
            <NumberBoundField
              label="Fats (g)"
              minValue={filters.minFats}
              maxValue={filters.maxFats}
              onMinChange={(value) => setFilters((previous) => ({ ...previous, minFats: value }))}
              onMaxChange={(value) => setFilters((previous) => ({ ...previous, maxFats: value }))}
            />
          </div>

          {/* Collapsible Q3 micronutrient minimum filters */}
          <div className="border-t border-border/60 pt-3">
            <button
              type="button"
              aria-expanded={showMicronutrientFilters}
              onClick={() => setShowMicronutrientFilters((previous) => !previous)}
              className="inline-flex items-center gap-1.5 text-sm font-semibold text-foreground transition-colors hover:text-primary"
            >
              <SlidersHorizontal className="size-3.5" />
              Micronutrient filters (optional)
              {showMicronutrientFilters ? (
                <ChevronUp className="size-3.5" />
              ) : (
                <ChevronDown className="size-3.5" />
              )}
            </button>

            {showMicronutrientFilters && (
              <div className="mt-3 grid grid-cols-2 gap-3 sm:grid-cols-4">
                <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                  Min fiber (g)
                  <Input
                    type="number"
                    inputMode="decimal"
                    min={0}
                    value={filters.minFiber}
                    placeholder="e.g., 5"
                    onChange={(event) =>
                      setFilters((previous) => ({ ...previous, minFiber: event.target.value }))
                    }
                  />
                </label>
                <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                  Min iron (mg)
                  <Input
                    type="number"
                    inputMode="decimal"
                    min={0}
                    value={filters.minIron}
                    placeholder="e.g., 3"
                    onChange={(event) =>
                      setFilters((previous) => ({ ...previous, minIron: event.target.value }))
                    }
                  />
                </label>
                <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                  Min vitamin D (mcg)
                  <Input
                    type="number"
                    inputMode="decimal"
                    min={0}
                    value={filters.minVitaminD}
                    placeholder="e.g., 2"
                    onChange={(event) =>
                      setFilters((previous) => ({ ...previous, minVitaminD: event.target.value }))
                    }
                  />
                </label>
                <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                  Min calcium (mg)
                  <Input
                    type="number"
                    inputMode="decimal"
                    min={0}
                    value={filters.minCalcium}
                    placeholder="e.g., 100"
                    onChange={(event) =>
                      setFilters((previous) => ({ ...previous, minCalcium: event.target.value }))
                    }
                  />
                </label>
              </div>
            )}
          </div>
        </form>

        {/* Results */}
        {isLoading ? (
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {Array.from({ length: 6 }).map((_, index) => (
              <div
                key={index}
                className="animate-pulse overflow-hidden rounded-2xl border border-border/80 bg-card"
              >
                <div className="aspect-[16/10] w-full bg-muted" />
                <div className="space-y-2 p-4">
                  <div className="h-4 w-3/4 rounded bg-muted" />
                  <div className="h-3 w-1/2 rounded bg-muted" />
                  <div className="h-3 w-2/3 rounded bg-muted" />
                </div>
              </div>
            ))}
          </div>
        ) : loadError ? (
          <div className="flex flex-col items-center justify-center gap-4 rounded-2xl border border-destructive/40 bg-card p-8 text-center shadow-sm">
            <div className="flex items-center gap-2 text-sm text-destructive">
              <AlertCircle className="size-4 shrink-0" />
              <span>{loadError}</span>
            </div>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => void fetchRecipes(1, filters)}
            >
              Try Again
            </Button>
          </div>
        ) : recipes.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-3 rounded-2xl border border-dashed border-border bg-card p-10 text-center shadow-sm">
            <Utensils className="size-8 text-muted-foreground" />
            <p className="text-sm font-medium text-foreground">No recipes found</p>
            <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
              {hasActiveFilters
                ? "Try widening your filters, or generate a custom recipe with AI."
                : "The cookbook is empty. Generate a custom recipe with AI to get started."}
            </p>
          </div>
        ) : (
          <>
            <div className="flex items-center justify-between text-xs text-muted-foreground">
              <span>
                {total} recipe{total === 1 ? "" : "s"}
                {semanticUsed && (
                  <span className="ml-2 inline-flex items-center gap-1 rounded-full bg-primary/10 px-2 py-0.5 font-medium text-primary">
                    <Sparkles className="size-3" />
                    Semantic results
                  </span>
                )}
              </span>
              <span>
                Page {page} of {totalPages}
              </span>
            </div>

            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
              {recipes.map((recipe) => (
                <RecipeCard key={recipe.id} recipe={recipe} />
              ))}
            </div>

            {totalPages > 1 && (
              <div className="flex items-center justify-center gap-3">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={page <= 1}
                  onClick={() => void fetchRecipes(page - 1, filters)}
                >
                  <ArrowLeft className="size-3.5" />
                  Previous
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={page >= totalPages}
                  onClick={() => void fetchRecipes(page + 1, filters)}
                >
                  Next
                  <ArrowRight className="size-3.5" />
                </Button>
              </div>
            )}
          </>
        )}
    </AuthenticatedAppShell>
  )
}
