// Protected /nutrition/recipes/[id] route: verifies server-side session, GDPR consent, and health
// profile onboarding before rendering the Recipe Detail client. Next.js 16 supplies params as a
// Promise, so the id is awaited before use.
import GdprConsentCard from "@/feature/auth/consent/GdprConsentCard"
import HealthProfileWizard from "@/feature/health-profile/HealthProfileWizard"
import { RecipeDetailClient } from "@/feature/nutrition/recipes/RecipeDetailClient"
import { requireAuthentication } from "@/lib/auth/requireAuthentication"

export const instant = false

export default async function NutritionRecipeDetailPage({
  params,
}: {
  params: Promise<{ id: string }>
}) {
  const session = await requireAuthentication()

  if (!session.consented) {
    return <GdprConsentCard email={session.email} />
  }

  if (!session.hasHealthProfile) {
    return <HealthProfileWizard />
  }

  const { id } = await params

  return <RecipeDetailClient recipeId={id} userEmail={session.email} />
}
