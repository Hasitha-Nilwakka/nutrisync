// MacroBreakdownPieChart renders an interactive Recharts v3 pie chart of Protein (4 kcal/g),
// Carbs (4 kcal/g), and Fats (9 kcal/g) that can toggle between the daily total and each
// individual logged meal, alongside macro progress bars in grams and % of daily target.
"use client"

import { useMemo, useState, type ReactNode } from "react"
import { Cell, Legend, Pie, PieChart, ResponsiveContainer, Tooltip } from "recharts"
import type { TooltipContentProps } from "recharts"

import type { DailyNutritionAnalysis, NutritionTargets } from "@/lib/schemas/nutritionAnalysisSchema"

const PROTEIN_KCAL_PER_GRAM = 4
const CARBS_KCAL_PER_GRAM = 4
const FATS_KCAL_PER_GRAM = 9

const MACRO_COLORS = {
  protein: "#0ea5e9",
  carbs: "#f59e0b",
  fats: "#f43f5e",
} as const

interface MacroSlice {
  name: string
  value: number
  grams: number
  percentOfTarget: number
  fill: string
}

interface MacroProgressItem {
  key: "protein" | "carbs" | "fats"
  label: string
  grams: number
  target: number
  percentOfTarget: number
  colorClass: string
}

export interface MacroBreakdownPieChartProps {
  daily: DailyNutritionAnalysis
}

// Computes the percentage of a daily macro target, returning 0 when the target is not positive.
function computePercentOfTarget(grams: number, targetGrams: number): number {
  if (!Number.isFinite(targetGrams) || targetGrams <= 0) {
    return 0
  }
  return Math.round((grams / targetGrams) * 1000) / 10
}

// Builds chart slices for one selection from its macro grams and daily targets.
function buildMacroSlices(
  grams: { protein: number; carbs: number; fats: number },
  targets: NutritionTargets
): MacroSlice[] {
  return [
    {
      name: "Protein",
      value: grams.protein * PROTEIN_KCAL_PER_GRAM,
      grams: Math.round(grams.protein * 10) / 10,
      percentOfTarget: computePercentOfTarget(grams.protein, targets.protein),
      fill: MACRO_COLORS.protein,
    },
    {
      name: "Carbs",
      value: grams.carbs * CARBS_KCAL_PER_GRAM,
      grams: Math.round(grams.carbs * 10) / 10,
      percentOfTarget: computePercentOfTarget(grams.carbs, targets.carbs),
      fill: MACRO_COLORS.carbs,
    },
    {
      name: "Fats",
      value: grams.fats * FATS_KCAL_PER_GRAM,
      grams: Math.round(grams.fats * 10) / 10,
      percentOfTarget: computePercentOfTarget(grams.fats, targets.fats),
      fill: MACRO_COLORS.fats,
    },
  ]
}

// Renders a compact HTML tooltip showing grams, % of daily target, and kcal for a slice.
function renderMacroTooltip(props: TooltipContentProps): ReactNode {
  if (!props.active || !props.payload || props.payload.length === 0) {
    return null
  }
  const slice = props.payload[0]?.payload as MacroSlice | undefined
  if (!slice) {
    return null
  }
  return (
    <div className="rounded-lg border border-border bg-popover px-3 py-2 text-xs shadow-md">
      <p className="font-semibold text-popover-foreground">{slice.name}</p>
      <p className="text-muted-foreground">
        {slice.grams} g &middot; {slice.percentOfTarget}% of daily target &middot;{" "}
        {Math.round(slice.value)} kcal
      </p>
    </div>
  )
}

