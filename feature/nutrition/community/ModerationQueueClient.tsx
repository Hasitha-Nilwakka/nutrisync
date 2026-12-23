// Q4/Q2 Community moderation client. Loads the pending review/recipe moderation queue from
// GET /api/nutrition/moderation/queue, applies Approve / Verify / Reject actions via
// POST /api/nutrition/moderation/{entityType}/{id}, and shows the user's compact Q2 preference
// history feed from GET /api/nutrition/feedback-history.
"use client"

import { useCallback, useEffect, useState } from "react"
import axios from "axios"
import {
  AlertCircle,
  BadgeCheck,
  CheckCircle2,
  History,
  Loader2,
  RefreshCw,
  Star,
  XCircle,
} from "lucide-react"

import { AuthenticatedAppShell } from "@/components/layout/AuthenticatedAppShell"
import { Button } from "@/components/ui/button"
import {
  moderateEntityRequestSchema,
  moderationQueueResponseSchema,
  nutritionFeedbackHistoryResponseSchema,
  type ModerationAction,
  type ModerationEntityType,
  type ModerationQueueResponse,
  type NutritionFeedbackHistoryResponse,
} from "@/lib/schemas/nutritionQualitySchema"

export interface ModerationQueueClientProps {
  userEmail: string
}

function resolveModerationErrorMessage(error: unknown, fallbackMessage: string): string {
  if (error instanceof Error && error.message.startsWith("Received an unexpected")) {
    return error.message
  }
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

function formatEventDate(rawDate: string): string {
  const parsed = new Date(rawDate)
  if (Number.isNaN(parsed.getTime())) {
    return rawDate
  }
  return parsed.toLocaleDateString(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
  })
}

function formatFeedbackEventLabel(eventType: string): string {
  switch (eventType) {
    case "swap":
      return "Swapped meal"
    case "select_alternative":
      return "Selected alternative"
    case "regenerate":
      return "Regenerated"
    case "substitute":
      return "Substituted ingredient"
    case "rate":
      return "Rated recipe"
    default:
      return eventType
  }
}

