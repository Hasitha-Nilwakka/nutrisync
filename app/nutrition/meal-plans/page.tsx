// Protected /nutrition/meal-plans route: verifies server-side session, GDPR consent, and health
// profile onboarding before rendering the Meal Planner workspace.
import GdprConsentCard from "@/feature/auth/consent/GdprConsentCard"
import HealthProfileWizard from "@/feature/health-profile/HealthProfileWizard"
import { MealPlanWorkspaceClient } from "@/feature/nutrition/meal-plans/MealPlanWorkspaceClient"
import { requireAuthentication } from "@/lib/auth/requireAuthentication"

export const instant = false

export default async function NutritionMealPlansPage() {
  const session = await requireAuthentication()

  if (!session.consented) {
    return <GdprConsentCard email={session.email} />
  }

  if (!session.hasHealthProfile) {
    return <HealthProfileWizard />
  }

  return <MealPlanWorkspaceClient userEmail={session.email} />
}