export function MacroBreakdownPieChart({ daily }: MacroBreakdownPieChartProps) {
  const [selectedMealId, setSelectedMealId] = useState<string>("daily")

  const selectedMeal = useMemo(
    () => daily.meals.find((meal) => meal.id === selectedMealId) ?? null,
    [daily.meals, selectedMealId]
  )

  const activeGrams = useMemo(
    () =>
      selectedMeal
        ? { protein: selectedMeal.protein, carbs: selectedMeal.carbs, fats: selectedMeal.fats }
        : { protein: daily.totals.protein, carbs: daily.totals.carbs, fats: daily.totals.fats },
    [daily.totals, selectedMeal]
  )

  const slices = useMemo(
    () => buildMacroSlices(activeGrams, daily.targets).filter((slice) => slice.value > 0),
    [activeGrams, daily.targets]
  )

  const progressItems = useMemo<MacroProgressItem[]>(
    () => [
      {
        key: "protein",
        label: "Protein",
        grams: Math.round(activeGrams.protein * 10) / 10,
        target: daily.targets.protein,
        percentOfTarget: computePercentOfTarget(activeGrams.protein, daily.targets.protein),
        colorClass: "bg-sky-500",
      },
      {
        key: "carbs",
        label: "Carbs",
        grams: Math.round(activeGrams.carbs * 10) / 10,
        target: daily.targets.carbs,
        percentOfTarget: computePercentOfTarget(activeGrams.carbs, daily.targets.carbs),
        colorClass: "bg-amber-500",
      },
      {
        key: "fats",
        label: "Fats",
        grams: Math.round(activeGrams.fats * 10) / 10,
        target: daily.targets.fats,
        percentOfTarget: computePercentOfTarget(activeGrams.fats, daily.targets.fats),
        colorClass: "bg-rose-500",
      },
    ],
    [activeGrams, daily.targets]
  )

  return (
    <div className="flex flex-col gap-4 rounded-xl border border-border/80 bg-card p-4">
      <div>
        <h3 className="text-base font-semibold text-balance">Macro Breakdown</h3>
        <p className="mt-1 text-xs text-muted-foreground">
          Protein 4 kcal/g &middot; Carbs 4 kcal/g &middot; Fats 9 kcal/g
        </p>
      </div>

      <div className="flex flex-wrap gap-2" role="group" aria-label="Select macro breakdown scope">
        <button
          type="button"
          onClick={() => setSelectedMealId("daily")}
          className={`inline-flex min-h-7 items-center rounded-full border px-3 py-1 text-sm font-medium transition-colors ${
            selectedMealId === "daily"
              ? "border-primary bg-primary text-primary-foreground"
              : "border-border bg-background text-muted-foreground hover:text-foreground"
          }`}
        >
          Daily Total
        </button>
        {daily.meals.map((meal) => (
          <button
            key={meal.id}
            type="button"
            onClick={() => setSelectedMealId(meal.id)}
            className={`inline-flex min-h-7 max-w-40 items-center truncate rounded-full border px-3 py-1 text-sm font-medium transition-colors ${
              selectedMealId === meal.id
                ? "border-primary bg-primary text-primary-foreground"
                : "border-border bg-background text-muted-foreground hover:text-foreground"
            }`}
          >
            {meal.title || meal.mealType}
          </button>
        ))}
      </div>

      {slices.length === 0 ? (
        <div className="flex min-h-48 flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/30 p-4 text-center">
          <p className="text-sm font-semibold text-foreground">No macronutrient data</p>
          <p className="max-w-[65ch] text-sm leading-relaxed text-foreground/90 text-pretty break-words">
            Log a meal with protein, carbs, or fats to visualize your macro breakdown.
          </p>
        </div>
      ) : (
        <div
          className="h-52 w-full"
          role="img"
          aria-label={`Macronutrient pie chart for ${selectedMeal ? selectedMeal.title : "daily total"}`}
        >
          <ResponsiveContainer width="100%" height="100%">
            <PieChart>
              <Pie
                data={slices}
                dataKey="value"
                nameKey="name"
                innerRadius="55%"
                outerRadius="85%"
                paddingAngle={2}
                strokeWidth={1}
              >
                {slices.map((slice) => (
                  <Cell key={slice.name} fill={slice.fill} />
                ))}
              </Pie>
              <Tooltip content={renderMacroTooltip} />
              <Legend verticalAlign="bottom" height={28} />
            </PieChart>
          </ResponsiveContainer>
        </div>
      )}

      <div className="space-y-3">
        {progressItems.map((item) => {
          const barWidth = Math.max(0, Math.min(100, item.percentOfTarget))
          return (
            <div key={item.key}>
              <div className="mb-1 flex items-center justify-between gap-2">
                <span className="text-sm font-medium text-foreground">{item.label}</span>
                <span className="text-xs text-muted-foreground tabular-nums">
                  {item.grams} g / {Math.round(item.target * 10) / 10} g &middot;{" "}
                  {item.percentOfTarget}%
                </span>
              </div>
              <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                <div
                  className={`h-full rounded-full transition-all ${item.colorClass}`}
                  style={{ width: `${barWidth}%` }}
                />
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}
