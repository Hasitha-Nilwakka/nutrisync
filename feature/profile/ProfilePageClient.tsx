// Client container for /profile coordinating account summary, sticky NutriSync header,
// LogoutButton, GdprExportButton, TwoFactorSecurityCard, HealthProfileSettingsForm, and PrivacyAndAccountDeletionCard.
"use client"

import { useEffect, useRef, useState, type MouseEvent } from "react"
import { useRouter } from "next/navigation"
import { AlertCircle, Loader2, Mail, ShieldCheck } from "lucide-react"
import { AuthenticatedAppShell } from "@/components/layout/AuthenticatedAppShell"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { GdprExportButton } from "@/feature/dashboard/GdprExportButton"
import {
  HealthProfileSettingsForm,
  type HealthProfileSettingsFormHandle,
} from "@/feature/profile/HealthProfileSettingsForm"
import { PrivacyAndAccountDeletionCard } from "@/feature/profile/PrivacyAndAccountDeletionCard"
import { TwoFactorSecurityCard } from "@/feature/profile/TwoFactorSecurityCard"
import type { AuthenticatedSession } from "@/lib/auth/requireAuthentication"

interface ProfilePageClientProps {
  session: AuthenticatedSession
}

export function ProfilePageClient({ session }: ProfilePageClientProps) {
  const router = useRouter()
  const healthProfileFormRef = useRef<HealthProfileSettingsFormHandle>(null)
  const [twoFactorEnabled, setTwoFactorEnabled] = useState(
    session.twoFactorEnabled
  )
  const [isHealthProfileDirty, setIsHealthProfileDirty] = useState(false)
  const [pendingNavigationHref, setPendingNavigationHref] = useState<
    string | null
  >(null)
  const [isSavingBeforeLeave, setIsSavingBeforeLeave] = useState(false)

  useEffect(() => {
    if (!isHealthProfileDirty) {
      return
    }
    const handleBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = ""
    }
    window.addEventListener("beforeunload", handleBeforeUnload)
    return () => {
      window.removeEventListener("beforeunload", handleBeforeUnload)
    }
  }, [isHealthProfileDirty])

  const handleGuardedNavigationClick = (
    event: MouseEvent<HTMLAnchorElement>,
    destinationHref: string
  ) => {
    if (!isHealthProfileDirty) {
      return
    }
    event.preventDefault()
    setPendingNavigationHref(destinationHref)
  }

  const handleStayOnPage = () => {
    setPendingNavigationHref(null)
  }

  const handleDiscardAndLeave = () => {
    const destinationHref = pendingNavigationHref
    setPendingNavigationHref(null)
    setIsHealthProfileDirty(false)
    if (destinationHref) {
      router.push(destinationHref)
    }
  }

  const handleSaveAndLeave = async () => {
    const destinationHref = pendingNavigationHref
    if (!destinationHref || !healthProfileFormRef.current) {
      return
    }
    setIsSavingBeforeLeave(true)
    try {
      const didSaveSucceed = await healthProfileFormRef.current.submit()
      setPendingNavigationHref(null)
      if (didSaveSucceed) {
        setIsHealthProfileDirty(false)
        router.push(destinationHref)
      }
    } finally {
      setIsSavingBeforeLeave(false)
    }
  }

  return (
    <AuthenticatedAppShell
      pageTitle="Profile & GDPR"
      pageSubtitle="Manage security, health profile settings, and data privacy controls."
      userEmail={session.email}
      onNavigate={handleGuardedNavigationClick}
      contentMaxWidthClassName="max-w-5xl"
      headerActions={<GdprExportButton />}
    >
      {/* Account Header Summary */}
        <section className="flex flex-col justify-between gap-3 rounded-2xl border border-border/80 bg-card p-6 shadow-sm sm:flex-row sm:items-center">
          <div className="space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="text-2xl font-bold tracking-tight">
                Account &amp; Health Profile
              </h1>
              {twoFactorEnabled && (
                <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/10 px-2.5 py-0.5 text-xs font-medium text-emerald-700 dark:text-emerald-300">
                  <ShieldCheck className="size-3.5" />
                  2FA Protected
                </span>
              )}
            </div>
            <p className="flex items-center gap-1.5 text-sm text-muted-foreground">
              <Mail className="size-4" />
              <span>{session.email}</span>
            </p>
          </div>
        </section>

        {/* TOTP 2FA Security */}
        <TwoFactorSecurityCard
          initialEnabled={twoFactorEnabled}
          onStatusChange={setTwoFactorEnabled}
        />

        {/* Health Profile & Privacy Settings */}
        <HealthProfileSettingsForm
          ref={healthProfileFormRef}
          consented={session.consented}
          hasHealthProfile={session.hasHealthProfile}
          onDirtyStateChange={setIsHealthProfileDirty}
          onGuardedLinkClick={handleGuardedNavigationClick}
        />

      {/* Mandatory GDPR Consent Withdrawal & Account Deletion */}
      <PrivacyAndAccountDeletionCard userEmail={session.email} />

      <Dialog
        open={pendingNavigationHref !== null}
        onOpenChange={(open) => {
          if (!open && !isSavingBeforeLeave) {
            setPendingNavigationHref(null)
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2.5 text-xl font-bold tracking-tight text-balance">
              <AlertCircle className="size-4 text-amber-600 dark:text-amber-400" />
              Unsaved Changes
            </DialogTitle>
            <DialogDescription className="text-left leading-relaxed">
              You have unsaved changes to your health profile. Would you like to save them before
              leaving this page?
            </DialogDescription>
          </DialogHeader>
          <DialogFooter className="gap-2 sm:gap-2">
            <Button
              type="button"
              variant="outline"
              disabled={isSavingBeforeLeave}
              onClick={handleStayOnPage}
            >
              Stay
            </Button>
            <Button
              type="button"
              variant="destructive"
              disabled={isSavingBeforeLeave}
              onClick={handleDiscardAndLeave}
            >
              Discard &amp; Leave
            </Button>
            <Button
              type="button"
              disabled={isSavingBeforeLeave}
              onClick={() => void handleSaveAndLeave()}
            >
              {isSavingBeforeLeave && <Loader2 className="size-4 animate-spin" />}
              Save &amp; Leave
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </AuthenticatedAppShell>
  )
}
