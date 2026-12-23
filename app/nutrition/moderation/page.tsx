// Protected /nutrition/moderation route: verifies server-side session, GDPR consent, and health
// profile onboarding before rendering the ModerationQueueClient with the Q2 preference history feed.
import GdprConsentCard from "@/feature/auth/consent/GdprConsentCard"
import HealthProfileWizard from "@/feature/health-profile/HealthProfileWizard"
import { ModerationQueueClient } from "@/feature/nutrition/community/ModerationQueueClient"
import { requireAuthentication } from "@/lib/auth/requireAuthentication"

export const instant = false

export default async function NutritionModerationPage() {
  const session = await requireAuthentication()

  if (!session.consented) {
    return <GdprConsentCard email={session.email} />
  }

  if (!session.hasHealthProfile) {
    return <HealthProfileWizard />
  }

  return <ModerationQueueClient userEmail={session.email} />
}
