// Protected /nutrition/shopping-list route: verifies server-side session, GDPR consent, and health
// profile onboarding before rendering the Shopping List client. The client is wrapped in Suspense
// because it reads the ?id= query param via useSearchParams.
import { Suspense } from "react"

import GdprConsentCard from "@/feature/auth/consent/GdprConsentCard"
import HealthProfileWizard from "@/feature/health-profile/HealthProfileWizard"
import { ShoppingListClient } from "@/feature/nutrition/shopping-list/ShoppingListClient"
import { requireAuthentication } from "@/lib/auth/requireAuthentication"

export const instant = false

export default async function NutritionShoppingListPage() {
  const session = await requireAuthentication()

  if (!session.consented) {
    return <GdprConsentCard email={session.email} />
  }

  if (!session.hasHealthProfile) {
    return <HealthProfileWizard />
  }

  return (
    <Suspense fallback={null}>
      <ShoppingListClient userEmail={session.email} />
    </Suspense>
  )
}
