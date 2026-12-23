// AI Custom Recipe Generator modal (Slice 3B). Posts POST /api/nutrition/recipes/generate and
// renders the primary generated recipe plus variations, a fallback badge, and a link to the
// saved recipe when save=true. All requests use relative /api/nutrition/* URLs.
"use client"

import { useState, type FormEvent } from "react"
import axios from "axios"
import Link from "next/link"
import { useRouter } from "next/navigation"
import {
  AlertCircle,
  BookmarkPlus,
  CheckCircle2,
  Clock,
  Flame,
  Loader2,
  Sparkles,
  Utensils,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Textarea } from "@/components/ui/textarea"
import { showAPIResponseToast } from "@/components/ui/showToast"
import { NUTRITION_DIETARY_PREFERENCE_OPTIONS } from "@/lib/schemas/nutritionPreferencesSchema"
import {
  RECIPE_MEAL_OPTIONS,
  generateRecipeRequestSchema,
  generateRecipeResponseSchema,
  inferRecipeIngredientUnit,
  recipeSchema,
  type GenerateRecipeResponse,
  type GeneratedRecipe,
  type GeneratedRecipeIngredient,
  type RecipeMeal,
} from "@/lib/schemas/nutritionRecipeSchema"

export interface RecipeGeneratorModalProps {
  onSaved?: () => void
}

const SELECT_FIELD_CLASS =
  "h-8 w-full rounded-lg border border-input bg-transparent px-2.5 py-1 text-sm transition-colors outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 md:text-sm dark:bg-input/30"

const CANONICAL_MEAL_VALUES = new Set<string>(RECIPE_MEAL_OPTIONS)
const CANONICAL_DIFFICULTY_LEVELS = new Set<string>(["easy", "medium", "hard"])
const CANONICAL_DIETARY_TAG_VALUES = new Set<string>(NUTRITION_DIETARY_PREFERENCE_OPTIONS)

type CanonicalRecipeUnit = "gram" | "milliliter"

