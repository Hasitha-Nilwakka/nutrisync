// HealthDashboardClient is the interactive client container for /dashboard.
// Fetches GET /api/health/dashboard via Next.js /api/health/* rewrite and organizes
// wellness metrics, AI insights, progress charts, and infographic into a 4-tab workspace
// inside the shared AuthenticatedAppShell.
"use client"

import { useCallback, useEffect, useRef, useState, type KeyboardEvent } from "react"
import Link from "next/link"
import { useRouter } from "next/navigation"
import axios from "axios"
import {
  Activity,
  ArrowRight,
  BookOpen,
  CalendarDays,
  LayoutDashboard,
  LineChart,
  Loader2,
  RefreshCw,
  ShoppingCart,
  Sparkles,
  type LucideIcon,
} from "lucide-react"
import { cn } from "cn"
import { AuthenticatedAppShell } from "@/components/layout/AuthenticatedAppShell"
import { Button } from "@/components/ui/button"
import { AiInsightsPanel } from "@/feature/dashboard/AiInsightsPanel"
import { GdprExportButton } from "@/feature/dashboard/GdprExportButton"
import { ProgressComparisonPanel } from "@/feature/dashboard/ProgressComparisonPanel"
import { UserHealthInfographicSection } from "@/feature/dashboard/UserHealthInfographicSection"
import { WeightActivitySection } from "@/feature/dashboard/WeightActivitySection"
import { WellnessScorePanel } from "@/feature/dashboard/WellnessScorePanel"
import { AiNutritionInsightsCard } from "@/feature/nutrition/analysis/AiNutritionInsightsCard"
import { DailyNutritionOverviewCard } from "@/feature/nutrition/analysis/DailyNutritionOverviewCard"
import { NutritionTrackingSection } from "@/feature/nutrition/analysis/NutritionTrackingSection"
import type {
  HealthDashboardPayload,
  RegenerateAIInsightsPayload,
} from "@/lib/schemas/dashboardSchema"

interface HealthDashboardClientProps {
  userEmail: string
}

export type DashboardTabId = "overview" | "insights" | "tracking" | "infographic"

interface DashboardTabConfig {
  id: DashboardTabId
  tabId: string
  label: string
  icon: LucideIcon
}

export const DASHBOARD_TABS: DashboardTabConfig[] = [
  {
    id: "overview",
    tabId: "dashboard-tab-overview",
    label: "Overview",
    icon: LayoutDashboard,
  },
  {
    id: "insights",
    tabId: "dashboard-tab-insights",
    label: "AI Insights",
    icon: Sparkles,
  },
  {
    id: "tracking",
    tabId: "dashboard-tab-tracking",
    label: "Progress & Charts",
    icon: LineChart,
  },
  {
    id: "infographic",
    tabId: "dashboard-tab-infographic",
    label: "Health Infographic",
    icon: Activity,
  },
]

const QUICK_JUMP_LINKS = [
  {
    href: "/nutrition/meal-plans",
    label: "Meal Plans",
    description: "Build & customize daily or weekly plans",
    icon: CalendarDays,
  },
  {
    href: "/nutrition/recipes",
    label: "Smart Cookbook",
    description: "Search 560+ recipes or generate with AI",
    icon: BookOpen,
  },
  {
    href: "/nutrition/shopping-list",
    label: "Shopping List",
    description: "Check off groceries from your active plan",
    icon: ShoppingCart,
  },
] as const

