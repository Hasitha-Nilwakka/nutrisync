// Manual custom meal modal (Slice 4B). Adds a hand-entered meal to a meal plan via
// POST /api/nutrition/meal-plans/{planId}/entries with day, meal type, ISO 8601 time,
// servings, and dynamic canonical (gram/milliliter) ingredient rows. Ingredient name inputs
// surface debounced, cancellable catalog suggestions from GET /api/nutrition/ingredients.
"use client"

import { useEffect, useId, useState, type FormEvent } from "react"
import axios from "axios"
import { useRouter } from "next/navigation"
import { AlertCircle, CalendarDays, Loader2, Plus, Trash2, Utensils } from "lucide-react"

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
  RECIPE_INGREDIENT_UNITS,
  RECIPE_MEAL_OPTIONS,
} from "@/lib/schemas/nutritionRecipeSchema"
import {
  addManualMealSchema,
  defaultScheduledTimeForMealType,
  mealPlanDetailSchema,
  type MealPlanDetail,
  type MealType,
} from "@/lib/schemas/nutritionMealPlanSchema"

export interface ManualMealModalProps {
  planId: string
  days: string[]
  open: boolean
  onOpenChange: (open: boolean) => void
  onAdded: (detail: MealPlanDetail) => void
}

const SELECT_FIELD_CLASS =
  "h-8 w-full rounded-lg border border-input bg-transparent px-2.5 py-1 text-sm transition-colors outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 md:text-sm dark:bg-input/30"

interface IngredientRow {
  name: string
  quantity: string
  unit: "gram" | "milliliter"
}

interface IngredientFieldErrors {
  name?: string
  quantity?: string
}

const EMPTY_INGREDIENT: IngredientRow = { name: "", quantity: "", unit: "gram" }

