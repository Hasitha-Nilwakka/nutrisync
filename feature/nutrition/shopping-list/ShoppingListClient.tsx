// Shopping List client (Slice 4B). Loads saved shopping lists from GET /api/nutrition/shopping-lists,
// auto-selects the ?id= query param or the latest list, and groups active items by the 8 canonical
// categories with checkbox, quantity-edit, removal, and friendly-unit controls. All edits go through
// PATCH /api/nutrition/shopping-lists/{id}.
"use client"

import { useCallback, useEffect, useMemo, useState } from "react"
import Link from "next/link"
import { useRouter, useSearchParams } from "next/navigation"
import axios from "axios"
import {
  AlertCircle,
  CalendarDays,
  CheckCircle2,
  ListChecks,
  Loader2,
  RefreshCw,
  Save,
  ShoppingCart,
  Trash2,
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
import { Input } from "@/components/ui/input"
import { showAPIResponseToast } from "@/components/ui/showToast"
import {
  formatFriendlyIngredientQuantity,
  inferRecipeIngredientUnit,
  type RecipeIngredientUnit,
} from "@/lib/schemas/nutritionRecipeSchema"
import {
  SHOPPING_CATEGORY_LABELS,
  SHOPPING_CATEGORY_ORDER,
  shoppingListItemUpdateSchema,
  shoppingListPatchSchema,
  shoppingListSchema,
  type ShoppingCategory,
  type ShoppingList,
  type ShoppingListItem,
  type ShoppingListItemUpdate,
} from "@/lib/schemas/nutritionMealPlanSchema"

export interface ShoppingListClientProps {
  userEmail: string
}

const SELECT_FIELD_CLASS =
  "h-8 w-full rounded-lg border border-input bg-transparent px-2.5 py-1 text-sm transition-colors outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 md:text-sm dark:bg-input/30"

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

function parseLists(raw: unknown): ShoppingList[] {
  if (!Array.isArray(raw)) {
    return []
  }
  return raw
    .map((item) => {
      const parsed = shoppingListSchema.safeParse(item)
      return parsed.success ? parsed.data : null
    })
    .filter((item): item is ShoppingList => item !== null)
}

function resolveUnit(item: ShoppingListItem): RecipeIngredientUnit {
  if (item.unit === "milliliter" || item.unit === "gram") {
    return item.unit
  }
  return inferRecipeIngredientUnit(item.name)
}

function formatQuantity(item: ShoppingListItem, friendlyUnits: boolean): string {
  const raw = item.adjustedQuantity ?? item.quantity
  if (raw == null || !Number.isFinite(raw)) {
    return item.name
  }
  const unit = resolveUnit(item)
  if (friendlyUnits) {
    return `${formatFriendlyIngredientQuantity(raw, unit)} ${item.name}`
  }
  const suffix = unit === "milliliter" ? "ml" : "g"
  return `${Math.round(raw * 10) / 10} ${suffix} ${item.name}`
}

function categoryLabel(category: string): string {
  const slug = category.trim() as ShoppingCategory
  return SHOPPING_CATEGORY_LABELS[slug] ?? (category.trim() || "Other")
}

interface GroupedCategory {
  key: string
  label: string
  items: ShoppingListItem[]
}

export function ShoppingListClient({ userEmail }: ShoppingListClientProps) {
  const router = useRouter()
  const searchParams = useSearchParams()
  const queryId = searchParams.get("id")

  const [lists, setLists] = useState<ShoppingList[]>([])
  const [selectedList, setSelectedList] = useState<ShoppingList | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [friendlyUnits, setFriendlyUnits] = useState(false)
  const [deleteDialogOpen, setDeleteDialogOpen] = useState(false)

  const applySelected = useCallback((list: ShoppingList) => {
    setSelectedList(list)
    setLists((previous) =>
      previous.some((existing) => existing.id === list.id)
        ? previous.map((existing) => (existing.id === list.id ? list : existing))
        : [...previous, list]
    )
  }, [])

  useEffect(() => {
    let cancelled = false

    axios
      .get<unknown>("/api/nutrition/shopping-lists", { withCredentials: true })
      .then((response) => {
        if (cancelled) {
          return
        }
        const parsed = parseLists(response.data)
        setLists(parsed)

        const byQueryId = queryId ? parsed.find((list) => list.id === queryId) : undefined
        if (byQueryId) {
          setSelectedList(byQueryId)
          return null
        }
        if (queryId) {
          // The list may be brand-new and not in the summary list yet — fetch it directly.
          return axios.get<unknown>(`/api/nutrition/shopping-lists/${queryId}`, {
            withCredentials: true,
          })
        }
        setSelectedList(parsed[0] ?? null)
        return null
      })
      .then((detailResponse) => {
        if (cancelled || !detailResponse) {
          return
        }
        const parsed = shoppingListSchema.safeParse(detailResponse.data)
        if (parsed.success) {
          applySelected(parsed.data)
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
        setLoadError(extractApiErrorMessage(error, "Unable to load shopping lists right now."))
      })
      .finally(() => {
        if (!cancelled) {
          setIsLoading(false)
        }
      })

    return () => {
      cancelled = true
    }
  }, [applySelected, queryId, router])

  const activeItems = useMemo(
    () => (selectedList?.items ?? []).filter((item) => !item.isRemoved),
    [selectedList]
  )

  const groupedCategories = useMemo<GroupedCategory[]>(() => {
    const groups: Record<string, ShoppingListItem[]> = {}
    for (const item of activeItems) {
      const key = item.category?.trim() || "pantry-spices"
      if (!groups[key]) {
        groups[key] = []
      }
      groups[key].push(item)
    }
    const canonicalKeys = SHOPPING_CATEGORY_ORDER.filter((key) => (groups[key] ?? []).length > 0)
    const extraKeys = Object.keys(groups)
      .filter((key) => !(SHOPPING_CATEGORY_ORDER as readonly string[]).includes(key))
      .sort()
    return [...canonicalKeys, ...extraKeys].map((key) => ({
      key,
      label: categoryLabel(key),
      items: groups[key],
    }))
  }, [activeItems])

  function handleSelectList(listId: string) {
    const found = lists.find((list) => list.id === listId)
    if (found) {
      setSelectedList(found)
      return
    }
    setIsLoading(true)
    axios
      .get<unknown>(`/api/nutrition/shopping-lists/${listId}`, { withCredentials: true })
      .then((response) => {
        const parsed = shoppingListSchema.safeParse(response.data)
        if (parsed.success) {
          applySelected(parsed.data)
        }
      })
      .catch((error: unknown) => {
        if (axios.isAxiosError(error) && error.response?.status === 401) {
          router.replace("/")
          router.refresh()
          return
        }
        setLoadError(extractApiErrorMessage(error, "Unable to load this shopping list."))
      })
      .finally(() => setIsLoading(false))
  }

  async function patchList(updates: ShoppingListItemUpdate[]) {
    if (!selectedList) {
      return
    }
    const validated = shoppingListPatchSchema.safeParse({ updates })
    if (!validated.success) {
      showAPIResponseToast({
        type: "error",
        title: "Validation Error",
        message: validated.error.issues[0]?.message ?? "Please review the item update.",
      })
      return
    }

    setBusyAction("patch")
    try {
      const response = await axios.patch<unknown>(
        `/api/nutrition/shopping-lists/${selectedList.id}`,
        validated.data,
        { withCredentials: true }
      )
      const parsed = shoppingListSchema.safeParse(response.data)
      if (!parsed.success) {
        showAPIResponseToast({
          type: "error",
          title: "Invalid Response",
          message: "Could not parse the updated shopping list from the server.",
        })
        return
      }
      applySelected(parsed.data)
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Update Failed",
        message: extractApiErrorMessage(error, "Unable to update this shopping list."),
      })
    } finally {
      setBusyAction(null)
    }
  }

  async function handleDeleteList() {
    if (!selectedList) {
      return
    }
    setDeleteDialogOpen(false)
    setBusyAction("delete")
    try {
      await axios.delete(`/api/nutrition/shopping-lists/${selectedList.id}`, {
        withCredentials: true,
      })
      const remaining = lists.filter((list) => list.id !== selectedList.id)
      setLists(remaining)
      setSelectedList(remaining[0] ?? null)
      showAPIResponseToast({ type: "info", title: "Shopping List Deleted", message: "The list was removed." })
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Delete Failed",
        message: extractApiErrorMessage(error, "Unable to delete this shopping list."),
      })
    } finally {
      setBusyAction(null)
    }
  }

  function toggleChecked(item: ShoppingListItem, nextChecked: boolean) {
    void patchList([{ itemId: item.id, isChecked: nextChecked }])
  }

  function removeItem(item: ShoppingListItem) {
    void patchList([{ itemId: item.id, isRemoved: true }])
  }

  function saveQuantity(item: ShoppingListItem, rawValue: string) {
    const quantity = Number(rawValue)
    if (!Number.isFinite(quantity) || quantity <= 0) {
      showAPIResponseToast({
        type: "error",
        title: "Invalid Quantity",
        message: "Enter a quantity greater than 0.",
      })
      return
    }
    const validated = shoppingListItemUpdateSchema.safeParse({
      itemId: item.id,
      adjustedQuantity: quantity,
    })
    if (!validated.success) {
      showAPIResponseToast({
        type: "error",
        title: "Invalid Quantity",
        message: validated.error.issues[0]?.message ?? "Please review the quantity.",
      })
      return
    }
    void patchList([validated.data])
  }

  const isBusy = busyAction !== null
  const checkedCount = activeItems.filter((item) => item.isChecked).length

  return (
    <AuthenticatedAppShell
      pageTitle="Shopping List"
      pageSubtitle="Review, adjust quantities, and check off groceries from your meal plans."
      userEmail={userEmail}
      headerActions={
        selectedList ? (
          <>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => setFriendlyUnits((previous) => !previous)}
            >
              <CheckCircle2 className="size-3.5" aria-hidden="true" />
              <span className="hidden md:inline">
                {friendlyUnits ? "Kitchen Measures (cups / oz)" : "Metric (g / ml)"}
              </span>
            </Button>
            <Button
              type="button"
              variant="destructive"
              size="sm"
              disabled={isBusy}
              onClick={() => setDeleteDialogOpen(true)}
            >
              <Trash2 className="size-3.5" aria-hidden="true" />
              <span className="hidden sm:inline">Delete List</span>
            </Button>
          </>
        ) : undefined
      }
    >
      {/* Saved lists selector */}
        {lists.length > 0 && (
          <section
            aria-label="Saved shopping lists"
            className="flex flex-col gap-3 rounded-2xl border border-border/80 bg-card p-4 shadow-sm sm:flex-row sm:items-end sm:justify-between"
          >
            <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground sm:min-w-64 sm:flex-1">
              Saved lists
              <select
                className={SELECT_FIELD_CLASS}
                value={selectedList?.id ?? ""}
                onChange={(event) => handleSelectList(event.target.value)}
              >
                {lists.map((list) => (
                  <option key={list.id} value={list.id}>
                    {list.title || "Untitled list"}
                  </option>
                ))}
              </select>
            </label>

            {selectedList && (
              <span className="inline-flex items-center self-start rounded-full border border-border bg-muted/60 px-3 py-1 text-xs font-medium whitespace-nowrap text-muted-foreground sm:self-auto">
                {checkedCount} of {activeItems.length} checked
              </span>
            )}
          </section>
        )}

        {/* Loading / error / empty states */}
        {isLoading ? (
          <div className="flex min-h-64 flex-col items-center justify-center gap-3 rounded-2xl border border-border/80 bg-card p-8 shadow-sm">
            <Loader2 className="size-6 animate-spin text-primary" />
            <p className="text-sm text-muted-foreground">Loading your shopping lists...</p>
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
        ) : !selectedList ? (
          <div className="flex flex-col items-center justify-center gap-3 rounded-2xl border border-dashed border-border bg-card p-10 text-center shadow-sm">
            <ListChecks className="size-8 text-muted-foreground" />
            <p className="text-base font-semibold text-balance text-foreground">No shopping lists yet</p>
            <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
              Generate a shopping list from your meal plan to populate groceries here.
            </p>
            <Link
              href="/nutrition/meal-plans"
              className="inline-flex min-h-7 items-center justify-center gap-1.5 rounded-[min(var(--radius-md),12px)] border border-border bg-background px-2.5 py-1 text-sm font-medium transition-all hover:bg-muted hover:text-foreground"
            >
              <CalendarDays className="size-4" />
              Go to Meal Plans
            </Link>
          </div>
        ) : groupedCategories.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-3 rounded-2xl border border-dashed border-border bg-card p-10 text-center shadow-sm">
            <ShoppingCart className="size-8 text-muted-foreground" />
            <p className="text-base font-semibold text-balance text-foreground">All items are removed</p>
            <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
              This list has no active items. Generate a fresh list from your meal plan.
            </p>
          </div>
        ) : (
          <div className="flex flex-col gap-5">
            {groupedCategories.map((group) => (
              <section
                key={group.key}
                aria-label={group.label}
                className="rounded-2xl border border-border/80 bg-card p-5 shadow-sm"
              >
                <div className="flex items-center gap-2 border-b border-border/60 pb-3">
                  <span className="rounded-full bg-primary/10 px-2.5 py-0.5 text-xs font-semibold text-primary">
                    {group.items.length}
                  </span>
                  <h2 className="text-xl font-bold tracking-tight text-balance text-foreground">{group.label}</h2>
                </div>

                <ul className="mt-3 flex flex-col divide-y divide-border/60">
                  {group.items.map((item) => (
                    <ShoppingItemRow
                      key={item.id}
                      item={item}
                      friendlyUnits={friendlyUnits}
                      disabled={isBusy}
                      onToggleChecked={(checked) => toggleChecked(item, checked)}
                      onSaveQuantity={(value) => saveQuantity(item, value)}
                      onRemove={() => removeItem(item)}
                    />
                  ))}
                </ul>
              </section>
            ))}
          </div>
        )}
      <Dialog
        open={deleteDialogOpen}
        onOpenChange={(open) => setDeleteDialogOpen(open)}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2.5 text-xl font-bold tracking-tight text-balance">
              <Trash2 className="size-4 text-destructive" />
              Delete Shopping List
            </DialogTitle>
            <DialogDescription className="text-left leading-relaxed">
              This will permanently delete the selected shopping list. This action cannot be
              undone.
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
              onClick={() => void handleDeleteList()}
            >
              {busyAction === "delete" ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <Trash2 className="size-3.5" />
              )}
              Delete Shopping List
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </AuthenticatedAppShell>
  )
}