function parseDashboardTabHash(rawHash: string): DashboardTabId | null {
  const normalized = rawHash.replace(/^#/, "").trim().toLowerCase()
  if (
    normalized === "overview" ||
    normalized === "insights" ||
    normalized === "tracking" ||
    normalized === "infographic"
  ) {
    return normalized
  }
  return null
}

export function HealthDashboardClient({ userEmail }: HealthDashboardClientProps) {
  const router = useRouter()
  const [activeTab, setActiveTab] = useState<DashboardTabId>("overview")
  const tabButtonRefs = useRef<Record<DashboardTabId, HTMLButtonElement | null>>({
    overview: null,
    insights: null,
    tracking: null,
    infographic: null,
  })

  const [dashboard, setDashboard] = useState<HealthDashboardPayload | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [isRefreshing, setIsRefreshing] = useState(false)
  const [errorMessage, setErrorMessage] = useState<string | null>(null)
  const [nutritionRefreshKey, setNutritionRefreshKey] = useState(0)

  // Sync URL hash deep links (#overview, #insights, #tracking, #infographic) on mount & hashchange.
  useEffect(() => {
    const syncFromHash = () => {
      const parsed = parseDashboardTabHash(window.location.hash)
      if (parsed) {
        setActiveTab(parsed)
      }
    }

    syncFromHash()
    window.addEventListener("hashchange", syncFromHash)
    return () => {
      window.removeEventListener("hashchange", syncFromHash)
    }
  }, [])

  const selectTab = useCallback((nextTab: DashboardTabId, moveFocus = false) => {
    setActiveTab(nextTab)
    if (typeof window !== "undefined") {
      window.history.replaceState(null, "", `#${nextTab}`)
    }
    const targetButton = tabButtonRefs.current[nextTab]
    if (targetButton) {
      if (moveFocus) {
        targetButton.focus()
      }
      targetButton.scrollIntoView({ block: "nearest", inline: "nearest" })
    }
  }, [])

  const handleTabKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const currentIndex = DASHBOARD_TABS.findIndex((tab) => tab.id === activeTab)
    if (currentIndex === -1) {
      return
    }

    let nextIndex: number | null = null
    if (event.key === "ArrowRight") {
      nextIndex = (currentIndex + 1) % DASHBOARD_TABS.length
    } else if (event.key === "ArrowLeft") {
      nextIndex = (currentIndex - 1 + DASHBOARD_TABS.length) % DASHBOARD_TABS.length
    } else if (event.key === "Home") {
      nextIndex = 0
    } else if (event.key === "End") {
      nextIndex = DASHBOARD_TABS.length - 1
    }

    if (nextIndex !== null) {
      event.preventDefault()
      selectTab(DASHBOARD_TABS[nextIndex].id, true)
    }
  }

  const fetchDashboard = useCallback(
    async (silent = false) => {
      if (silent) {
        setIsRefreshing(true)
      } else {
        setIsLoading(true)
      }
      setErrorMessage(null)

      try {
        const response = await axios.get<HealthDashboardPayload>("/api/health/dashboard", {
          withCredentials: true,
        })
        setDashboard(response.data)
      } catch (error) {
        if (axios.isAxiosError(error) && error.response?.status === 401) {
          router.replace("/")
          router.refresh()
          return
        }
        const message =
          axios.isAxiosError(error) && typeof error.response?.data?.message === "string"
            ? error.response.data.message
            : "Unable to load your health dashboard right now."
        setErrorMessage(message)
      } finally {
        setIsLoading(false)
        setIsRefreshing(false)
      }
    },
    [router]
  )

  useEffect(() => {
    let cancelled = false

    axios
      .get<HealthDashboardPayload>("/api/health/dashboard", {
        withCredentials: true,
      })
      .then((response) => {
        if (!cancelled) {
          setDashboard(response.data)
          setErrorMessage(null)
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
        const message =
          axios.isAxiosError(error) && typeof error.response?.data?.message === "string"
            ? error.response.data.message
            : "Unable to load your health dashboard right now."
        setErrorMessage(message)
      })
      .finally(() => {
        if (!cancelled) {
          setIsLoading(false)
        }
      })

    return () => {
      cancelled = true
    }
  }, [router])

  const handleInsightsRegenerated = (regenerated: RegenerateAIInsightsPayload) => {
    setDashboard((prev) =>
      prev
        ? {
            ...prev,
            latestInsights: regenerated.latestInsights,
            insightHistory: regenerated.insightHistory,
            aiServiceAvailable: regenerated.aiServiceAvailable,
            isCachedFallback: regenerated.isCachedFallback,
          }
        : prev
    )
  }

  return (
    <AuthenticatedAppShell
      pageTitle="Health Dashboard"
      pageSubtitle="Track your wellness score, personalized AI insights, and daily nutrition."
      userEmail={userEmail}
      headerActions={
        <>
          <Button
            type="button"
            variant="outline"
            size="sm"
            aria-label="Refresh dashboard"
            title="Refresh dashboard"
            disabled={isRefreshing || isLoading}
            onClick={() => void fetchDashboard(true)}
          >
            {isRefreshing ? (
              <Loader2 className="size-4 animate-spin" aria-hidden="true" />
            ) : (
              <RefreshCw className="size-4" aria-hidden="true" />
            )}
            <span className="hidden sm:inline">Refresh</span>
          </Button>
          <GdprExportButton />
        </>
      }
    >
      {/* Single-row horizontal tablist following Modern Web Guidance for Tabs */}
      <div className="border-b border-border/70">
        <div
          role="tablist"
          aria-label="Dashboard sections"
          onKeyDown={handleTabKeyDown}
          className="flex flex-nowrap items-center gap-1 overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
        >
          {DASHBOARD_TABS.map((tab) => {
            const Icon = tab.icon
            const isSelected = activeTab === tab.id
            return (
              <button
                key={tab.id}
                ref={(node) => {
                  tabButtonRefs.current[tab.id] = node
                }}
                id={tab.tabId}
                type="button"
                role="tab"
                aria-selected={isSelected}
                tabIndex={isSelected ? 0 : -1}
                onClick={() => selectTab(tab.id, false)}
                className={cn(
                  "inline-flex shrink-0 items-center gap-2 border-b-2 px-3.5 py-2.5 text-sm font-medium whitespace-nowrap transition-colors focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-ring",
                  isSelected
                    ? "border-primary text-primary"
                    : "border-transparent text-muted-foreground hover:text-foreground"
                )}
              >
                <Icon className="size-4 shrink-0" aria-hidden="true" />
                <span>{tab.label}</span>
              </button>
            )
          })}
        </div>
      </div>

      {isLoading ? (
        <div className="flex min-h-64 flex-col items-center justify-center gap-3 rounded-2xl border border-border/80 bg-card p-8 shadow-sm">
          <Loader2 className="size-6 animate-spin text-primary" />
          <p className="text-sm text-muted-foreground">
            Loading your wellness analytics and AI insights...
          </p>
        </div>
      ) : errorMessage || !dashboard ? (
        <div className="flex flex-col items-center justify-center gap-4 rounded-2xl border border-border/80 bg-card p-8 text-center shadow-sm">
          <p className="text-sm text-destructive">
            {errorMessage ?? "Dashboard data is unavailable."}
          </p>
          <Button type="button" variant="outline" size="sm" onClick={() => void fetchDashboard(false)}>
            Try Again
          </Button>
        </div>
      ) : (
        <div>
          {/* Tab 1: Overview */}
          <div
            id="overview"
            role="tabpanel"
            aria-labelledby="dashboard-tab-overview"
            hidden={activeTab !== "overview"}
            tabIndex={activeTab === "overview" ? 0 : undefined}
          >
            {activeTab === "overview" && (
              <div className="flex flex-col gap-6">
                <WellnessScorePanel
                  healthProfile={dashboard.healthProfile}
                  latestWellness={dashboard.latestWellness}
                  wellnessHistory={dashboard.wellnessHistory}
                />
                <DailyNutritionOverviewCard
                  onNutritionLogged={() => {
                    setNutritionRefreshKey((previousKey) => previousKey + 1)
                    return fetchDashboard(true)
                  }}
                />

                <ProgressComparisonPanel
                  healthProfile={dashboard.healthProfile}
                  wellnessHistory={dashboard.wellnessHistory}
                  weightHistory={dashboard.weightHistory}
                  activityHistory={dashboard.activityHistory}
                  latestInsights={dashboard.latestInsights}
                />

                {/* Compact Nutrition Studio quick-jump strip */}
                <section aria-label="Nutrition Studio quick actions">
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                    {QUICK_JUMP_LINKS.map((item) => {
                      const Icon = item.icon
                      return (
                        <Link
                          key={item.href}
                          href={item.href}
                          className="group flex items-center justify-between gap-3 rounded-xl border border-border/80 bg-card px-4 py-3 shadow-xs transition-colors hover:border-primary/40 hover:bg-muted/40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                        >
                          <div className="flex min-w-0 items-center gap-3">
                            <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
                              <Icon className="size-4" aria-hidden="true" />
                            </span>
                            <div className="min-w-0">
                              <p className="truncate text-sm font-semibold text-foreground group-hover:text-primary">
                                {item.label}
                              </p>
                              <p className="truncate text-xs text-muted-foreground">
                                {item.description}
                              </p>
                            </div>
                          </div>
                          <ArrowRight
                            className="size-4 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:text-primary"
                            aria-hidden="true"
                          />
                        </Link>
                      )
                    })}
                  </div>
                </section>
              </div>
            )}
          </div>

          {/* Tab 2: AI Insights */}
          <div
            id="insights"
            role="tabpanel"
            aria-labelledby="dashboard-tab-insights"
            hidden={activeTab !== "insights"}
            tabIndex={activeTab === "insights" ? 0 : undefined}
          >
            {activeTab === "insights" && (
              <div className="grid grid-cols-1 gap-6 2xl:grid-cols-2">
                <AiInsightsPanel
                  latestInsights={dashboard.latestInsights}
                  insightHistory={dashboard.insightHistory}
                  aiServiceAvailable={dashboard.aiServiceAvailable}
                  isCachedFallback={dashboard.isCachedFallback}
                  allowAiProcessing={dashboard.healthProfile?.allowAiProcessing ?? true}
                  onInsightsRegenerated={handleInsightsRegenerated}
                />
                <AiNutritionInsightsCard />
              </div>
            )}
          </div>

          {/* Tab 3: Progress & Charts */}
          <div
            id="tracking"
            role="tabpanel"
            aria-labelledby="dashboard-tab-tracking"
            hidden={activeTab !== "tracking"}
            tabIndex={activeTab === "tracking" ? 0 : undefined}
          >
            {activeTab === "tracking" && (
              <div className="flex flex-col gap-6">
                <WeightActivitySection
                  weightHistory={dashboard.weightHistory}
                  activityHistory={dashboard.activityHistory}
                  preferredWeightUnit={dashboard.healthProfile?.preferredWeightUnit ?? "kg"}
                  targetWeightKg={dashboard.healthProfile?.targetWeightKg ?? null}
                  onEntryLogged={() => fetchDashboard(true)}
                />
                <NutritionTrackingSection refreshKey={nutritionRefreshKey} />
              </div>
            )}
          </div>

          {/* Tab 4: Health Infographic */}
          <div
            id="infographic"
            role="tabpanel"
            aria-labelledby="dashboard-tab-infographic"
            hidden={activeTab !== "infographic"}
            tabIndex={activeTab === "infographic" ? 0 : undefined}
          >
            {activeTab === "infographic" && (
              <div>
                <UserHealthInfographicSection
                  healthProfile={dashboard.healthProfile}
                  latestWellness={dashboard.latestWellness}
                  weightHistory={dashboard.weightHistory}
                  activityHistory={dashboard.activityHistory}
                />
              </div>
            )}
          </div>
        </div>
      )}
    </AuthenticatedAppShell>
  )
}