function todayIsoDate(): string {
  const now = new Date()
  const year = now.getFullYear()
  const month = String(now.getMonth() + 1).padStart(2, "0")
  const day = String(now.getDate()).padStart(2, "0")
  return `${year}-${month}-${day}`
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

function buildScheduledTime(dayDate: string, hhmm: string): string {
  const normalizedHHMM = /^([01]\d|2[0-3]):([0-5]\d)$/.test(hhmm.trim()) ? hhmm.trim() : "08:00"
  return new Date(`${dayDate}T${normalizedHHMM}:00`).toISOString()
}

// A single catalog ingredient suggestion surfaced while typing an ingredient name.
interface IngredientSuggestion {
  label: string
  category: string
  unit: "gram" | "milliliter" | null
}

// Maps a catalog ingredient unit onto a canonical recipe unit, returning null for unknown values.
function parseCanonicalSuggestionUnit(rawUnit: unknown): "gram" | "milliliter" | null {
  if (typeof rawUnit !== "string") {
    return null
  }
  const normalizedUnit = rawUnit.trim().toLowerCase()
  if (normalizedUnit === "gram" || normalizedUnit === "milliliter") {
    return normalizedUnit
  }
  return null
}

// Returns the suggestion whose label matches the typed ingredient name case-insensitively.
function findMatchingIngredientSuggestion(
  suggestions: IngredientSuggestion[],
  value: string
): IngredientSuggestion | null {
  const normalizedValue = value.trim().toLowerCase()
  if (normalizedValue.length === 0) {
    return null
  }
  return (
    suggestions.find((suggestion) => suggestion.label.toLowerCase() === normalizedValue) ?? null
  )
}

// Defensively parses the GET /api/nutrition/ingredients response ({items:[{id,label,unit,...}]}),
// keeping only entries with a non-empty string `label`, deduping case-insensitively, and capping at 8.
function parseIngredientSuggestions(raw: unknown): IngredientSuggestion[] {
  if (typeof raw !== "object" || raw === null) {
    return []
  }
  const record = raw as Record<string, unknown>
  if (!Array.isArray(record.items)) {
    return []
  }
  const seenLabels = new Set<string>()
  const suggestions: IngredientSuggestion[] = []
  for (const item of record.items) {
    if (suggestions.length >= 8) {
      break
    }
    if (typeof item !== "object" || item === null) {
      continue
    }
    const itemRecord = item as Record<string, unknown>
    const label = typeof itemRecord.label === "string" ? itemRecord.label.trim() : ""
    if (label.length === 0) {
      continue
    }
    const key = label.toLowerCase()
    if (seenLabels.has(key)) {
      continue
    }
    seenLabels.add(key)
    suggestions.push({
      label,
      category: typeof itemRecord.category === "string" ? itemRecord.category : "",
      unit: parseCanonicalSuggestionUnit(itemRecord.unit),
    })
  }
  return suggestions
}

interface IngredientNameInputProps {
  value: string
  onChange: (value: string) => void
  onSuggestionMatched: (unit: "gram" | "milliliter") => void
  index: number
  invalid?: boolean
  errorId?: string
}

// Ingredient name input with debounced, cancellable catalog suggestions rendered via a native
// <datalist> (unique per row via useId). Users can still type fully custom names.
function IngredientNameInput({
  value,
  onChange,
  onSuggestionMatched,
  index,
  invalid,
  errorId,
}: IngredientNameInputProps) {
  const listId = useId()
  const [suggestions, setSuggestions] = useState<IngredientSuggestion[]>([])

  useEffect(() => {
    const query = value.trim()
    const controller = new AbortController()
    const timer = setTimeout(() => {
      if (query.length < 2) {
        setSuggestions([])
        return
      }
      axios
        .get<unknown>("/api/nutrition/ingredients", {
          params: { q: query, limit: 8 },
          signal: controller.signal,
          withCredentials: true,
        })
        .then((response) => {
          setSuggestions(parseIngredientSuggestions(response.data))
        })
        .catch(() => {
          // Swallow search errors silently; suggestions are best-effort only.
        })
    }, 250)

    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [value])

  return (
    <>
      <Input
        value={value}
        maxLength={64}
        placeholder="Ingredient name"
        list={listId}
        aria-label={`Ingredient ${index + 1} name`}
        aria-invalid={invalid || undefined}
        aria-describedby={errorId}
        onChange={(event) => {
          const nextValue = event.target.value
          onChange(nextValue)
          const matchedSuggestion = findMatchingIngredientSuggestion(suggestions, nextValue)
          if (matchedSuggestion?.unit) {
            onSuggestionMatched(matchedSuggestion.unit)
          }
        }}
      />
      <datalist id={listId}>
        {suggestions.map((suggestion) => (
          <option key={suggestion.label} value={suggestion.label}>
            {suggestion.category}
          </option>
        ))}
      </datalist>
    </>
  )
}

// Returns an inline error for the servings field, or null when the value is valid.
function validateServings(raw: string): string | null {
  if (raw.trim().length === 0) {
    return "Enter a number of servings."
  }
  const value = Number(raw)
  if (!Number.isFinite(value)) {
    return "Enter a number of servings."
  }
  if (value < 0.5 || value > 24) {
    return "Servings must be between 0.5 and 24."
  }
  return null
}

// Returns an inline error for an ingredient quantity field, or null when the value is valid.
function validateIngredientQuantity(raw: string): string | null {
  if (raw.trim().length === 0) {
    return "Enter a quantity."
  }
  const value = Number(raw)
  if (!Number.isFinite(value)) {
    return "Enter a quantity."
  }
  if (value <= 0) {
    return "Quantity must be greater than 0."
  }
  return null
}

export function ManualMealModal({
  planId,
  days,
  open,
  onOpenChange,
  onAdded,
}: ManualMealModalProps) {
  const router = useRouter()

  const [dayDate, setDayDate] = useState<string>(() => days[0] ?? todayIsoDate())
  const [mealType, setMealType] = useState<MealType>("dinner")
  const [time, setTime] = useState("19:00")
  const [title, setTitle] = useState("")
  const [servings, setServings] = useState("1")
  const [ingredients, setIngredients] = useState<IngredientRow[]>([EMPTY_INGREDIENT])
  const [isSaving, setIsSaving] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)
  const [servingsError, setServingsError] = useState<string | null>(null)
  const [titleError, setTitleError] = useState<string | null>(null)
  const [ingredientErrors, setIngredientErrors] = useState<Record<number, IngredientFieldErrors>>(
    {}
  )
  const fieldIdPrefix = useId()

  function clearIngredientFieldError(index: number, field: keyof IngredientFieldErrors) {
    setIngredientErrors((previous) => {
      const existing = previous[index]
      if (!existing || existing[field] === undefined) {
        return previous
      }
      const next = { ...existing }
      delete next[field]
      if (next.name === undefined && next.quantity === undefined) {
        const copy = { ...previous }
        delete copy[index]
        return copy
      }
      return { ...previous, [index]: next }
    })
  }

  function updateIngredient(index: number, patch: Partial<IngredientRow>) {
    setIngredients((previous) =>
      previous.map((row, rowIndex) => (rowIndex === index ? { ...row, ...patch } : row))
    )
  }

  function addIngredientRow() {
    setIngredients((previous) => [...previous, { ...EMPTY_INGREDIENT }])
  }

  function removeIngredientRow(index: number) {
    setIngredients((previous) => previous.filter((_, rowIndex) => rowIndex !== index))
    // Reindex field errors so they stay attached to the correct remaining rows.
    setIngredientErrors((previous) => {
      const next: Record<number, IngredientFieldErrors> = {}
      for (const [keyString, errors] of Object.entries(previous)) {
        const key = Number(keyString)
        if (key === index) {
          continue
        }
        next[key > index ? key - 1 : key] = errors
      }
      return next
    })
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setFormError(null)

    // Field-level inline validation keeps NaN out of the Zod payload and gives per-field messages.
    const nextServingsError = validateServings(servings)
    const nextTitleError = title.trim().length === 0 ? "Enter a meal title." : null
    const nextIngredientErrors: Record<number, IngredientFieldErrors> = {}
    for (let index = 0; index < ingredients.length; index += 1) {
      const row = ingredients[index]
      const nameError = row.name.trim().length === 0 ? "Enter an ingredient name." : null
      const quantityError = validateIngredientQuantity(row.quantity)
      if (nameError || quantityError) {
        nextIngredientErrors[index] = {
          name: nameError ?? undefined,
          quantity: quantityError ?? undefined,
        }
      }
    }

    setServingsError(nextServingsError)
    setTitleError(nextTitleError)
    setIngredientErrors(nextIngredientErrors)

    const hasFieldErrors =
      nextServingsError !== null ||
      nextTitleError !== null ||
      Object.keys(nextIngredientErrors).length > 0
    if (hasFieldErrors) {
      setFormError("Please fix the highlighted fields before adding the meal.")
      return
    }

    const scheduledTime = buildScheduledTime(dayDate, time)
    const candidate = {
      dayDate,
      mealType,
      scheduledTime,
      title,
      servings: Number(servings),
      ingredients: ingredients.map((row) => ({
        name: row.name,
        quantity: Number(row.quantity),
        unit: row.unit,
      })),
    }

    const validated = addManualMealSchema.safeParse(candidate)
    if (!validated.success) {
      setFormError(validated.error.issues[0]?.message ?? "Please review the manual meal inputs.")
      return
    }

    setIsSaving(true)
    try {
      const response = await axios.post<unknown>(
        `/api/nutrition/meal-plans/${planId}/entries`,
        validated.data,
        { withCredentials: true }
      )
      const parsed = mealPlanDetailSchema.safeParse(response.data)
      if (!parsed.success) {
        showAPIResponseToast({
          type: "error",
          title: "Invalid Response",
          message: "Could not parse the updated meal plan from the server.",
        })
        return
      }
      onAdded(parsed.data)
      onOpenChange(false)
      showAPIResponseToast({
        type: "success",
        title: "Manual Meal Added",
        message: `Added "${validated.data.title}" to ${validated.data.dayDate}.`,
      })
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Could Not Add Meal",
        message: extractApiErrorMessage(error, "Unable to add the manual meal right now."),
      })
    } finally {
      setIsSaving(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Utensils className="size-4 text-primary" />
            Add Manual Meal
          </DialogTitle>
          <DialogDescription className="text-sm leading-relaxed text-foreground/90 text-pretty">
            Add a hand-entered meal to this plan. Ingredients use canonical gram/milliliter units.
          </DialogDescription>
        </DialogHeader>

        <form className="flex flex-col gap-4" onSubmit={handleSubmit} noValidate>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
              Day
              <select
                className={SELECT_FIELD_CLASS}
                value={dayDate}
                onChange={(event) => setDayDate(event.target.value)}
              >
                {days.map((day) => (
                  <option key={day} value={day}>
                    {day}
                  </option>
                ))}
              </select>
            </label>

            <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
              Meal type
              <select
                className={SELECT_FIELD_CLASS}
                value={mealType}
                onChange={(event) => {
                  const next = event.target.value as MealType
                  setMealType(next)
                  const iso = defaultScheduledTimeForMealType(next, dayDate || todayIsoDate())
                  const match = /T(\d{2}:\d{2})/.exec(iso)
                  if (match) {
                    setTime(match[1])
                  }
                }}
              >
                {RECIPE_MEAL_OPTIONS.map((option) => (
                  <option key={option} value={option} className="capitalize">
                    {option}
                  </option>
                ))}
              </select>
            </label>

            <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
              Time (HH:MM)
              <Input
                type="time"
                value={time}
                onChange={(event) => setTime(event.target.value)}
              />
            </label>

            <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
              Servings (0.5&ndash;24)
              <Input
                type="number"
                inputMode="decimal"
                min={0.5}
                max={24}
                step={0.5}
                value={servings}
                placeholder="e.g., 1"
                aria-invalid={servingsError ? true : undefined}
                aria-describedby={servingsError ? `${fieldIdPrefix}-servings-error` : undefined}
                onChange={(event) => {
                  setServings(event.target.value)
                  setServingsError(null)
                }}
              />
              {servingsError && (
                <p id={`${fieldIdPrefix}-servings-error`} className="text-xs text-destructive">
                  {servingsError}
                </p>
              )}
            </label>
          </div>

          <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
            Meal title
            <Input
              value={title}
              maxLength={100}
              placeholder="e.g., Greek yogurt with berries"
              aria-invalid={titleError ? true : undefined}
              aria-describedby={titleError ? `${fieldIdPrefix}-title-error` : undefined}
              onChange={(event) => {
                setTitle(event.target.value)
                setTitleError(null)
              }}
            />
            {titleError && (
              <p id={`${fieldIdPrefix}-title-error`} className="text-xs text-destructive">
                {titleError}
              </p>
            )}
          </label>

          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between">
              <span className="text-sm font-medium text-foreground">Ingredients</span>
              <Button type="button" variant="outline" size="sm" onClick={addIngredientRow}>
                <Plus className="size-3.5" />
                Add ingredient
              </Button>
            </div>

            {ingredients.map((row, index) => {
              const rowErrors = ingredientErrors[index]
              const nameError = rowErrors?.name
              const quantityError = rowErrors?.quantity
              const nameErrorId = `${fieldIdPrefix}-ingredient-${index}-name-error`
              const quantityErrorId = `${fieldIdPrefix}-ingredient-${index}-quantity-error`
              return (
                <div
                  key={index}
                  className="grid grid-cols-[1fr_5.5rem_6.5rem_2rem] items-start gap-2"
                >
                  <div className="flex flex-col gap-1">
                    <IngredientNameInput
                      value={row.name}
                      index={index}
                      invalid={Boolean(nameError)}
                      errorId={nameError ? nameErrorId : undefined}
                      onChange={(value) => {
                        updateIngredient(index, { name: value })
                        clearIngredientFieldError(index, "name")
                      }}
                      onSuggestionMatched={(unit) => updateIngredient(index, { unit })}
                    />
                    {nameError && (
                      <p id={nameErrorId} className="text-xs text-destructive">
                        {nameError}
                      </p>
                    )}
                  </div>
                  <div className="flex flex-col gap-1">
                    <Input
                      type="number"
                      inputMode="decimal"
                      min={0}
                      step="any"
                      value={row.quantity}
                      placeholder="Qty"
                      aria-label={`Ingredient ${index + 1} quantity`}
                      aria-invalid={quantityError ? true : undefined}
                      aria-describedby={quantityError ? quantityErrorId : undefined}
                      onChange={(event) => {
                        updateIngredient(index, { quantity: event.target.value })
                        clearIngredientFieldError(index, "quantity")
                      }}
                    />
                    {quantityError && (
                      <p id={quantityErrorId} className="text-xs text-destructive">
                        {quantityError}
                      </p>
                    )}
                  </div>
                  <select
                    className={SELECT_FIELD_CLASS}
                    value={row.unit}
                    aria-label={`Ingredient ${index + 1} unit`}
                    onChange={(event) =>
                      updateIngredient(index, { unit: event.target.value as "gram" | "milliliter" })
                    }
                  >
                    {RECIPE_INGREDIENT_UNITS.map((unit) => (
                      <option key={unit} value={unit}>
                        {unit}
                      </option>
                    ))}
                  </select>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={`Remove ingredient ${index + 1}`}
                    disabled={ingredients.length <= 1}
                    onClick={() => removeIngredientRow(index)}
                  >
                    <Trash2 className="size-3.5" />
                  </Button>
                </div>
              )
            })}
          </div>

          {formError && (
            <div className="flex items-center gap-2 rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive">
              <AlertCircle className="size-4 shrink-0" />
              <span>{formError}</span>
            </div>
          )}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={isSaving}>
              {isSaving ? (
                <Loader2 className="size-4 animate-spin" />
              ) : (
                <CalendarDays className="size-4" />
              )}
              {isSaving ? "Adding..." : "Add Meal"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
