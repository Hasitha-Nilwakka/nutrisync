"use client"

import { useState } from "react"
import { Minus, TrendingDown, TrendingUp } from "lucide-react"
import type { WellnessSnapshotPayload } from "@/lib/schemas/dashboardSchema"

interface WellnessTrendChartProps {
  snapshots: WellnessSnapshotPayload[]
}

export function WellnessTrendChart({ snapshots }: WellnessTrendChartProps) {
  const [inspectedIndex, setInspectedIndex] = useState<number | null>(null)
  const points = [...snapshots]
    .filter((snapshot) => Number.isFinite(snapshot.wellnessScore) && Number.isFinite(Date.parse(snapshot.recordedAt)))
    .sort((a, b) => Date.parse(a.recordedAt) - Date.parse(b.recordedAt))

  if (points.length === 0) {
    return (
      <div className="flex h-full items-center rounded-lg border bg-muted/10 p-4 text-sm leading-relaxed text-foreground/90 text-pretty break-words">
        Wellness history will appear after your first score recalculation.
      </div>
    )
  }

  const width = 720
  const height = 160
  const padding = { top: 16, right: 16, bottom: 28, left: 36 }
  const chartWidth = width - padding.left - padding.right
  const chartHeight = height - padding.top - padding.bottom
  const minScore = Math.min(...points.map((point) => point.wellnessScore))
  const maxScore = Math.max(...points.map((point) => point.wellnessScore))
  const minimum = Math.max(0, Math.floor(minScore / 10) * 10 - 10)
  const maximum = Math.min(100, Math.ceil(maxScore / 10) * 10 + 10)
  const range = Math.max(10, maximum - minimum)
  const toX = (index: number) => padding.left + (points.length === 1 ? chartWidth / 2 : (index / (points.length - 1)) * chartWidth)
  const toY = (score: number) => padding.top + ((maximum - score) / range) * chartHeight
  const polyline = points.map((point, index) => `${toX(index)},${toY(point.wellnessScore)}`).join(" ")
  const delta = points.length > 1 ? points.at(-1)!.wellnessScore - points[0].wellnessScore : 0
  const TrendIcon = delta > 0.5 ? TrendingUp : delta < -0.5 ? TrendingDown : Minus
  const selected = inspectedIndex === null ? points.at(-1)! : points[inspectedIndex]

  return (
    <div className="flex h-full min-w-0 flex-col justify-between gap-3 overflow-hidden rounded-lg border bg-muted/10 p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-base font-semibold text-balance">Wellness Score Evolution</h3>
          <p className="text-xs text-muted-foreground">Historical recalculations on a 0–100 scale</p>
        </div>
        <div className="flex items-center gap-1.5 text-xs font-medium" aria-label={`Wellness score change ${delta.toFixed(1)} points`}>
          <TrendIcon className="size-3.5" />
          {delta > 0 ? "+" : ""}{delta.toFixed(1)} pts
        </div>
      </div>

      <div className="flex min-w-0 flex-1 items-center">
        <svg
          className="block h-auto w-full max-w-full"
          viewBox={`0 0 ${width} ${height}`}
          role="img"
          aria-label="Wellness score trend over time"
        >
          {[0, 0.5, 1].map((position) => {
            const score = maximum - range * position
            const y = padding.top + chartHeight * position
            return (
              <g key={position}>
                <line x1={padding.left} x2={width - padding.right} y1={y} y2={y} className="stroke-border" strokeDasharray="4 4" />
                <text x={padding.left - 8} y={y + 4} textAnchor="end" className="fill-muted-foreground text-[10px]">{Math.round(score)}</text>
              </g>
            )
          })}
          {points.length > 1 && <polyline points={polyline} fill="none" className="stroke-primary" strokeWidth="3" strokeLinejoin="round" strokeLinecap="round" />}
          {points.map((point, index) => (
            <g key={point.id || `${point.recordedAt}-${index}`}>
              <circle
                cx={toX(index)}
                cy={toY(point.wellnessScore)}
                r={inspectedIndex === index ? 6 : 4}
                className="fill-background stroke-primary cursor-pointer"
                strokeWidth="3"
                tabIndex={0}
                role="button"
                aria-label={`${new Date(point.recordedAt).toLocaleDateString()}: wellness score ${point.wellnessScore.toFixed(1)}`}
                onMouseEnter={() => setInspectedIndex(index)}
                onFocus={() => setInspectedIndex(index)}
                onMouseLeave={() => setInspectedIndex(null)}
                onBlur={() => setInspectedIndex(null)}
              />
              {(index === 0 || index === points.length - 1) && (
                <text x={toX(index)} y={height - 13} textAnchor="middle" className="fill-muted-foreground text-[10px]">
                  {new Date(point.recordedAt).toLocaleDateString(undefined, { month: "short", day: "numeric" })}
                </text>
              )}
            </g>
          ))}
        </svg>
      </div>
      <div className="mt-auto grid grid-cols-3 gap-2 border-t pt-3 text-center" aria-live="polite">
        <div>
          <p className="text-xs text-muted-foreground">Selected / Latest</p>
          <p className="mt-0.5 text-sm font-semibold tabular-nums text-foreground">
            {selected.wellnessScore.toFixed(1)}{" "}
            <span className="text-xs font-normal text-muted-foreground">
              ({new Date(selected.recordedAt).toLocaleDateString()})
            </span>
          </p>
        </div>
        <div>
          <p className="text-xs text-muted-foreground">Range</p>
          <p className="mt-0.5 text-sm font-semibold tabular-nums text-foreground">
            {minScore.toFixed(1)} – {maxScore.toFixed(1)}
          </p>
        </div>
        <div>
          <p className="text-xs text-muted-foreground">Check-ins</p>
          <p className="mt-0.5 text-sm font-semibold tabular-nums text-foreground">{points.length}</p>
        </div>
      </div>
    </div>
  )
}
