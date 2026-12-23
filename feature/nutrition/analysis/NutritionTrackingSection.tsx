// NutritionTrackingSection combines the daily macro breakdown pie chart (per-day and per-meal
// selector + macro progress bars) with the weekly/monthly calorie deficit/surplus trend chart.
"use client"

import { useCallback, useEffect, useState } from "react"
import axios from "axios"
import { BarChart3, Loader2 } from "lucide-react"

import { Button } from "@/components/ui/button"
import { CalorieDeficitTrendChart } from "@/feature/nutrition/analysis/CalorieDeficitTrendChart"
import { MacroBreakdownPieChart } from "@/feature/nutrition/analysis/MacroBreakdownPieChart"
import { MicronutrientsRdaCard } from "@/feature/nutrition/analysis/MicronutrientsRdaCard"
import {
  type DailyNutritionAnalysis,
  dailyNutritionAnalysisSchema,
} from "@/lib/schemas/nutritionAnalysisSchema"

// Returns today's UTC date formatted as ISO 8601 YYYY-MM-DD.
function getTodayUTCDateString(): string {
  return new Date().toISOString().slice(0, 10)
}

// Fetches and Zod-validates today's daily nutrition analysis from the Go API rewrite.
async function requestDailyNutritionAnalysis(): Promise<DailyNutritionAnalysis> {
  const response = await axios.get<unknown>("/api/nutrition/analysis/daily", {
    params: { date: getTodayUTCDateString() },
    withCredentials: true,
  })
  const parsed = dailyNutritionAnalysisSchema.safeParse(response.data)
  if (!parsed.success) {
    throw new Error("Received an unexpected daily nutrition response.")
  }
  return parsed.data
}

// Extracts a user-safe error message from a failed daily nutrition request.
function resolveDailyNutritionErrorMessage(error: unknown): string {
  if (error instanceof Error && error.message.startsWith("Received an unexpected")) {
    return error.message
  }
  return axios.isAxiosError(error) && typeof error.response?.data?.message === "string"
    ? error.response.data.message
    : "Unable to load your nutrition tracking data right now."
}

interface NutritionTrackingSectionProps {
  refreshKey?: number
}

export function NutritionTrackingSection({ refreshKey = 0 }: NutritionTrackingSectionProps) {
  const [daily, setDaily] = useState<DailyNutritionAnalysis | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)

  const loadDailyAnalysis = useCallback(async () => {
    setIsLoading(true)
    setErrorMessage(null)
    try {
      const analysis = await requestDailyNutritionAnalysis()
      setDaily(analysis)
    } catch (error) {
      setErrorMessage(resolveDailyNutritionErrorMessage(error))
      setDaily(null)
    } finally {
      setIsLoading(false)
    }
  }, [])

  useEffect(() => {
    let cancelled = false

    requestDailyNutritionAnalysis()
      .then((analysis) => {
        if (!cancelled) {
          setDaily(analysis)
          setErrorMessage(null)
        }
      })
      .catch((error: unknown) => {
        if (!cancelled) {
          setErrorMessage(resolveDailyNutritionErrorMessage(error))
          setDaily(null)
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
  }, [refreshKey])

  return (
    <section className="flex flex-col gap-4 rounded-2xl border border-border/80 bg-card p-6 shadow-sm">
      <div className="flex items-center gap-2.5">
        <span className="rounded-lg bg-primary/10 p-1.5 text-primary">
          <BarChart3 className="size-4" />
        </span>
        <h2 className="text-xl font-bold tracking-tight text-balance">Nutrition Tracking</h2>
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        {isLoading && !daily ? (
          <div className="flex min-h-72 items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/30 text-sm text-muted-foreground">
            <Loader2 className="size-4 animate-spin" />
            <span>Loading macro breakdown...</span>
          </div>
        ) : errorMessage ? (
          <div className="flex min-h-72 flex-col items-center justify-center gap-2 rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-center">
            <p className="text-sm text-destructive">{errorMessage}</p>
            <Button type="button" variant="outline" size="sm" onClick={() => void loadDailyAnalysis()}>
              Try Again
            </Button>
          </div>
        ) : daily ? (
          <MacroBreakdownPieChart daily={daily} />
        ) : null}

        <CalorieDeficitTrendChart refreshKey={refreshKey} />
      </div>

      <MicronutrientsRdaCard refreshKey={refreshKey} />
    </section>
  )
}
