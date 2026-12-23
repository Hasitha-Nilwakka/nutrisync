// Interactive per-serving macro pie chart built on recharts v3. Visualizes Protein (4 kcal/g),
// Carbs (4 kcal/g), and Fats (9 kcal/g) as shares of total macro calories, with a clean
// zero-calorie fallback so it never crashes for recipes with no macros.
"use client"

import { useMemo, type ReactNode } from "react"
import { Cell, Legend, Pie, PieChart, ResponsiveContainer, Tooltip } from "recharts"
import type { TooltipContentProps } from "recharts"

import { type NutritionValues } from "@/lib/schemas/nutritionRecipeSchema"

const PROTEIN_KCAL_PER_GRAM = 4
const CARBS_KCAL_PER_GRAM = 4
const FATS_KCAL_PER_GRAM = 9

const MACRO_COLORS = {
  protein: "#0ea5e9", // sky-500
  carbs: "#f59e0b", // amber-500
  fats: "#f43f5e", // rose-500
} as const

interface MacroSlice {
  name: string
  value: number
  grams: number
  fill: string
}

export interface RecipeMacroPieChartProps {
  nutrition: NutritionValues
}

// Renders a compact HTML tooltip showing grams and kcal for the hovered macro slice.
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
        {slice.grams} g &middot; {Math.round(slice.value)} kcal
      </p>
    </div>
  )
}

export function RecipeMacroPieChart({ nutrition }: RecipeMacroPieChartProps) {
  const slices = useMemo<MacroSlice[]>(() => {
    const proteinCalories = nutrition.protein * PROTEIN_KCAL_PER_GRAM
    const carbsCalories = nutrition.carbs * CARBS_KCAL_PER_GRAM
    const fatsCalories = nutrition.fats * FATS_KCAL_PER_GRAM

    return [
      { name: "Protein", value: proteinCalories, grams: nutrition.protein, fill: MACRO_COLORS.protein },
      { name: "Carbs", value: carbsCalories, grams: nutrition.carbs, fill: MACRO_COLORS.carbs },
      { name: "Fats", value: fatsCalories, grams: nutrition.fats, fill: MACRO_COLORS.fats },
    ].filter((slice) => slice.value > 0)
  }, [nutrition])

  if (slices.length === 0) {
    return (
      <div className="flex h-56 flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/30 p-4 text-center">
        <p className="text-sm font-medium text-foreground">No macronutrient data</p>
        <p className="text-xs text-muted-foreground">
          This recipe has no calorie-bearing macros to visualize.
        </p>
      </div>
    )
  }

  return (
    <div className="h-56 w-full" role="img" aria-label="Macronutrient calorie distribution pie chart">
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
          <Legend verticalAlign="bottom" height={32} />
        </PieChart>
      </ResponsiveContainer>
    </div>
  )
}