interface ShoppingItemRowProps {
  item: ShoppingListItem
  friendlyUnits: boolean
  disabled: boolean
  onToggleChecked: (checked: boolean) => void
  onSaveQuantity: (value: string) => void
  onRemove: () => void
}

function ShoppingItemRow({
  item,
  friendlyUnits,
  disabled,
  onToggleChecked,
  onSaveQuantity,
  onRemove,
}: ShoppingItemRowProps) {
  const [draft, setDraft] = useState("")
  const [hasEdited, setHasEdited] = useState(false)

  const baseQuantity = item.adjustedQuantity ?? item.quantity ?? 0
  const currentQuantity = hasEdited ? draft : String(baseQuantity)
  const sourceUnitLabel = resolveUnit(item) === "milliliter" ? "ml" : "g"

  return (
    <li className="flex flex-col gap-2 py-2.5 sm:flex-row sm:items-center sm:justify-between">
      <div className="flex min-w-0 flex-1 items-center gap-3">
        <Checkbox
          checked={Boolean(item.isChecked)}
          disabled={disabled}
          onCheckedChange={(checked) => onToggleChecked(Boolean(checked))}
        />
        <span
          className={`min-w-0 truncate text-sm ${
            item.isChecked ? "text-muted-foreground line-through" : "text-foreground"
          }`}
        >
          {formatQuantity(item, friendlyUnits)}
        </span>
      </div>

      <div className="flex items-center gap-2 pl-7 sm:pl-0">
        <div className="flex items-center gap-1.5">
          <Input
            type="number"
            inputMode="decimal"
            min={0}
            step="any"
            value={currentQuantity}
            aria-label={`Quantity for ${item.name}`}
            className="w-24"
            disabled={disabled}
            onChange={(event) => {
              setDraft(event.target.value)
              setHasEdited(true)
            }}
          />
          <span className="text-xs font-medium text-muted-foreground">{sourceUnitLabel}</span>
        </div>
        <Button
          type="button"
          variant="outline"
          size="icon-sm"
          aria-label={`Save quantity for ${item.name}`}
          disabled={disabled || !hasEdited}
          onClick={() => {
            onSaveQuantity(currentQuantity)
            setHasEdited(false)
          }}
        >
          <Save className="size-3.5" />
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={`Remove ${item.name}`}
          disabled={disabled}
          onClick={onRemove}
        >
          <Trash2 className="size-3.5 text-destructive" />
        </Button>
      </div>
    </li>
  )
}
