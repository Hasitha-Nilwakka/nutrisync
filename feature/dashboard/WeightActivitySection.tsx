// WeightActivitySection provides tabbed Weight & Activity history views and Zod-validated quick-log forms
// integrated with POST /api/health/weight and POST /api/health/activity. Each history row also supports
// editing (PUT /api/health/weight/{id} or PUT /api/health/activity/{id}) and deleting
// (DELETE /api/health/weight/{id} or DELETE /api/health/activity/{id}) via Shadcn dialogs.
"use client"

import { useState } from "react"
import axios from "axios"
import { useForm } from "react-hook-form"
import { zodResolver } from "@hookform/resolvers/zod"
import { Activity, Clock, Loader2, Pencil, Plus, Scale, Trash2 } from "lucide-react"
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
import { Label } from "@/components/ui/label"
import { showAPIResponseToast } from "@/components/ui/showToast"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Textarea } from "@/components/ui/textarea"
import { ActivityTrendChart } from "@/feature/dashboard/charts/ActivityTrendChart"
import { WeightTrendChart } from "@/feature/dashboard/charts/WeightTrendChart"
import {
  ACTIVITY_INTENSITY_LABELS,
  ACTIVITY_INTENSITY_OPTIONS,
  type ActivityEntryPayload,
  type ActivityIntensity,
  type ActivityLogFormValues,
  activityLogSchema,
  formatWeightForUnit,
  type WeightEntryPayload,
  type WeightLogFormValues,
  weightLogSchema,
} from "@/lib/schemas/dashboardSchema"
import { WEIGHT_UNIT_OPTIONS } from "@/lib/schemas/healthProfileSchema"

interface WeightActivitySectionProps {
  weightHistory: WeightEntryPayload[]
  activityHistory: ActivityEntryPayload[]
  preferredWeightUnit: string
  targetWeightKg?: number | null
  onEntryLogged: () => Promise<void>
}

// Suggested exercise types surfaced via a native <datalist> combobox. Custom typed values remain allowed.
const EXERCISE_TYPE_SUGGESTIONS = [
  "Running",
  "Brisk Walking",
  "Cycling",
  "Swimming",
  "Strength Training",
  "HIIT",
  "Yoga",
  "Pilates",
  "Rowing",
  "Hiking",
  "Elliptical",
  "Jump Rope",
  "Boxing",
  "Basketball",
  "Soccer",
  "Tennis",
  "Stretching / Mobility",
]

// Returns the current local date & time as an ISO datetime-local input value (YYYY-MM-DDTHH:mm).
function getCurrentLocalDateTimeInput(): string {
  const now = new Date()
  const offsetMs = now.getTimezoneOffset() * 60_000
  return new Date(now.getTime() - offsetMs).toISOString().slice(0, 16)
}

// Converts an ISO timestamp into a local datetime-local input value (YYYY-MM-DDTHH:mm),
// falling back to the current local datetime when the input is not a valid date.
function toLocalDateTimeInput(iso: string): string {
  const date = new Date(iso)
  if (!Number.isFinite(date.getTime())) {
    return getCurrentLocalDateTimeInput()
  }
  const offsetMs = date.getTimezoneOffset() * 60_000
  return new Date(date.getTime() - offsetMs).toISOString().slice(0, 16)
}

// Normalizes a stored raw weight unit to the canonical "kg" or "lbs", falling back to the preferred unit.
function normalizeWeightUnit(rawUnit: string, fallback: "kg" | "lbs"): "kg" | "lbs" {
  const normalized = rawUnit?.toLowerCase()
  return normalized === "kg" || normalized === "lbs" ? normalized : fallback
}

// Normalizes a stored activity intensity to a valid ACTIVITY_INTENSITY_OPTIONS value, defaulting to "moderate".
function normalizeActivityIntensity(rawIntensity: string): ActivityIntensity {
  return (ACTIVITY_INTENSITY_OPTIONS as readonly string[]).includes(rawIntensity)
    ? (rawIntensity as ActivityIntensity)
    : "moderate"
}

