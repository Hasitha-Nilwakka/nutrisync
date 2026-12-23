"use client"

import { Activity, CalendarDays, Sparkles, Target, TrendingDown, TrendingUp } from "lucide-react"
import { computeWeightGoalProgress } from "@/lib/dashboardChartHelpers"
import {
  formatWeightForUnit,
  parseRecommendationsJson,
  type ActivityEntryPayload,
  type AIInsightRecordPayload,
  type HealthProfilePayload,
  type WeightEntryPayload,
  type WellnessSnapshotPayload,
} from "@/lib/schemas/dashboardSchema"

interface ProgressComparisonPanelProps {
  healthProfile: HealthProfilePayload | null
  wellnessHistory: WellnessSnapshotPayload[]
  weightHistory: WeightEntryPayload[]
  activityHistory: ActivityEntryPayload[]
  latestInsights: AIInsightRecordPayload | null
}

function entriesBetween<T extends { recordedAt: string }>(entries: T[], from: number, to: number): T[] {
  return entries.filter((entry) => {
    const timestamp = Date.parse(entry.recordedAt)
    return Number.isFinite(timestamp) && timestamp >= from && timestamp < to
  })
}

export function ProgressComparisonPanel({
  healthProfile,
  wellnessHistory,
  weightHistory,
  activityHistory,
  latestInsights,
}: ProgressComparisonPanelProps) {
  if (!healthProfile) return null

  const now = Math.max(
    Date.parse(healthProfile.updatedAt) || 0,
    ...wellnessHistory.map((entry) => Date.parse(entry.recordedAt) || 0),
    ...weightHistory.map((entry) => Date.parse(entry.recordedAt) || 0),
    ...activityHistory.map((entry) => Date.parse(entry.recordedAt) || 0)
  )
  const week = 7 * 24 * 60 * 60 * 1000
  const month = 30 * 24 * 60 * 60 * 1000
  const currentWeek = entriesBetween(activityHistory, now - week, now + 1)
  const previousWeek = entriesBetween(activityHistory, now - 2 * week, now - week)
  const currentMonthScores = entriesBetween(wellnessHistory, now - month, now + 1)
  const previousMonthScores = entriesBetween(wellnessHistory, now - 2 * month, now - month)
  const minutes = (entries: ActivityEntryPayload[]) => entries.reduce((sum, entry) => sum + Math.max(0, entry.durationMinutes || 0), 0)
  const averageScore = (entries: WellnessSnapshotPayload[]) => entries.length === 0 ? null : entries.reduce((sum, entry) => sum + entry.wellnessScore, 0) / entries.length
  const currentScoreAverage = averageScore(currentMonthScores)
  const previousScoreAverage = averageScore(previousMonthScores)
  const wellnessDelta = currentScoreAverage !== null && previousScoreAverage !== null ? currentScoreAverage - previousScoreAverage : 0
  const latestWeight = [...weightHistory].sort((a, b) => Date.parse(b.recordedAt) - Date.parse(a.recordedAt))[0]?.weightKg ?? healthProfile.currentWeightKg
  const goalProgress = computeWeightGoalProgress(healthProfile.baselineWeightKg, latestWeight, healthProfile.targetWeightKg)
  const recommendations = parseRecommendationsJson(latestInsights?.recommendationsJson).slice(0, 2)
  const trendLabel = wellnessDelta > 0.5 ? "Improving" : wellnessDelta < -0.5 ? "Needs attention" : "Stable"
  const TrendIcon = wellnessDelta > 0.5 ? TrendingUp : wellnessDelta < -0.5 ? TrendingDown : Activity
  const trendSummary =
    previousScoreAverage === null
      ? "Overall trend: steady so far — keep logging meals and workouts to compare month-over-month progress."
      : trendLabel === "Improving"
        ? "Overall trend: your wellness score is improving compared to last month."
        : trendLabel === "Needs attention"
          ? "Overall trend: your wellness score dipped compared to last month — review your recent activity or nutrition logs."
          : "Overall trend: your wellness score is steady compared to last month."

  const comparisons = [
    { label: "Weight", current: formatWeightForUnit(latestWeight, healthProfile.preferredWeightUnit), target: formatWeightForUnit(healthProfile.targetWeightKg, healthProfile.preferredWeightUnit) },
    { label: "Activity days", current: `${healthProfile.weeklyActivityDays} days`, target: `${healthProfile.targetWeeklyDays} days` },
    { label: "Activity level", current: healthProfile.activityLevel.replaceAll("_", " "), target: healthProfile.targetActivityLevel.replaceAll("_", " ") },
    { label: "Goal progress", current: `${goalProgress}%`, target: "100%" },
  ]

  return (
    <section className="rounded-2xl border border-border/80 bg-card p-6 shadow-sm" aria-labelledby="comparison-heading">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 id="comparison-heading" className="flex items-center gap-2.5 text-xl font-bold tracking-tight text-balance">
            <span className="rounded-lg bg-primary/10 p-1.5 text-primary">
              <Target className="size-4" />
            </span>
            Progress Comparison
          </h2>
          <p className="mt-1 text-sm text-muted-foreground">Current vs target metrics, period changes, and recommended next actions</p>
        </div>
        <span className="inline-flex min-h-7 items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium"><TrendIcon className="size-3.5" />{trendLabel}</span>
      </div>

      <div className="mt-5 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {comparisons.map((item) => (
          <div key={item.label} className="rounded-lg border p-3">
            <p className="text-xs font-medium text-muted-foreground">{item.label}</p>
            <p className="mt-2 text-sm font-semibold capitalize text-foreground">{item.current}</p>
            <p className="mt-1 text-xs text-muted-foreground">Target: <span className="capitalize">{item.target}</span></p>
          </div>
        ))}
      </div>

      <div className="mt-4 grid gap-4 lg:grid-cols-2">
        <div className="rounded-lg border p-4">
          <h3 className="flex items-center gap-2 text-base font-semibold text-balance"><CalendarDays className="size-4" /> Weekly / Monthly Progress</h3>
          <dl className="mt-3 space-y-3 text-sm leading-relaxed">
            <div className="flex items-center justify-between gap-3"><dt className="text-foreground/90">Activity minutes this week vs last</dt><dd className="font-semibold tabular-nums text-foreground">{minutes(currentWeek)} min vs {minutes(previousWeek)} min</dd></div>
            <div className="flex items-center justify-between gap-3"><dt className="text-foreground/90">Sessions this week vs last</dt><dd className="font-semibold tabular-nums text-foreground">{currentWeek.length} vs {previousWeek.length}</dd></div>
            <div className="flex items-center justify-between gap-3"><dt className="text-foreground/90">Monthly wellness change</dt><dd className="font-semibold tabular-nums text-foreground">{previousScoreAverage === null ? "Baseline month" : `${wellnessDelta > 0 ? "+" : ""}${wellnessDelta.toFixed(1)} pts`}</dd></div>
          </dl>
          <p className="mt-3 max-w-[65ch] border-t pt-3 text-sm leading-relaxed text-foreground/90 text-pretty break-words">{trendSummary}</p>
        </div>

        <div className="rounded-lg border p-4">
          <h3 className="flex items-center gap-2 text-base font-semibold text-balance"><Sparkles className="size-4" /> AI Recommended Next Steps</h3>
          {recommendations.length === 0 ? (
            <p className="mt-3 max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">Generate AI insights to add goal-aligned recommendations to this comparison.</p>
          ) : (
            <ul className="mt-3 space-y-3">
              {recommendations.map((recommendation) => (
                <li key={`${recommendation.title}-${recommendation.action}`} className="text-sm leading-relaxed">
                  <p className="font-semibold text-foreground">{recommendation.title}</p>
                  <p className="mt-1 max-w-[65ch] text-foreground/90 text-pretty break-words">{recommendation.action}</p>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </section>
  )
}