interface CreateCustomRecipeIngredientPayload {
  id?: string
  name: string
  quantity: number
  unit: CanonicalRecipeUnit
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

function normalizeGeneratedIngredientUnit(
  rawUnit: string | undefined,
  ingredientName: string
): CanonicalRecipeUnit {
  const normalizedUnit = rawUnit?.trim().toLowerCase()
  if (normalizedUnit === "milliliter" || normalizedUnit === "ml") {
    return "milliliter"
  }
  if (normalizedUnit === "gram" || normalizedUnit === "g") {
    return "gram"
  }
  return inferRecipeIngredientUnit(ingredientName)
}

// Converts a generated recipe into the POST /api/nutrition/recipes contract with canonical units
// and safe fallbacks for optional fields the create endpoint requires.
function buildCreateCustomRecipeRequestPayload(
  recipe: GeneratedRecipe
): CreateCustomRecipeRequestPayload {
  const ingredients: CreateCustomRecipeIngredientPayload[] = []
  for (const ingredient of recipe.ingredients) {
    const name = ingredient.name.trim()
    if (!name) {
      continue
    }
    const quantity =
      Number.isFinite(ingredient.quantity) && ingredient.quantity > 0 ? ingredient.quantity : 1
    const ingredientPayload: CreateCustomRecipeIngredientPayload = {
      name,
      quantity,
      unit: normalizeGeneratedIngredientUnit(ingredient.unit, name),
    }
    const trimmedId = ingredient.id?.trim()
    if (trimmedId) {
      ingredientPayload.id = trimmedId
    }
    ingredients.push(ingredientPayload)
  }

  const mealCandidate = recipe.meal.trim().toLowerCase()
  const difficultyCandidate = recipe.difficultyLevel.trim().toLowerCase()
  const dietaryTags = Array.from(
    new Set(
      recipe.dietaryTags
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
  const time = rawTime > 0 ? Math.min(600, rawTime) : 15

  return {
    title: recipe.title.trim() || "AI Generated Recipe",
    cuisine: recipe.cuisine.trim() || "Other",
    meal: CANONICAL_MEAL_VALUES.has(mealCandidate) ? mealCandidate : "dinner",
    servings: Math.min(24, Math.max(1, Math.round(recipe.servings || 1))),
    ingredients,
    summary: recipe.summary.trim(),
    time,
    difficulty_level: CANONICAL_DIFFICULTY_LEVELS.has(difficultyCandidate)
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

function formatIngredientQuantity(ingredient: GeneratedRecipeIngredient): string {
  const rounded = Math.round(ingredient.quantity * 10) / 10
  const unit = ingredient.unit?.trim() || inferRecipeIngredientUnit(ingredient.name)
  const suffix = unit === "milliliter" ? "ml" : "g"
  return `${rounded} ${suffix} ${ingredient.name}`
}

function MacroChip({ label, value }: { label: string; value: string }) {
  return (
    <span className="inline-flex items-center gap-1 rounded-full border border-border bg-muted/60 px-2.5 py-0.5 text-xs font-medium text-foreground">
      <span className="text-muted-foreground">{label}:</span>
      <span>{value}</span>
    </span>
  )
}

function GeneratedRecipeCard({
  recipe,
  savedRecipeId,
  isSaving = false,
  onSave,
}: {
  recipe: GeneratedRecipe
  savedRecipeId?: string | null
  isSaving?: boolean
  onSave?: () => void
}) {
  const isSaved = savedRecipeId !== undefined
  return (
    <article className="rounded-xl border border-border bg-background/60 p-4 shadow-sm">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <h4 className="text-sm font-semibold text-balance text-foreground">{recipe.title}</h4>
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
            <span className="capitalize">{recipe.cuisine}</span>
            <span aria-hidden="true">&middot;</span>
            <span className="capitalize">{recipe.meal}</span>
            <span aria-hidden="true">&middot;</span>
            <span>{recipe.time} min</span>
          </div>
        </div>

        {isSaved ? (
          <div className="flex shrink-0 items-center gap-2">
            <span className="inline-flex min-h-6 items-center gap-1 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-2.5 py-0.5 text-xs font-semibold text-emerald-700 dark:text-emerald-300">
              <CheckCircle2 className="size-3.5" />
              Saved
            </span>
            {savedRecipeId && (
              <Link
                href={`/nutrition/recipes/${savedRecipeId}`}
                className="text-xs font-medium text-primary underline-offset-4 hover:underline"
              >
                View
              </Link>
            )}
          </div>
        ) : onSave ? (
          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={onSave}
            disabled={isSaving}
            className="shrink-0"
          >
            {isSaving ? (
              <Loader2 className="size-3.5 animate-spin" />
            ) : (
              <BookmarkPlus className="size-3.5" />
            )}
            {isSaving ? "Saving..." : "Save to Cookbook"}
          </Button>
        ) : null}
      </div>

      {recipe.summary && (
        <p className="mt-2 max-w-[65ch] text-sm leading-relaxed text-muted-foreground text-pretty">
          {recipe.summary}
        </p>
      )}

      <div className="mt-2.5 flex flex-wrap gap-1.5">
        <MacroChip label="Calories" value={`${Math.round(recipe.nutrition.calories)} kcal`} />
        <MacroChip label="Protein" value={`${Math.round(recipe.nutrition.protein)} g`} />
        <MacroChip label="Carbs" value={`${Math.round(recipe.nutrition.carbs)} g`} />
        <MacroChip label="Fats" value={`${Math.round(recipe.nutrition.fats)} g`} />
      </div>

      {recipe.ingredients.length > 0 && (
        <div className="mt-3">
          <p className="text-xs font-semibold tracking-wider text-muted-foreground uppercase">
            Ingredients
          </p>
          <ul className="mt-1 list-inside list-disc space-y-0.5 text-sm text-foreground">
            {recipe.ingredients.map((ingredient, index) => (
              <li key={`${ingredient.name}-${index}`}>{formatIngredientQuantity(ingredient)}</li>
            ))}
          </ul>
        </div>
      )}

      {recipe.preparation.length > 0 && (
        <div className="mt-3">
          <p className="text-xs font-semibold tracking-wider text-muted-foreground uppercase">
            Preparation
          </p>
          <ol className="mt-1 list-inside list-decimal space-y-1 text-sm text-foreground">
            {recipe.preparation.map((step) => (
              <li key={`${step.step}-${step.description}`}>{step.description || step.step}</li>
            ))}
          </ol>
        </div>
      )}
    </article>
  )
}

export function RecipeGeneratorModal({ onSaved }: RecipeGeneratorModalProps) {
  const router = useRouter()
  const [open, setOpen] = useState(false)

  const [meal, setMeal] = useState<RecipeMeal>("dinner")
  const [cuisine, setCuisine] = useState("")
  const [maxTimeMinutes, setMaxTimeMinutes] = useState("")
  const [themePrompt, setThemePrompt] = useState("")
  const [variationCount, setVariationCount] = useState("0")
  const [save, setSave] = useState(false)

  const [isGenerating, setIsGenerating] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)
  const [result, setResult] = useState<GenerateRecipeResponse | null>(null)
  const [savedRecipeIds, setSavedRecipeIds] = useState<Record<string, string | null>>({})
  const [savingRecipeKey, setSavingRecipeKey] = useState<string | null>(null)

  function handleOpenChange(nextOpen: boolean) {
    setOpen(nextOpen)
    if (!nextOpen) {
      setFormError(null)
      setResult(null)
      setSavedRecipeIds({})
      setSavingRecipeKey(null)
    }
  }

  async function handleSaveRecipe(recipeKey: string, recipe: GeneratedRecipe) {
    if (savingRecipeKey !== null) {
      return
    }
    const requestPayload = buildCreateCustomRecipeRequestPayload(recipe)
    if (requestPayload.ingredients.length === 0) {
      showAPIResponseToast({
        type: "error",
        title: "Save Failed",
        message: "This recipe has no ingredients to save.",
      })
      return
    }

    setSavingRecipeKey(recipeKey)
    try {
      const response = await axios.post<unknown>("/api/nutrition/recipes", requestPayload, {
        withCredentials: true,
      })
      const parsedSavedRecipe = recipeSchema.safeParse(response.data)
      const savedRecipeId = parsedSavedRecipe.success ? parsedSavedRecipe.data.id : null
      setSavedRecipeIds((previous) => ({ ...previous, [recipeKey]: savedRecipeId }))
      onSaved?.()
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Save Failed",
        message: extractApiErrorMessage(error, "Unable to save this recipe right now."),
      })
    } finally {
      setSavingRecipeKey(null)
    }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setFormError(null)

    const parsed = generateRecipeRequestSchema.safeParse({
      meal,
      cuisine,
      maxTimeMinutes: maxTimeMinutes.trim() === "" ? 0 : Number(maxTimeMinutes),
      themePrompt,
      variationCount: Number(variationCount),
      save,
    })

    if (!parsed.success) {
      setFormError(parsed.error.issues[0]?.message ?? "Please review your generator inputs.")
      return
    }

    setIsGenerating(true)
    try {
      const response = await axios.post<unknown>("/api/nutrition/recipes/generate", parsed.data, {
        withCredentials: true,
      })
      const parsedResponse = generateRecipeResponseSchema.safeParse(response.data)
      if (!parsedResponse.success) {
        showAPIResponseToast({
          type: "error",
          title: "Invalid Response",
          message: "Could not parse the generated recipe from the server.",
        })
        return
      }

      setResult(parsedResponse.data)
      setSavedRecipeIds(
        parsedResponse.data.savedRecipeId ? { primary: parsedResponse.data.savedRecipeId } : {}
      )
      if (parsedResponse.data.savedRecipeId) {
        onSaved?.()
      }
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Generation Failed",
        message: extractApiErrorMessage(error, "Unable to generate a recipe right now."),
      })
    } finally {
      setIsGenerating(false)
    }
  }