export function WeightActivitySection({
  weightHistory,
  activityHistory,
  preferredWeightUnit,
  targetWeightKg = null,
  onEntryLogged,
}: WeightActivitySectionProps) {
  const [activityConflictError, setActivityConflictError] = useState<string | null>(null)
  const defaultUnit: "kg" | "lbs" = preferredWeightUnit.toLowerCase() === "lbs" ? "lbs" : "kg"

  // Weight edit/delete dialog state.
  const [weightEditing, setWeightEditing] = useState<WeightEntryPayload | null>(null)
  const [weightDeleting, setWeightDeleting] = useState<WeightEntryPayload | null>(null)
  const [isWeightEditSubmitting, setIsWeightEditSubmitting] = useState(false)
  const [isWeightDeleteSubmitting, setIsWeightDeleteSubmitting] = useState(false)
  const [weightEditError, setWeightEditError] = useState<string | null>(null)

  // Activity edit/delete dialog state.
  const [activityEditing, setActivityEditing] = useState<ActivityEntryPayload | null>(null)
  const [activityDeleting, setActivityDeleting] = useState<ActivityEntryPayload | null>(null)
  const [isActivityEditSubmitting, setIsActivityEditSubmitting] = useState(false)
  const [isActivityDeleteSubmitting, setIsActivityDeleteSubmitting] = useState(false)
  const [activityEditError, setActivityEditError] = useState<string | null>(null)

  const weightForm = useForm<WeightLogFormValues>({
    resolver: zodResolver(weightLogSchema),
    defaultValues: {
      weight: undefined,
      unit: defaultUnit,
      recordedAt: getCurrentLocalDateTimeInput(),
    },
  })

  const activityForm = useForm<ActivityLogFormValues>({
    resolver: zodResolver(activityLogSchema),
    defaultValues: {
      exerciseType: "",
      durationMinutes: 30,
      intensity: "moderate",
      notes: "",
      recordedAt: getCurrentLocalDateTimeInput(),
    },
  })

  const weightEditForm = useForm<WeightLogFormValues>({
    resolver: zodResolver(weightLogSchema),
    defaultValues: {
      weight: undefined,
      unit: defaultUnit,
      recordedAt: "",
    },
  })

  const activityEditForm = useForm<ActivityLogFormValues>({
    resolver: zodResolver(activityLogSchema),
    defaultValues: {
      exerciseType: "",
      durationMinutes: 30,
      intensity: "moderate",
      notes: "",
      recordedAt: getCurrentLocalDateTimeInput(),
    },
  })

  const handleLogWeight = async (values: WeightLogFormValues) => {
    try {
      const payload: { weight: number; unit: "kg" | "lbs"; recordedAt?: string } = {
        weight: values.weight,
        unit: values.unit,
      }
      if (values.recordedAt && values.recordedAt.trim().length > 0) {
        payload.recordedAt = new Date(values.recordedAt).toISOString()
      }

      await axios.post("/api/health/weight", payload, { withCredentials: true })
      showAPIResponseToast({
        type: "success",
        title: "Weight Logged",
        message: `Saved ${values.weight} ${values.unit} and updated your wellness score.`,
      })
      weightForm.reset({ weight: undefined, unit: values.unit, recordedAt: getCurrentLocalDateTimeInput() })
      await onEntryLogged()
    } catch (error) {
      const message =
        axios.isAxiosError(error) && typeof error.response?.data?.message === "string"
          ? error.response.data.message
          : "Failed to log weight entry."
      showAPIResponseToast({ type: "error", title: "Weight Log Failed", message })
    }
  }

  const handleLogActivity = async (values: ActivityLogFormValues) => {
    setActivityConflictError(null)
    try {
      await axios.post(
        "/api/health/activity",
        {
          exerciseType: values.exerciseType.trim(),
          durationMinutes: values.durationMinutes,
          intensity: values.intensity,
          notes: values.notes?.trim() || undefined,
          recordedAt: new Date(values.recordedAt).toISOString(),
        },
        { withCredentials: true }
      )
      showAPIResponseToast({
        type: "success",
        title: "Activity Logged",
        message: `Saved ${values.exerciseType} (${values.durationMinutes} min).`,
      })
      activityForm.reset({
        exerciseType: "",
        durationMinutes: 30,
        intensity: values.intensity,
        notes: "",
        recordedAt: getCurrentLocalDateTimeInput(),
      })
      await onEntryLogged()
    } catch (error) {
      if (axios.isAxiosError(error) && error.response?.status === 409) {
        const conflictMsg =
          typeof error.response.data?.message === "string"
            ? error.response.data.message
            : "An activity entry already exists for this exact timestamp."
        setActivityConflictError(conflictMsg)
        showAPIResponseToast({ type: "error", title: "Duplicate Timestamp", message: conflictMsg })
        return
      }

      const message =
        axios.isAxiosError(error) && typeof error.response?.data?.message === "string"
          ? error.response.data.message
          : "Failed to log activity entry."
      showAPIResponseToast({ type: "error", title: "Activity Log Failed", message })
    }
  }

  const openWeightEdit = (entry: WeightEntryPayload) => {
    setWeightEditError(null)
    weightEditForm.reset({
      weight: entry.rawValue,
      unit: normalizeWeightUnit(entry.rawUnit, defaultUnit),
      recordedAt: toLocalDateTimeInput(entry.recordedAt),
    })
    setWeightEditing(entry)
  }

  const openActivityEdit = (entry: ActivityEntryPayload) => {
    setActivityEditError(null)
    activityEditForm.reset({
      exerciseType: entry.exerciseType,
      durationMinutes: entry.durationMinutes,
      intensity: normalizeActivityIntensity(entry.intensity),
      notes: entry.notes ?? "",
      recordedAt: toLocalDateTimeInput(entry.recordedAt),
    })
    setActivityEditing(entry)
  }

  const handleSaveWeightEdit = async (values: WeightLogFormValues) => {
    if (!weightEditing) return
    setWeightEditError(null)
    setIsWeightEditSubmitting(true)
    try {
      // Always send an ISO recordedAt so the backend preserves the timestamp instead of defaulting to "now".
      const recordedAtIso =
        values.recordedAt && values.recordedAt.trim().length > 0
          ? new Date(values.recordedAt).toISOString()
          : new Date(weightEditing.recordedAt).toISOString()

      await axios.put(
        `/api/health/weight/${weightEditing.id}`,
        { weight: values.weight, unit: values.unit, recordedAt: recordedAtIso },
        { withCredentials: true }
      )
      showAPIResponseToast({
        type: "success",
        title: "Weight Updated",
        message: `Updated to ${values.weight} ${values.unit}.`,
      })
      setWeightEditing(null)
      await onEntryLogged()
    } catch (error) {
      const message =
        axios.isAxiosError(error) && typeof error.response?.data?.message === "string"
          ? error.response.data.message
          : "Failed to update weight entry."
      setWeightEditError(message)
      showAPIResponseToast({ type: "error", title: "Weight Update Failed", message })
    } finally {
      setIsWeightEditSubmitting(false)
    }
  }

  const handleSaveActivityEdit = async (values: ActivityLogFormValues) => {
    if (!activityEditing) return
    setActivityEditError(null)
    setIsActivityEditSubmitting(true)
    try {
      await axios.put(
        `/api/health/activity/${activityEditing.id}`,
        {
          exerciseType: values.exerciseType.trim(),
          durationMinutes: values.durationMinutes,
          intensity: values.intensity,
          notes: values.notes?.trim() || undefined,
          recordedAt: new Date(values.recordedAt).toISOString(),
        },
        { withCredentials: true }
      )
      showAPIResponseToast({
        type: "success",
        title: "Activity Updated",
        message: `Updated ${values.exerciseType} (${values.durationMinutes} min).`,
      })
      setActivityEditing(null)
      await onEntryLogged()
    } catch (error) {
      if (axios.isAxiosError(error) && error.response?.status === 409) {
        const conflictMsg =
          typeof error.response.data?.message === "string"
            ? error.response.data.message
            : "Duplicate activity entry for the same timestamp is not allowed."
        setActivityEditError(conflictMsg)
        showAPIResponseToast({ type: "error", title: "Duplicate Timestamp", message: conflictMsg })
        return
      }

      const message =
        axios.isAxiosError(error) && typeof error.response?.data?.message === "string"
          ? error.response.data.message
          : "Failed to update activity entry."
      setActivityEditError(message)
      showAPIResponseToast({ type: "error", title: "Activity Update Failed", message })
    } finally {
      setIsActivityEditSubmitting(false)
    }
  }

  const handleDeleteWeight = async () => {
    if (!weightDeleting) return
    setIsWeightDeleteSubmitting(true)
    try {
      await axios.delete(`/api/health/weight/${weightDeleting.id}`, { withCredentials: true })
      showAPIResponseToast({ type: "success", title: "Weight Deleted", message: "Weight entry removed." })
      setWeightDeleting(null)
      await onEntryLogged()
    } catch (error) {
      const message =
        axios.isAxiosError(error) && typeof error.response?.data?.message === "string"
          ? error.response.data.message
          : "Failed to delete weight entry."
      showAPIResponseToast({ type: "error", title: "Delete Failed", message })
    } finally {
      setIsWeightDeleteSubmitting(false)
    }
  }

  const handleDeleteActivity = async () => {
    if (!activityDeleting) return
    setIsActivityDeleteSubmitting(true)
    try {
      await axios.delete(`/api/health/activity/${activityDeleting.id}`, { withCredentials: true })
      showAPIResponseToast({ type: "success", title: "Activity Deleted", message: "Activity entry removed." })
      setActivityDeleting(null)
      await onEntryLogged()
    } catch (error) {
      const message =
        axios.isAxiosError(error) && typeof error.response?.data?.message === "string"
          ? error.response.data.message
          : "Failed to delete activity entry."
      showAPIResponseToast({ type: "error", title: "Delete Failed", message })
    } finally {
      setIsActivityDeleteSubmitting(false)
    }
  }

  const sortedWeights = [...weightHistory].sort(
    (a, b) => new Date(b.recordedAt).getTime() - new Date(a.recordedAt).getTime()
  )
  const sortedActivities = [...activityHistory].sort(
    (a, b) => new Date(b.recordedAt).getTime() - new Date(a.recordedAt).getTime()
  )

  return (
    <section className="rounded-2xl border border-border/80 bg-card p-6 shadow-sm">
      <Tabs defaultValue="weight">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="text-lg font-semibold tracking-tight">Weight & Activity Logs</h2>
          <TabsList className="w-full sm:w-auto">
            <TabsTrigger value="weight" className="gap-1.5 px-4">
              <Scale className="size-3.5" />
              <span>Weight ({sortedWeights.length})</span>
            </TabsTrigger>
            <TabsTrigger value="activity" className="gap-1.5 px-4">
              <Activity className="size-3.5" />
              <span>Activity ({sortedActivities.length})</span>
            </TabsTrigger>
          </TabsList>
        </div>

        {/* Weight Tab */}
        <TabsContent value="weight" className="grid gap-6 pt-2 lg:grid-cols-[340px_1fr] lg:items-start">
          <form onSubmit={weightForm.handleSubmit(handleLogWeight)} className="space-y-4 rounded-lg border p-4">
            <h3 className="text-sm font-semibold">Quick-Log Weight</h3>

            <div className="grid grid-cols-[1fr_92px] gap-2">
              <div className="space-y-1.5">
                <Label htmlFor="weight-input">Weight</Label>
                <Input
                  id="weight-input"
                  type="number"
                  step="0.1"
                  placeholder={defaultUnit === "lbs" ? "160.0" : "72.5"}
                  {...weightForm.register("weight", {
                    setValueAs: (v: string) => (v === "" ? undefined : Number(v)),
                  })}
                />
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="weight-unit">Unit</Label>
                <select
                  id="weight-unit"
                  {...weightForm.register("unit")}
                  className="h-8 w-full rounded-lg border border-input bg-background px-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/40"
                >
                  {WEIGHT_UNIT_OPTIONS.map((unit) => (
                    <option key={unit} value={unit}>
                      {unit}
                    </option>
                  ))}
                </select>
              </div>
            </div>
            {weightForm.formState.errors.weight && (
              <p className="text-xs text-destructive">{weightForm.formState.errors.weight.message}</p>
            )}

            <div className="space-y-1.5">
              <Label htmlFor="weight-recorded-at">Recorded At (optional — defaults to now)</Label>
              <Input
                id="weight-recorded-at"
                type="datetime-local"
                max={getCurrentLocalDateTimeInput()}
                {...weightForm.register("recordedAt")}
              />
              {weightForm.formState.errors.recordedAt && (
                <p className="text-xs text-destructive">{weightForm.formState.errors.recordedAt.message}</p>
              )}
            </div>

            <Button type="submit" className="w-full" disabled={weightForm.formState.isSubmitting}>
              {weightForm.formState.isSubmitting ? (
                <Loader2 className="size-4 animate-spin" />
              ) : (
                <Plus className="size-4" />
              )}
              <span>Log Weight</span>
            </Button>
          </form>

          <div className="space-y-3">
            <WeightTrendChart
              entries={weightHistory}
              preferredWeightUnit={preferredWeightUnit}
              targetWeightKg={targetWeightKg}
            />

            <div className="max-h-72 space-y-2 overflow-y-auto pr-1">
              {sortedWeights.length === 0 ? (
                <p className="rounded-lg border border-dashed p-4 text-center text-xs text-muted-foreground">
                  No weight entries logged yet.
                </p>
              ) : (
                sortedWeights.map((entry) => (
                  <div
                    key={entry.id}
                    className="flex items-center justify-between gap-2 rounded-lg border px-3.5 py-2.5 text-sm"
                  >
                    <div className="min-w-0">
                      <p className="font-medium tabular-nums">
                        {formatWeightForUnit(entry.weightKg, preferredWeightUnit)}
                      </p>
                      <p className="text-[11px] text-muted-foreground">
                        Logged as {entry.rawValue} {entry.rawUnit}
                      </p>
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      <span className="mr-1 text-xs text-muted-foreground">
                        {new Date(entry.recordedAt).toLocaleString()}
                      </span>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        aria-label={`Edit weight entry logged as ${entry.rawValue} ${entry.rawUnit}`}
                        onClick={() => openWeightEdit(entry)}
                      >
                        <Pencil className="size-3.5" />
                      </Button>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        aria-label={`Delete weight entry logged as ${entry.rawValue} ${entry.rawUnit}`}
                        onClick={() => setWeightDeleting(entry)}
                      >
                        <Trash2 className="size-3.5" />
                      </Button>
                    </div>
                  </div>
                ))
              )}
            </div>
          </div>
        </TabsContent>

        {/* Activity Tab */}
        <TabsContent value="activity" className="grid gap-6 pt-2 lg:grid-cols-[340px_1fr] lg:items-start">
          <form onSubmit={activityForm.handleSubmit(handleLogActivity)} className="space-y-3.5 rounded-lg border p-4">
            <h3 className="text-sm font-semibold">Quick-Log Activity</h3>

            <div className="space-y-1.5">
              <Label htmlFor="activity-type">Exercise Type</Label>
              <Input
                id="activity-type"
                list="exercise-type-suggestions"
                placeholder="e.g. Running, Strength Training, Cycling"
                {...activityForm.register("exerciseType")}
              />
              <datalist id="exercise-type-suggestions">
                {EXERCISE_TYPE_SUGGESTIONS.map((suggestion) => (
                  <option key={suggestion} value={suggestion} />
                ))}
              </datalist>
              {activityForm.formState.errors.exerciseType && (
                <p className="text-xs text-destructive">{activityForm.formState.errors.exerciseType.message}</p>
              )}
            </div>

            <div className="grid grid-cols-2 gap-2">
              <div className="space-y-1.5">
                <Label htmlFor="activity-duration">Duration (min)</Label>
                <Input
                  id="activity-duration"
                  type="number"
                  min={1}
                  max={1440}
                  {...activityForm.register("durationMinutes", {
                    setValueAs: (v: string) => (v === "" ? undefined : Number(v)),
                  })}
                />
                {activityForm.formState.errors.durationMinutes && (
                  <p className="text-xs text-destructive">{activityForm.formState.errors.durationMinutes.message}</p>
                )}
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="activity-intensity">Intensity</Label>
                <select
                  id="activity-intensity"
                  {...activityForm.register("intensity")}
                  className="h-8 w-full rounded-lg border border-input bg-background px-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/40"
                >
                  {ACTIVITY_INTENSITY_OPTIONS.map((level) => (
                    <option key={level} value={level}>
                      {ACTIVITY_INTENSITY_LABELS[level]}
                    </option>
                  ))}
                </select>
                {activityForm.formState.errors.intensity && (
                  <p className="text-xs text-destructive">{activityForm.formState.errors.intensity.message}</p>
                )}
              </div>
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="activity-recorded-at">Recorded At</Label>
              <Input
                id="activity-recorded-at"
                type="datetime-local"
                max={getCurrentLocalDateTimeInput()}
                {...activityForm.register("recordedAt")}
              />
              {activityForm.formState.errors.recordedAt && (
                <p className="text-xs text-destructive">{activityForm.formState.errors.recordedAt.message}</p>
              )}
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="activity-notes">Notes (optional)</Label>
              <Textarea
                id="activity-notes"
                rows={2}
                placeholder="Distance, sets/reps, or how you felt..."
                {...activityForm.register("notes")}
              />
              {activityForm.formState.errors.notes && (
                <p className="text-xs text-destructive">{activityForm.formState.errors.notes.message}</p>
              )}
            </div>

            {activityConflictError && (
              <p className="rounded-md border border-destructive/30 bg-destructive/10 p-2 text-xs text-destructive">
                {activityConflictError}
              </p>
            )}

            <Button type="submit" className="w-full" disabled={activityForm.formState.isSubmitting}>
              {activityForm.formState.isSubmitting ? (
                <Loader2 className="size-4 animate-spin" />
              ) : (
                <Plus className="size-4" />
              )}
              <span>Log Activity</span>
            </Button>
          </form>

          <div className="space-y-3">
            <ActivityTrendChart entries={activityHistory} />

            <div className="max-h-72 space-y-2 overflow-y-auto pr-1">
              {sortedActivities.length === 0 ? (
                <p className="rounded-lg border border-dashed p-4 text-center text-xs text-muted-foreground">
                  No activity entries logged yet.
                </p>
              ) : (
                sortedActivities.map((entry) => (
                  <div key={entry.id} className="space-y-1 rounded-lg border px-3.5 py-2.5 text-sm">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span className="font-medium">{entry.exerciseType}</span>
                        <span className="rounded-full border px-2 py-0.5 text-[11px] capitalize text-muted-foreground">
                          {entry.intensity}
                        </span>
                      </div>
                      <div className="flex items-center gap-1">
                        <span className="flex items-center gap-1 text-xs font-medium tabular-nums">
                          <Clock className="size-3 text-muted-foreground" />
                          {entry.durationMinutes} min
                        </span>
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-xs"
                          aria-label={`Edit ${entry.exerciseType} activity entry`}
                          onClick={() => openActivityEdit(entry)}
                        >
                          <Pencil className="size-3.5" />
                        </Button>
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-xs"
                          aria-label={`Delete ${entry.exerciseType} activity entry`}
                          onClick={() => setActivityDeleting(entry)}
                        >
                          <Trash2 className="size-3.5" />
                        </Button>
                      </div>
                    </div>
                    {entry.notes && <p className="text-xs text-muted-foreground">{entry.notes}</p>}
                    <p className="text-[11px] text-muted-foreground">
                      {new Date(entry.recordedAt).toLocaleString()}
                    </p>
                  </div>
                ))
              )}
            </div>
          </div>
        </TabsContent>
      </Tabs>

      {/* Edit Weight Dialog */}
      <Dialog
        open={weightEditing !== null}
        onOpenChange={(open) => {
          if (!open && !isWeightEditSubmitting) {
            setWeightEditing(null)
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Edit Weight Entry</DialogTitle>
            <DialogDescription>
              Update the weight value, unit, or recorded timestamp for this entry.
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={weightEditForm.handleSubmit(handleSaveWeightEdit)} className="space-y-4">
            <div className="grid grid-cols-[1fr_92px] gap-2">
              <div className="space-y-1.5">
                <Label htmlFor="weight-edit-input">Weight</Label>
                <Input
                  id="weight-edit-input"
                  type="number"
                  step="0.1"
                  {...weightEditForm.register("weight", {
                    setValueAs: (v: string) => (v === "" ? undefined : Number(v)),
                  })}
                />
                {weightEditForm.formState.errors.weight && (
                  <p className="text-xs text-destructive">{weightEditForm.formState.errors.weight.message}</p>
                )}
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="weight-edit-unit">Unit</Label>
                <select
                  id="weight-edit-unit"
                  {...weightEditForm.register("unit")}
                  className="h-8 w-full rounded-lg border border-input bg-background px-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/40"
                >
                  {WEIGHT_UNIT_OPTIONS.map((unit) => (
                    <option key={unit} value={unit}>
                      {unit}
                    </option>
                  ))}
                </select>
                {weightEditForm.formState.errors.unit && (
                  <p className="text-xs text-destructive">{weightEditForm.formState.errors.unit.message}</p>
                )}
              </div>
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="weight-edit-recorded-at">Recorded At</Label>
              <Input
                id="weight-edit-recorded-at"
                type="datetime-local"
                {...weightEditForm.register("recordedAt")}
              />
              {weightEditForm.formState.errors.recordedAt && (
                <p className="text-xs text-destructive">{weightEditForm.formState.errors.recordedAt.message}</p>
              )}
            </div>

            {weightEditError && <p className="text-xs text-destructive">{weightEditError}</p>}

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={isWeightEditSubmitting}
                onClick={() => setWeightEditing(null)}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={isWeightEditSubmitting}>
                {isWeightEditSubmitting && <Loader2 className="size-4 animate-spin" />}
                {isWeightEditSubmitting ? "Saving..." : "Save Changes"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Delete Weight Dialog */}
      <Dialog
        open={weightDeleting !== null}
        onOpenChange={(open) => {
          if (!open && !isWeightDeleteSubmitting) {
            setWeightDeleting(null)
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2 text-destructive">
              <Trash2 className="size-5" />
              Delete Weight Entry
            </DialogTitle>
            <DialogDescription className="text-left leading-relaxed">
              This will permanently remove the weight entry
              {weightDeleting
                ? ` logged as ${formatWeightForUnit(weightDeleting.weightKg, preferredWeightUnit)} on ${new Date(
                    weightDeleting.recordedAt
                  ).toLocaleString()}`
                : ""}
              . This action cannot be undone.
            </DialogDescription>
          </DialogHeader>

          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={isWeightDeleteSubmitting}
              onClick={() => setWeightDeleting(null)}
            >
              Cancel
            </Button>
            <Button type="button" variant="destructive" disabled={isWeightDeleteSubmitting} onClick={() => void handleDeleteWeight()}>
              {isWeightDeleteSubmitting && <Loader2 className="size-4 animate-spin" />}
              {isWeightDeleteSubmitting ? "Deleting..." : "Delete Entry"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Edit Activity Dialog */}
      <Dialog
        open={activityEditing !== null}
        onOpenChange={(open) => {
          if (!open && !isActivityEditSubmitting) {
            setActivityEditing(null)
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Edit Activity Entry</DialogTitle>
            <DialogDescription>
              Update the exercise type, duration, intensity, notes, or recorded timestamp for this entry.
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={activityEditForm.handleSubmit(handleSaveActivityEdit)} className="space-y-4">
            <div className="space-y-1.5">
              <Label htmlFor="activity-edit-type">Exercise Type</Label>
              <Input
                id="activity-edit-type"
                list="exercise-type-suggestions"
                {...activityEditForm.register("exerciseType")}
              />
              {activityEditForm.formState.errors.exerciseType && (
                <p className="text-xs text-destructive">{activityEditForm.formState.errors.exerciseType.message}</p>
              )}
            </div>

            <div className="grid grid-cols-2 gap-2">
              <div className="space-y-1.5">
                <Label htmlFor="activity-edit-duration">Duration (min)</Label>
                <Input
                  id="activity-edit-duration"
                  type="number"
                  min={1}
                  max={1440}
                  {...activityEditForm.register("durationMinutes", {
                    setValueAs: (v: string) => (v === "" ? undefined : Number(v)),
                  })}
                />
                {activityEditForm.formState.errors.durationMinutes && (
                  <p className="text-xs text-destructive">
                    {activityEditForm.formState.errors.durationMinutes.message}
                  </p>
                )}
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="activity-edit-intensity">Intensity</Label>
                <select
                  id="activity-edit-intensity"
                  {...activityEditForm.register("intensity")}
                  className="h-8 w-full rounded-lg border border-input bg-background px-2 text-sm outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/40"
                >
                  {ACTIVITY_INTENSITY_OPTIONS.map((level) => (
                    <option key={level} value={level}>
                      {ACTIVITY_INTENSITY_LABELS[level]}
                    </option>
                  ))}
                </select>
                {activityEditForm.formState.errors.intensity && (
                  <p className="text-xs text-destructive">{activityEditForm.formState.errors.intensity.message}</p>
                )}
              </div>
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="activity-edit-recorded-at">Recorded At</Label>
              <Input
                id="activity-edit-recorded-at"
                type="datetime-local"
                {...activityEditForm.register("recordedAt")}
              />
              {activityEditForm.formState.errors.recordedAt && (
                <p className="text-xs text-destructive">{activityEditForm.formState.errors.recordedAt.message}</p>
              )}
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="activity-edit-notes">Notes (optional)</Label>
              <Textarea id="activity-edit-notes" rows={2} {...activityEditForm.register("notes")} />
              {activityEditForm.formState.errors.notes && (
                <p className="text-xs text-destructive">{activityEditForm.formState.errors.notes.message}</p>
              )}
            </div>

            {activityEditError && <p className="text-xs text-destructive">{activityEditError}</p>}

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={isActivityEditSubmitting}
                onClick={() => setActivityEditing(null)}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={isActivityEditSubmitting}>
                {isActivityEditSubmitting && <Loader2 className="size-4 animate-spin" />}
                {isActivityEditSubmitting ? "Saving..." : "Save Changes"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Delete Activity Dialog */}
      <Dialog
        open={activityDeleting !== null}
        onOpenChange={(open) => {
          if (!open && !isActivityDeleteSubmitting) {
            setActivityDeleting(null)
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2 text-destructive">
              <Trash2 className="size-5" />
              Delete Activity Entry
            </DialogTitle>
            <DialogDescription className="text-left leading-relaxed">
              This will permanently remove the activity entry
              {activityDeleting
                ? ` "${activityDeleting.exerciseType}" (${activityDeleting.durationMinutes} min) from ${new Date(
                    activityDeleting.recordedAt
                  ).toLocaleString()}`
                : ""}
              . This action cannot be undone.
            </DialogDescription>
          </DialogHeader>

          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={isActivityDeleteSubmitting}
              onClick={() => setActivityDeleting(null)}
            >
              Cancel
            </Button>
            <Button
              type="button"
              variant="destructive"
              disabled={isActivityDeleteSubmitting}
              onClick={() => void handleDeleteActivity()}
            >
              {isActivityDeleteSubmitting && <Loader2 className="size-4 animate-spin" />}
              {isActivityDeleteSubmitting ? "Deleting..." : "Delete Entry"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  )
}