export function ModerationQueueClient({ userEmail }: ModerationQueueClientProps) {
  const [queue, setQueue] = useState<ModerationQueueResponse | null>(null)
  const [isQueueLoading, setIsQueueLoading] = useState(true)
  const [queueError, setQueueError] = useState<string | null>(null)
  const [busyKey, setBusyKey] = useState<string | null>(null)
  const [actionError, setActionError] = useState<string | null>(null)
  const [actionSuccess, setActionSuccess] = useState<string | null>(null)

  const [feedbackHistory, setFeedbackHistory] =
    useState<NutritionFeedbackHistoryResponse | null>(null)
  const [isHistoryLoading, setIsHistoryLoading] = useState(true)
  const [historyError, setHistoryError] = useState<string | null>(null)

  const loadModerationQueue = useCallback(async () => {
    setIsQueueLoading(true)
    setQueueError(null)
    try {
      const response = await axios.get<unknown>("/api/nutrition/moderation/queue", {
        withCredentials: true,
      })
      const parsed = moderationQueueResponseSchema.safeParse(response.data)
      if (!parsed.success) {
        setQueueError("Received an unexpected moderation queue from the server.")
        return
      }
      setQueue(parsed.data)
    } catch (error: unknown) {
      setQueueError(
        resolveModerationErrorMessage(error, "Unable to load the moderation queue right now.")
      )
    } finally {
      setIsQueueLoading(false)
    }
  }, [])

  const loadFeedbackHistory = useCallback(async () => {
    setIsHistoryLoading(true)
    setHistoryError(null)
    try {
      const response = await axios.get<unknown>("/api/nutrition/feedback-history", {
        withCredentials: true,
      })
      const parsed = nutritionFeedbackHistoryResponseSchema.safeParse(response.data)
      if (!parsed.success) {
        setHistoryError("Received an unexpected preference history from the server.")
        return
      }
      setFeedbackHistory(parsed.data)
    } catch (error: unknown) {
      setHistoryError(
        resolveModerationErrorMessage(error, "Unable to load your preference history right now.")
      )
    } finally {
      setIsHistoryLoading(false)
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    Promise.all([
      axios.get<unknown>("/api/nutrition/moderation/queue", { withCredentials: true }),
      axios.get<unknown>("/api/nutrition/feedback-history", { withCredentials: true }),
    ])
      .then(([queueResponse, historyResponse]) => {
        if (cancelled) {
          return
        }
        const parsedQueue = moderationQueueResponseSchema.safeParse(queueResponse.data)
        if (parsedQueue.success) {
          setQueue(parsedQueue.data)
          setQueueError(null)
        } else {
          setQueueError("Received an unexpected moderation queue from the server.")
        }
        const parsedHistory = nutritionFeedbackHistoryResponseSchema.safeParse(
          historyResponse.data
        )
        if (parsedHistory.success) {
          setFeedbackHistory(parsedHistory.data)
          setHistoryError(null)
        } else {
          setHistoryError("Received an unexpected preference history from the server.")
        }
      })
      .catch((error: unknown) => {
        if (cancelled) {
          return
        }
        const message = resolveModerationErrorMessage(
          error,
          "Unable to load moderation data right now."
        )
        setQueueError(message)
        setHistoryError(message)
      })
      .finally(() => {
        if (!cancelled) {
          setIsQueueLoading(false)
          setIsHistoryLoading(false)
        }
      })
    return () => {
      cancelled = true
    }
  }, [])

  async function applyModerationAction(
    entityType: ModerationEntityType,
    entityId: string,
    action: ModerationAction,
    verify: boolean
  ) {
    const validated = moderateEntityRequestSchema.safeParse({ action, verify })
    if (!validated.success) {
      setActionError(validated.error.issues[0]?.message ?? "Invalid moderation action.")
      return
    }

    const actionKey = `${entityType}-${entityId}-${action}-${verify ? "verify" : "standard"}`
    setBusyKey(actionKey)
    setActionError(null)
    setActionSuccess(null)
    try {
      await axios.post<unknown>(
        `/api/nutrition/moderation/${entityType}/${entityId}`,
        validated.data,
        { withCredentials: true }
      )
      setActionSuccess(
        action === "approve"
          ? verify
            ? "Recipe approved and verified."
            : "Item approved."
          : "Item rejected."
      )
      await loadModerationQueue()
    } catch (error: unknown) {
      setActionError(
        resolveModerationErrorMessage(error, "Unable to apply this moderation action right now.")
      )
    } finally {
      setBusyKey(null)
    }
  }

  const pendingReviews = queue?.pendingReviews ?? []
  const pendingRecipes = queue?.pendingRecipes ?? []

  return (
    <AuthenticatedAppShell
      pageTitle="Community & Reviews"
      pageSubtitle="Review community submissions and see how your past preferences shape future AI plans."
      userEmail={userEmail}
      headerActions={
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => void loadModerationQueue()}
        >
          <RefreshCw className="size-3.5" aria-hidden="true" />
          <span className="hidden sm:inline">Refresh Queue</span>
        </Button>
      }
    >
      {actionError && (
          <div className="flex items-center gap-2 rounded-xl border border-destructive/40 bg-destructive/10 px-4 py-3 text-sm text-destructive">
            <AlertCircle className="size-4 shrink-0" />
            <span>{actionError}</span>
          </div>
        )}
        {actionSuccess && (
          <div className="flex items-center gap-2 rounded-xl border border-emerald-500/40 bg-emerald-500/10 px-4 py-3 text-sm text-emerald-700 dark:text-emerald-300">
            <CheckCircle2 className="size-4 shrink-0" />
            <span>{actionSuccess}</span>
          </div>
        )}

        <div className="grid grid-cols-1 gap-6 lg:grid-cols-3">
          <div className="flex flex-col gap-6 lg:col-span-2">
            <section className="rounded-2xl border border-border/80 bg-card p-5 shadow-sm">
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/60 pb-3">
                <h2 className="text-xl font-bold tracking-tight text-balance text-foreground">
                  Moderation Queue
                </h2>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => void loadModerationQueue()}
                >
                  <RefreshCw className="size-3.5" />
                  Refresh
                </Button>
              </div>
              <p className="mt-3 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                Approved and verified recipes are boosted in AI recommendations, so your review
                helps surface trusted options for everyone.
              </p>

              {isQueueLoading && !queue ? (
                <div className="mt-4 flex min-h-28 items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/30 text-sm text-muted-foreground">
                  <Loader2 className="size-4 animate-spin" />
                  <span>Loading moderation queue...</span>
                </div>
              ) : queueError ? (
                <div className="mt-4 flex flex-col items-center justify-center gap-2 rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-center">
                  <p className="inline-flex items-center gap-1.5 text-sm text-destructive">
                    <AlertCircle className="size-4 shrink-0" />
                    {queueError}
                  </p>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => void loadModerationQueue()}
                  >
                    Try Again
                  </Button>
                </div>
              ) : (
                <div className="mt-4 flex flex-col gap-5">
                  <div>
                    <h3 className="text-base font-semibold text-balance text-foreground">
                      Pending reviews ({pendingReviews.length})
                    </h3>
                    {pendingReviews.length === 0 ? (
                      <p className="mt-2 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                        No reviews are waiting for moderation.
                      </p>
                    ) : (
                      <ul className="mt-2 flex flex-col gap-2.5">
                        {pendingReviews.map((review) => (
                          <li
                            key={review.id}
                            className="rounded-xl border border-border/70 bg-background/60 p-3"
                          >
                            <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                              <span className="inline-flex items-center gap-1 font-medium text-foreground">
                                <Star className="size-3.5 fill-amber-400 text-amber-400" />
                                {review.rating}/5
                              </span>
                              <span aria-hidden="true">&middot;</span>
                              <span>Recipe {review.recipeId}</span>
                              <span aria-hidden="true">&middot;</span>
                              <span>{formatEventDate(review.createdAt)}</span>
                            </div>
                            {review.comment.trim().length > 0 && (
                              <p className="mt-1.5 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">{review.comment}</p>
                            )}
                            <div className="mt-2 flex flex-wrap gap-2">
                              <Button
                                type="button"
                                size="sm"
                                disabled={busyKey !== null}
                                onClick={() =>
                                  void applyModerationAction("review", review.id, "approve", false)
                                }
                              >
                                {busyKey === `review-${review.id}-approve-standard` ? (
                                  <Loader2 className="size-3.5 animate-spin" />
                                ) : (
                                  <CheckCircle2 className="size-3.5" />
                                )}
                                Approve
                              </Button>
                              <Button
                                type="button"
                                variant="destructive"
                                size="sm"
                                disabled={busyKey !== null}
                                onClick={() =>
                                  void applyModerationAction("review", review.id, "reject", false)
                                }
                              >
                                <XCircle className="size-3.5" />
                                Reject
                              </Button>
                            </div>
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>

                  <div>
                    <h3 className="text-base font-semibold text-balance text-foreground">
                      Pending recipes ({pendingRecipes.length})
                    </h3>
                    {pendingRecipes.length === 0 ? (
                      <p className="mt-2 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                        No recipes are waiting for moderation.
                      </p>
                    ) : (
                      <ul className="mt-2 flex flex-col gap-2.5">
                        {pendingRecipes.map((recipe) => (
                          <li
                            key={recipe.id}
                            className="rounded-xl border border-border/70 bg-background/60 p-3"
                          >
                            <div className="flex flex-wrap items-center justify-between gap-2">
                              <span className="text-sm font-semibold text-foreground">
                                {recipe.title}
                              </span>
                              <span className="inline-flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
                                <span className="rounded-full border border-border bg-muted/60 px-2 py-0.5 capitalize">
                                  {recipe.moderationStatus ?? "pending"}
                                </span>
                                {recipe.isVerified && (
                                  <span className="inline-flex items-center gap-1 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-2 py-0.5 text-emerald-700 dark:text-emerald-300">
                                    <BadgeCheck className="size-3" />
                                    Verified
                                  </span>
                                )}
                              </span>
                            </div>
                            <p className="mt-1 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                              <span className="capitalize">{recipe.cuisine}</span> &middot;{" "}
                              <span className="capitalize">{recipe.meal}</span>
                              {recipe.summary && ` · ${recipe.summary}`}
                            </p>
                            <div className="mt-2 flex flex-wrap gap-2">
                              <Button
                                type="button"
                                size="sm"
                                disabled={busyKey !== null}
                                onClick={() =>
                                  void applyModerationAction("recipe", recipe.id, "approve", false)
                                }
                              >
                                {busyKey === `recipe-${recipe.id}-approve-standard` ? (
                                  <Loader2 className="size-3.5 animate-spin" />
                                ) : (
                                  <CheckCircle2 className="size-3.5" />
                                )}
                                Approve
                              </Button>
                              <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                disabled={busyKey !== null}
                                onClick={() =>
                                  void applyModerationAction("recipe", recipe.id, "approve", true)
                                }
                              >
                                {busyKey === `recipe-${recipe.id}-approve-verify` ? (
                                  <Loader2 className="size-3.5 animate-spin" />
                                ) : (
                                  <BadgeCheck className="size-3.5" />
                                )}
                                Verify
                              </Button>
                              <Button
                                type="button"
                                variant="destructive"
                                size="sm"
                                disabled={busyKey !== null}
                                onClick={() =>
                                  void applyModerationAction("recipe", recipe.id, "reject", false)
                                }
                              >
                                <XCircle className="size-3.5" />
                                Reject
                              </Button>
                            </div>
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>
                </div>
              )}
            </section>
          </div>

          <aside className="lg:col-span-1">
            <section className="rounded-2xl border border-border/80 bg-card p-5 shadow-sm">
              <div className="flex items-center gap-2.5 border-b border-border/60 pb-3">
                <span className="rounded-lg bg-primary/10 p-1.5 text-primary">
                  <History className="size-4" />
                </span>
                <h2 className="text-xl font-bold tracking-tight text-balance text-foreground">
                  Preference History
                </h2>
              </div>
              <p className="mt-3 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                Your swaps, ingredient substitutions, and recipe ratings personalize future AI meal
                plans.
              </p>

              {isHistoryLoading && !feedbackHistory ? (
                <div className="mt-4 flex min-h-24 items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/30 text-sm text-muted-foreground">
                  <Loader2 className="size-4 animate-spin" />
                  <span>Loading history...</span>
                </div>
              ) : historyError ? (
                <div className="mt-4 flex flex-col items-center justify-center gap-2 rounded-xl border border-destructive/30 bg-destructive/5 p-3 text-center">
                  <p className="inline-flex items-center gap-1.5 text-sm text-destructive">
                    <AlertCircle className="size-4 shrink-0" />
                    {historyError}
                  </p>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => void loadFeedbackHistory()}
                  >
                    Try Again
                  </Button>
                </div>
              ) : (
                <div className="mt-4 flex flex-col gap-3">
                  <p className="max-w-[65ch] rounded-lg border border-primary/20 bg-primary/5 p-3 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                    {feedbackHistory?.summary?.trim()
                      ? feedbackHistory.summary
                      : "No preference history yet — your swaps, ratings, and regenerations will appear here and inform future AI meal plans."}
                  </p>
                  {(feedbackHistory?.events ?? []).length > 0 && (
                    <ul className="flex flex-col gap-2">
                      {(feedbackHistory?.events ?? []).slice(0, 12).map((event) => (
                        <li
                          key={event.id}
                          className="rounded-lg border border-border/70 bg-background/60 p-2.5"
                        >
                          <div className="flex items-center justify-between gap-2 text-xs">
                            <span className="font-medium text-foreground">
                              {formatFeedbackEventLabel(event.eventType)}
                            </span>
                            <span className="text-muted-foreground">
                              {formatEventDate(event.createdAt)}
                            </span>
                          </div>
                          <p className="mt-1 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                            {event.entityId || "—"}
                            {event.summary ? ` · ${event.summary}` : ""}
                          </p>
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              )}
            </section>
          </aside>
        </div>
    </AuthenticatedAppShell>
  )
}
