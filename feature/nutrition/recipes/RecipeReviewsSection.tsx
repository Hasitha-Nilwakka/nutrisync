// Q4 Community reviews section for a recipe detail page. Loads GET /api/nutrition/recipes/{id}/reviews
// (verified badge, average rating, review count, community reviews) and submits 1..5 ratings plus an
// optional comment via POST /api/nutrition/recipes/{id}/reviews.
"use client"

import { useCallback, useEffect, useState, type FormEvent } from "react"
import axios from "axios"
import {
  AlertCircle,
  BadgeCheck,
  Loader2,
  MessageSquare,
  Send,
  Star,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { Textarea } from "@/components/ui/textarea"
import {
  createRecipeReviewRequestSchema,
  createRecipeReviewResponseSchema,
  recipeReviewsResponseSchema,
  type RecipeReview,
  type RecipeReviewsResponse,
} from "@/lib/schemas/nutritionQualitySchema"

export interface RecipeReviewsSectionProps {
  recipeId: string
}

function resolveReviewErrorMessage(error: unknown, fallbackMessage: string): string {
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

function formatReviewDate(rawDate: string): string {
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

function StarRatingDisplay({ rating }: { rating: number }) {
  const roundedRating = Math.round(rating)
  return (
    <span className="inline-flex items-center gap-0.5" aria-label={`${rating} out of 5 stars`}>
      {[1, 2, 3, 4, 5].map((value) => (
        <Star
          key={value}
          className={`size-3.5 ${
            value <= roundedRating
              ? "fill-amber-400 text-amber-400"
              : "text-muted-foreground/40"
          }`}
        />
      ))}
    </span>
  )
}

export function RecipeReviewsSection({ recipeId }: RecipeReviewsSectionProps) {
  const [reviewsData, setReviewsData] = useState<RecipeReviewsResponse | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)

  const [selectedRating, setSelectedRating] = useState(0)
  const [commentDraft, setCommentDraft] = useState("")
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState<string | null>(null)
  const [submitSuccess, setSubmitSuccess] = useState<string | null>(null)

  const applyReviewsPayload = useCallback((rawPayload: unknown) => {
    const parsed = recipeReviewsResponseSchema.safeParse(rawPayload)
    if (!parsed.success) {
      setLoadError("Received an unexpected reviews response from the server.")
      return
    }
    setReviewsData(parsed.data)
    setLoadError(null)
  }, [])

  const loadReviews = useCallback(async () => {
    setIsLoading(true)
    setLoadError(null)
    try {
      const response = await axios.get<unknown>(
        `/api/nutrition/recipes/${recipeId}/reviews`,
        { withCredentials: true }
      )
      applyReviewsPayload(response.data)
    } catch (error: unknown) {
      setLoadError(resolveReviewErrorMessage(error, "Unable to load reviews right now."))
    } finally {
      setIsLoading(false)
    }
  }, [recipeId, applyReviewsPayload])

  useEffect(() => {
    let cancelled = false
    axios
      .get<unknown>(`/api/nutrition/recipes/${recipeId}/reviews`, { withCredentials: true })
      .then((response) => {
        if (!cancelled) {
          applyReviewsPayload(response.data)
        }
      })
      .catch((error: unknown) => {
        if (!cancelled) {
          setLoadError(resolveReviewErrorMessage(error, "Unable to load reviews right now."))
        }
      })
      .finally(() => {
        if (!cancelled) {
          setIsLoading(false)
        }
      })
    return () => {
      cancelled = true
    }
  }, [recipeId, applyReviewsPayload])

  async function handleSubmitReview(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setSubmitError(null)
    setSubmitSuccess(null)

    const validated = createRecipeReviewRequestSchema.safeParse({
      rating: selectedRating,
      comment: commentDraft,
    })
    if (!validated.success) {
      setSubmitError(validated.error.issues[0]?.message ?? "Please select a 1-5 star rating.")
      return
    }

    setIsSubmitting(true)
    try {
      const response = await axios.post<unknown>(
        `/api/nutrition/recipes/${recipeId}/reviews`,
        validated.data,
        { withCredentials: true }
      )
      const parsed = createRecipeReviewResponseSchema.safeParse(response.data)
      if (!parsed.success) {
        setSubmitError("Received an unexpected review response from the server.")
        return
      }
      setReviewsData((previous) => ({
        reviews: [
          parsed.data.review,
          ...(previous?.reviews ?? []).filter(
            (review) => review.userId !== parsed.data.review.userId
          ),
        ],
        averageRating: parsed.data.averageRating,
        reviewCount: parsed.data.reviewCount,
        isVerified: previous?.isVerified ?? false,
      }))
      setSelectedRating(0)
      setCommentDraft("")
      setSubmitSuccess(
        parsed.data.review.moderationStatus === "pending"
          ? "Thanks! Your review was submitted and is awaiting moderation."
          : "Thanks! Your rating was saved."
      )
      await loadReviews()
    } catch (error: unknown) {
      setSubmitError(resolveReviewErrorMessage(error, "Unable to submit your review right now."))
    } finally {
      setIsSubmitting(false)
    }
  }

  const reviews: RecipeReview[] = reviewsData?.reviews ?? []
  const averageRating = reviewsData?.averageRating ?? 0

  return (
    <section className="rounded-2xl border border-border/80 bg-card p-6 shadow-sm">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2.5">
          <span className="rounded-lg bg-primary/10 p-1.5 text-primary">
            <MessageSquare className="size-4" />
          </span>
          <h2 className="text-xl font-bold tracking-tight text-balance text-foreground">Community Reviews</h2>
        </div>
        {reviewsData?.isVerified && (
          <span className="inline-flex min-h-7 items-center gap-1.5 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-3 py-1 text-xs font-semibold text-emerald-700 dark:text-emerald-300">
            <BadgeCheck className="size-3.5" />
            Verified Recipe
          </span>
        )}
      </div>

      {isLoading && !reviewsData ? (
        <div className="mt-4 flex min-h-24 items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/30 text-sm text-muted-foreground">
          <Loader2 className="size-4 animate-spin" />
          <span>Loading community reviews...</span>
        </div>
      ) : loadError ? (
        <div className="mt-4 flex flex-col items-center justify-center gap-2 rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-center">
          <p className="inline-flex items-center gap-1.5 text-sm text-destructive">
            <AlertCircle className="size-4 shrink-0" />
            {loadError}
          </p>
          <Button type="button" variant="outline" size="sm" onClick={() => void loadReviews()}>
            Try Again
          </Button>
        </div>
      ) : (
        <div className="mt-4 flex flex-col gap-5">
          <div className="flex flex-wrap items-center gap-3 rounded-xl border border-border/70 bg-muted/30 px-4 py-3">
            <span className="text-2xl font-bold text-foreground">
              {averageRating > 0 ? averageRating.toFixed(1) : "—"}
            </span>
            <StarRatingDisplay rating={averageRating} />
            <span className="text-xs text-muted-foreground">
              {reviewsData?.reviewCount ?? 0} review
              {(reviewsData?.reviewCount ?? 0) === 1 ? "" : "s"}
            </span>
          </div>

          <form className="flex flex-col gap-3" onSubmit={handleSubmitReview} noValidate>
            <p className="text-base font-semibold text-balance text-foreground">Rate this recipe</p>
            <div className="flex items-center gap-1" role="radiogroup" aria-label="Recipe rating">
              {[1, 2, 3, 4, 5].map((value) => (
                <button
                  key={value}
                  type="button"
                  role="radio"
                  aria-checked={selectedRating === value}
                  aria-label={`${value} star${value === 1 ? "" : "s"}`}
                  onClick={() => setSelectedRating(value)}
                  className="rounded-md p-0.5 transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-ring"
                >
                  <Star
                    className={`size-5 ${
                      value <= selectedRating
                        ? "fill-amber-400 text-amber-400"
                        : "text-muted-foreground/40"
                    }`}
                  />
                </button>
              ))}
              <span className="ml-2 text-xs text-muted-foreground">
                {selectedRating > 0 ? `${selectedRating}/5` : "Select a rating"}
              </span>
            </div>
            <Textarea
              value={commentDraft}
              maxLength={2000}
              placeholder="Share your thoughts about this recipe (optional)..."
              aria-label="Review comment"
              onChange={(event) => setCommentDraft(event.target.value)}
            />
            {submitError && (
              <p className="inline-flex items-center gap-1.5 text-sm text-destructive">
                <AlertCircle className="size-4 shrink-0" />
                {submitError}
              </p>
            )}
            {submitSuccess && (
              <p className="text-sm text-emerald-700 dark:text-emerald-300">{submitSuccess}</p>
            )}
            <div className="flex justify-end">
              <Button type="submit" size="sm" disabled={isSubmitting || selectedRating < 1}>
                {isSubmitting ? (
                  <Loader2 className="size-3.5 animate-spin" />
                ) : (
                  <Send className="size-3.5" />
                )}
                {isSubmitting ? "Submitting..." : "Submit Review"}
              </Button>
            </div>
          </form>

          {reviews.length === 0 ? (
            <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
              No community reviews yet. Be the first to rate this recipe.
            </p>
          ) : (
            <ul className="flex flex-col gap-3">
              {reviews.map((review) => (
                <li
                  key={review.id}
                  className="rounded-xl border border-border/70 bg-background/60 p-3"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <StarRatingDisplay rating={review.rating} />
                    <span className="inline-flex items-center gap-2 text-xs text-muted-foreground">
                      {review.moderationStatus === "pending" && (
                        <span className="rounded-full border border-amber-500/40 bg-amber-500/10 px-2 py-0.5 text-amber-700 dark:text-amber-300">
                          Pending moderation
                        </span>
                      )}
                      {formatReviewDate(review.createdAt)}
                    </span>
                  </div>
                  {review.comment.trim().length > 0 && (
                    <p className="mt-2 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
                      {review.comment}
                    </p>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </section>
  )
}