  return (
    <>
      <Button type="button" onClick={() => setOpen(true)}>
        <Sparkles className="size-4 text-primary-foreground/80" />
        Generate with AI
      </Button>

      <Dialog open={open} onOpenChange={handleOpenChange}>
        <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Sparkles className="size-4 text-primary" />
              AI Custom Recipe Generator
            </DialogTitle>
            <DialogDescription>
              Tell us what you&apos;re in the mood for and we&apos;ll create a recipe tailored to
              your saved diet and allergy settings.
            </DialogDescription>
          </DialogHeader>

          <form className="flex flex-col gap-4" onSubmit={handleSubmit} noValidate>
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                Meal
                <select
                  className={SELECT_FIELD_CLASS}
                  value={meal}
                  onChange={(event) => setMeal(event.target.value as RecipeMeal)}
                >
                  {RECIPE_MEAL_OPTIONS.map((option) => (
                    <option key={option} value={option} className="capitalize">
                      {option}
                    </option>
                  ))}
                </select>
              </label>

              <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                Cuisine (optional)
                <Input
                  value={cuisine}
                  maxLength={64}
                  placeholder="e.g., Mediterranean, Nordic, Japanese"
                  onChange={(event) => setCuisine(event.target.value)}
                />
              </label>

              <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                Total time (prep + cook, min)
                <Input
                  type="number"
                  inputMode="numeric"
                  min={0}
                  max={240}
                  step={5}
                  value={maxTimeMinutes}
                  placeholder="e.g., 30"
                  onChange={(event) => setMaxTimeMinutes(event.target.value)}
                />
              </label>

              <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                Extra recipe ideas
                <select
                  className={SELECT_FIELD_CLASS}
                  value={variationCount}
                  onChange={(event) => setVariationCount(event.target.value)}
                >
                  <option value="0">None &mdash; just 1 recipe</option>
                  <option value="1">1 extra idea</option>
                  <option value="2">2 extra ideas</option>
                  <option value="3">3 extra ideas</option>
                </select>
              </label>
            </div>

            <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
              What are you craving? (optional)
              <Textarea
                value={themePrompt}
                maxLength={500}
                placeholder="e.g., creamy high-protein pasta, quick spicy stir-fry, cozy soup"
                onChange={(event) => setThemePrompt(event.target.value)}
              />
            </label>

            <label className="flex cursor-pointer items-center gap-2.5 text-sm text-foreground">
              <Checkbox checked={save} onCheckedChange={(checked) => setSave(checked)} />
              Save the generated recipe to my cookbook
            </label>

            {formError && (
              <div className="flex items-center gap-2 rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
                <AlertCircle className="size-4 shrink-0" />
                <span>{formError}</span>
              </div>
            )}

            <div className="flex justify-end">
              <Button type="submit" disabled={isGenerating}>
                {isGenerating ? (
                  <Loader2 className="size-4 animate-spin" />
                ) : (
                  <Utensils className="size-4" />
                )}
                {isGenerating ? "Generating..." : "Generate Recipe"}
              </Button>
            </div>
          </form>

          {result && (
            <div className="flex flex-col gap-3 border-t border-border pt-4">
              {result.fallbackUsed && (
                <div className="flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-sm text-amber-800 dark:text-amber-200">
                  <AlertCircle className="mt-0.5 size-4 shrink-0" />
                  <span>
                    Deterministic fallback used
                    {result.fallbackReason ? ` — ${result.fallbackReason}` : "."}
                  </span>
                </div>
              )}

              {result.savedRecipeId && (
                <div className="flex items-center gap-2 text-sm text-emerald-700 dark:text-emerald-300">
                  <CheckCircle2 className="size-4 shrink-0" />
                  <span>
                    Recipe saved.{" "}
                    <Link
                      href={`/nutrition/recipes/${result.savedRecipeId}`}
                      className="font-medium underline underline-offset-4 hover:text-foreground"
                    >
                      View saved recipe
                    </Link>
                  </span>
                </div>
              )}

              <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                <Clock className="size-3.5" />
                <span>Model: {result.modelUsed || "deterministic"}</span>
                <span aria-hidden="true">&middot;</span>
                {result.guardrailReplacements === 0 ? (
                  <CheckCircle2 className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                ) : (
                  <Flame className="size-3.5" />
                )}
                <span>
                  {result.guardrailReplacements === 0
                    ? "Allergy & diet checks passed"
                    : `${result.guardrailReplacements} ingredient(s) adjusted for your allergies`}
                </span>
              </div>

              <GeneratedRecipeCard
                recipe={result.recipe}
                savedRecipeId={savedRecipeIds.primary}
                isSaving={savingRecipeKey === "primary"}
                onSave={() => void handleSaveRecipe("primary", result.recipe)}
              />
              {result.variations.map((variation, index) => {
                const variationKey = `variation-${index}`
                return (
                  <GeneratedRecipeCard
                    key={`${variation.title}-${index}`}
                    recipe={variation}
                    savedRecipeId={savedRecipeIds[variationKey]}
                    isSaving={savingRecipeKey === variationKey}
                    onSave={() => void handleSaveRecipe(variationKey, variation)}
                  />
                )
              })}
            </div>
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}
