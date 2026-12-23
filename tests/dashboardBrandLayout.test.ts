import fs from "node:fs"
import path from "node:path"
import { describe, expect, it } from "vitest"

const repoRoot = path.resolve(__dirname, "..")
const dashboardSource = fs.readFileSync(
  path.join(repoRoot, "feature/dashboard/HealthDashboardClient.tsx"),
  "utf8"
)
const appShellSource = fs.readFileSync(
  path.join(repoRoot, "components/layout/AuthenticatedAppShell.tsx"),
  "utf8"
)

describe("Dashboard tabbed workspace and brand alignment", () => {
  it("wraps /dashboard inside AuthenticatedAppShell with NutriSyncBrand and ThemeToggle", () => {
    expect(dashboardSource).toContain("<AuthenticatedAppShell")
    expect(appShellSource).toContain("<NutriSyncBrand")
    expect(appShellSource).toContain("<ThemeToggle")
    expect(appShellSource).toContain("<LogoutButton")
  })

  it("renders a single-row accessible 4-tab workspace with keyboard and URL hash support", () => {
    for (const [id, label] of [
      ["overview", "Overview"],
      ["insights", "AI Insights"],
      ["tracking", "Progress & Charts"],
      ["infographic", "Health Infographic"],
    ]) {
      expect(dashboardSource).toContain(`id: "${id}"`)
      expect(dashboardSource).toContain(`label: "${label}"`)
    }

    expect(dashboardSource).toContain('role="tablist"')
    expect(dashboardSource).toContain('aria-label="Dashboard sections"')
    expect(dashboardSource).toContain('role="tab"')
    expect(dashboardSource).toContain("aria-selected={isSelected}")
    expect(dashboardSource).toContain("border-b-2")
    expect(dashboardSource).toContain("border-primary")
    expect(dashboardSource).toContain("flex-nowrap")
    expect(dashboardSource).toContain("overflow-x-auto")

    for (const key of ["ArrowRight", "ArrowLeft", "Home", "End"]) {
      expect(dashboardSource).toContain(`"${key}"`)
    }
    expect(dashboardSource).toContain("hashchange")
  })

  it("renders all 4 tabpanels with proper ARIA labeling and panel components", () => {
    for (const [panelId, tabId] of [
      ["overview", "dashboard-tab-overview"],
      ["insights", "dashboard-tab-insights"],
      ["tracking", "dashboard-tab-tracking"],
      ["infographic", "dashboard-tab-infographic"],
    ]) {
      expect(dashboardSource).toContain(`id="${panelId}"`)
      expect(dashboardSource).toContain(`aria-labelledby="${tabId}"`)
    }

    expect(dashboardSource).toContain('role="tabpanel"')
    expect(dashboardSource).toContain("<WellnessScorePanel")
    expect(dashboardSource).toContain("<DailyNutritionOverviewCard")
    expect(dashboardSource).toContain("<ProgressComparisonPanel")
    expect(dashboardSource).toContain("<AiInsightsPanel")
    expect(dashboardSource).toContain("<AiNutritionInsightsCard")
    expect(dashboardSource).toContain("<WeightActivitySection")
    expect(dashboardSource).toContain("<NutritionTrackingSection")
    expect(dashboardSource).toContain("<UserHealthInfographicSection")
  })
})
