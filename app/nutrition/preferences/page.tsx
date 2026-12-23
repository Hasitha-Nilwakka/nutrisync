// Protected /nutrition/preferences route: verifies server-side session, GDPR consent,
// and health profile onboarding before rendering NutritionPreferencesClient.
import GdprConsentCard from "@/feature/auth/consent/GdprConsentCard"
import HealthProfileWizard from "@/feature/health-profile/HealthProfileWizard"
import { NutritionPreferencesClient } from "@/feature/nutrition/preferences/NutritionPreferencesClient"
import { requireAuthentication } from "@/lib/auth/requireAuthentication"

export const instant = false

export default async function NutritionPreferencesPage() {
  const session = await requireAuthentication()

  if (!session.consented) {
    return <GdprConsentCard email={session.email} />
  }

  if (!session.hasHealthProfile) {
    return <HealthProfileWizard />
  }

  return <NutritionPreferencesClient userEmail={session.email} />
}
