import fs from "node:fs"
import path from "node:path"
import { describe, expect, it } from "vitest"

const repoRoot = path.resolve(__dirname, "..")
const appShellSource = fs.readFileSync(
  path.join(repoRoot, "components/layout/AuthenticatedAppShell.tsx"),
  "utf8"
)

describe("AuthenticatedAppShell persistent sidebar and mobile drawer", () => {
  it("exposes all 7 authenticated routes across Overview, Nutrition Studio, and Community & Account", () => {
    for (const heading of ["Overview", "Nutrition Studio", "Community & Account"]) {
      expect(appShellSource).toContain(`heading: "${heading}"`)
    }

    const expectedRoutes = [
      ["/dashboard", "Dashboard"],
      ["/nutrition/meal-plans", "Meal Plans"],
      ["/nutrition/recipes", "Smart Cookbook"],
      ["/nutrition/shopping-list", "Shopping List"],
      ["/nutrition/preferences", "Nutrition Preferences"],
      ["/nutrition/moderation", "Community & Reviews"],
      ["/profile", "Profile & GDPR"],
    ]
    for (const [href, label] of expectedRoutes) {
      expect(appShellSource).toContain(`href: "${href}"`)
      expect(appShellSource).toContain(`label: "${label}"`)
    }
  })

  it("supports prefix matching for nested routes like /nutrition/recipes/*", () => {
    expect(appShellSource).toContain("isSidebarItemActive")
    expect(appShellSource).toContain('currentPathname.startsWith(`${item.href}/`)')
    expect(appShellSource).toContain("matchPrefix: true")
  })

  it("uses aria-current='page', non-color active indicator, and sticky dvh sidebar without 100vw", () => {
    expect(appShellSource).toContain('aria-label="Primary navigation"')
    expect(appShellSource).toContain('aria-current={isActive ? "page" : undefined}')
    expect(appShellSource).toContain("w-1 rounded-r-full bg-primary")
    expect(appShellSource).toContain("h-dvh")
    expect(appShellSource).toContain("overscroll-contain")
    expect(appShellSource).not.toContain("100vw")
  })

  it("provides an accessible mobile slide-over drawer that closes on Escape and backdrop click", () => {
    expect(appShellSource).toContain('aria-label="Open navigation menu"')
    expect(appShellSource).toContain("aria-expanded={isMobileMenuOpen}")
    expect(appShellSource).toContain("aria-controls={drawerId}")
    expect(appShellSource).toContain('role="dialog"')
    expect(appShellSource).toContain('aria-modal="true"')
    expect(appShellSource).toContain('aria-label="Navigation menu"')
    expect(appShellSource).toContain('event.key === "Escape"')
    expect(appShellSource).toContain("onClick={() => closeMobileMenu(true)}")
    expect(appShellSource).toContain("menuButtonRef.current?.focus()")
  })

  it("wraps all 8 authenticated pages in AuthenticatedAppShell", () => {
    const authenticatedClientPages = [
      "feature/dashboard/HealthDashboardClient.tsx",
      "feature/nutrition/meal-plans/MealPlanWorkspaceClient.tsx",
      "feature/nutrition/recipes/RecipeCookbookClient.tsx",
      "feature/nutrition/recipes/RecipeDetailClient.tsx",
      "feature/nutrition/shopping-list/ShoppingListClient.tsx",
      "feature/nutrition/preferences/NutritionPreferencesClient.tsx",
      "feature/nutrition/community/ModerationQueueClient.tsx",
      "feature/profile/ProfilePageClient.tsx",
    ]

    for (const relativePath of authenticatedClientPages) {
      const source = fs.readFileSync(path.join(repoRoot, relativePath), "utf8")
      expect(source, `${relativePath} should use AuthenticatedAppShell`).toContain(
        "<AuthenticatedAppShell"
      )
    }
  })
})
