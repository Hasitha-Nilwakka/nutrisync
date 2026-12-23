// Version history drawer (Slice 4B). Lists a meal plan's saved versions from
// GET /api/nutrition/meal-plans/{planId}/versions and restores one via
// POST /api/nutrition/meal-plans/{planId}/versions/{version}/restore.
"use client"

import { useCallback, useEffect, useState } from "react"
import axios from "axios"
import { useRouter } from "next/navigation"
import { History, Loader2, RefreshCw } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { showAPIResponseToast } from "@/components/ui/showToast"
import {
  mealPlanDetailSchema,
  mealPlanVersionSchema,
  type MealPlanDetail,
  type MealPlanVersion,
} from "@/lib/schemas/nutritionMealPlanSchema"

export interface VersionHistoryDrawerProps {
  planId: string
  open: boolean
  onOpenChange: (open: boolean) => void
  onRestored: (detail: MealPlanDetail) => void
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

function parseVersions(raw: unknown): MealPlanVersion[] {
  if (!Array.isArray(raw)) {
    return []
  }
  return raw
    .map((item) => {
      const parsed = mealPlanVersionSchema.safeParse(item)
      return parsed.success ? parsed.data : null
    })
    .filter((item): item is MealPlanVersion => item !== null)
    .sort((left, right) => right.versionNumber - left.versionNumber)
}

function formatCreatedAt(raw: string | null | undefined): string {
  if (!raw) {
    return "—"
  }
  const parsed = new Date(raw)
  if (Number.isNaN(parsed.getTime())) {
    return raw
  }
  return parsed.toLocaleString([], {
    year: "numeric",
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  })
}

export function VersionHistoryDrawer({
  planId,
  open,
  onOpenChange,
  onRestored,
}: VersionHistoryDrawerProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2.5 text-xl font-bold tracking-tight text-balance">
            <span className="rounded-lg bg-primary/10 p-1.5 text-primary">
              <History className="size-4" />
            </span>
            Version History
          </DialogTitle>
          <DialogDescription>
            Restore a previous version of this meal plan. Restoring replaces the current entries.
          </DialogDescription>
        </DialogHeader>

        {open && <VersionHistoryList planId={planId} onRestored={onRestored} />}
      </DialogContent>
    </Dialog>
  )
}

interface VersionHistoryListProps {
  planId: string
  onRestored: (detail: MealPlanDetail) => void
}

function VersionHistoryList({ planId, onRestored }: VersionHistoryListProps) {
  const router = useRouter()
  const [versions, setVersions] = useState<MealPlanVersion[]>([])
  const [isLoading, setIsLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [restoringVersion, setRestoringVersion] = useState<number | null>(null)

  const fetchVersions = useCallback(async () => {
    setIsLoading(true)
    setLoadError(null)
    try {
      const response = await axios.get<unknown>(`/api/nutrition/meal-plans/${planId}/versions`, {
        withCredentials: true,
      })
      setVersions(parseVersions(response.data))
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      setLoadError(extractApiErrorMessage(error, "Unable to load meal plan versions right now."))
    } finally {
      setIsLoading(false)
    }
  }, [planId, router])

  useEffect(() => {
    let cancelled = false

    axios
      .get<unknown>(`/api/nutrition/meal-plans/${planId}/versions`, { withCredentials: true })
      .then((response) => {
        if (!cancelled) {
          setVersions(parseVersions(response.data))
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
        setLoadError(extractApiErrorMessage(error, "Unable to load meal plan versions right now."))
      })
      .finally(() => {
        if (!cancelled) {
          setIsLoading(false)
        }
      })

    return () => {
      cancelled = true
    }
  }, [planId, router])

  async function handleRestore(versionNumber: number) {
    setRestoringVersion(versionNumber)
    try {
      const response = await axios.post<unknown>(
        `/api/nutrition/meal-plans/${planId}/versions/${versionNumber}/restore`,
        undefined,
        { withCredentials: true }
      )
      const parsed = mealPlanDetailSchema.safeParse(response.data)
      if (!parsed.success) {
        showAPIResponseToast({
          type: "error",
          title: "Invalid Response",
          message: "Could not parse the restored meal plan from the server.",
        })
        return
      }
      onRestored(parsed.data)
      showAPIResponseToast({
        type: "success",
        title: "Version Restored",
        message: `Meal plan restored to version v${versionNumber}.`,
      })
    } catch (error: unknown) {
      if (axios.isAxiosError(error) && error.response?.status === 401) {
        router.replace("/")
        router.refresh()
        return
      }
      showAPIResponseToast({
        type: "error",
        title: "Restore Failed",
        message: extractApiErrorMessage(error, "Unable to restore this meal plan version."),
      })
    } finally {
      setRestoringVersion(null)
    }
  }

  if (isLoading) {
    return (
      <div className="flex min-h-32 flex-col items-center justify-center gap-3">
        <Loader2 className="size-5 animate-spin text-primary" />
        <p className="text-sm text-muted-foreground">Loading versions...</p>
      </div>
    )
  }

  if (loadError) {
    return (
      <div className="flex flex-col items-center justify-center gap-3 py-4 text-center">
        <p className="text-sm text-destructive">{loadError}</p>
        <Button type="button" variant="outline" size="sm" onClick={() => void fetchVersions()}>
          <RefreshCw className="size-3.5" />
          Try Again
        </Button>
      </div>
    )
  }

  if (versions.length === 0) {
    return (
      <div className="flex flex-col items-center justify-center gap-2 py-6 text-center">
        <History className="size-6 text-muted-foreground" />
        <p className="text-sm text-muted-foreground">No version history available yet.</p>
      </div>
    )
  }

  return (
    <ol className="flex flex-col gap-2">
      {versions.map((version) => (
        <li
          key={version.versionNumber}
          className="flex items-center justify-between gap-3 rounded-xl border border-border bg-background/60 px-3 py-2.5"
        >
          <div className="min-w-0 space-y-0.5">
            <p className="text-sm font-semibold text-foreground">v{version.versionNumber}</p>
            <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
              {version.changeReason || "No change reason recorded"}
            </p>
            <p className="text-xs text-muted-foreground/80">{formatCreatedAt(version.createdAt)}</p>
          </div>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={restoringVersion !== null}
            onClick={() => void handleRestore(version.versionNumber)}
          >
            {restoringVersion === version.versionNumber ? (
              <Loader2 className="size-3.5 animate-spin" />
            ) : (
              <RefreshCw className="size-3.5" />
            )}
            Restore
          </Button>
        </li>
      ))}
    </ol>
  )
}
