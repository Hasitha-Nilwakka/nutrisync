// Shared authenticated application shell for NutriSync (Layout Option 1).
// Provides a persistent sticky left sidebar on desktop (>= 1024px), an accessible slide-over
// navigation drawer on mobile/tablet (< 1024px), a compact sticky top utility bar, and a
// consistent ambient radial background and informational footer across all authenticated pages.
"use client"

import {
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type MouseEvent,
  type ReactNode,
} from "react"
import Link from "next/link"
import { usePathname } from "next/navigation"
import {
  BookOpen,
  CalendarDays,
  LayoutDashboard,
  Menu,
  MessageSquare,
  ShoppingCart,
  SlidersHorizontal,
  UserCog,
  X,
  type LucideIcon,
} from "lucide-react"
import { cn } from "cn"
import { ThemeToggle } from "@/components/theme/ThemeToggle"
import LogoutButton from "@/components/ui/LogoutButton"
import { Button } from "@/components/ui/button"
import { NutriSyncBrand } from "@/feature/landing/NutriSyncBrand"

export interface SidebarNavItem {
  href: string
  label: string
  icon: LucideIcon
  matchPrefix?: boolean
}

export interface SidebarNavSection {
  id: string
  heading: string
  items: SidebarNavItem[]
}

export const SIDEBAR_NAV_SECTIONS: SidebarNavSection[] = [
  {
    id: "overview",
    heading: "Overview",
    items: [
      {
        href: "/dashboard",
        label: "Dashboard",
        icon: LayoutDashboard,
        matchPrefix: false,
      },
    ],
  },
  {
    id: "nutrition-studio",
    heading: "Nutrition Studio",
    items: [
      {
        href: "/nutrition/meal-plans",
        label: "Meal Plans",
        icon: CalendarDays,
        matchPrefix: true,
      },
      {
        href: "/nutrition/recipes",
        label: "Smart Cookbook",
        icon: BookOpen,
        matchPrefix: true,
      },
      {
        href: "/nutrition/shopping-list",
        label: "Shopping List",
        icon: ShoppingCart,
        matchPrefix: true,
      },
      {
        href: "/nutrition/preferences",
        label: "Nutrition Preferences",
        icon: SlidersHorizontal,
        matchPrefix: true,
      },
    ],
  },
  {
    id: "community-account",
    heading: "Community & Account",
    items: [
      {
        href: "/nutrition/moderation",
        label: "Community & Reviews",
        icon: MessageSquare,
        matchPrefix: true,
      },
      {
        href: "/profile",
        label: "Profile & GDPR",
        icon: UserCog,
        matchPrefix: true,
      },
    ],
  },
]

// Determines whether a sidebar navigation item is active for the current route pathname.
export function isSidebarItemActive(currentPathname: string, item: SidebarNavItem): boolean {
  if (!currentPathname) {
    return false
  }
  if (item.matchPrefix) {
    return currentPathname === item.href || currentPathname.startsWith(`${item.href}/`)
  }
  return currentPathname === item.href
}

export interface AuthenticatedAppShellProps {
  pageTitle: string
  pageSubtitle?: string
  headerActions?: ReactNode
  breadcrumb?: ReactNode
  userEmail?: string
  onNavigate?: (event: MouseEvent<HTMLAnchorElement>, href: string) => void
  contentMaxWidthClassName?: string
  children: ReactNode
}

export function AuthenticatedAppShell({
  pageTitle,
  pageSubtitle,
  headerActions,
  breadcrumb,
  userEmail,
  onNavigate,
  contentMaxWidthClassName = "max-w-6xl",
  children,
}: AuthenticatedAppShellProps) {
  const pathname = usePathname()
  const currentPathname = pathname ?? ""
  const drawerId = useId()

  // Store the pathname on which the drawer was opened so route transitions auto-close it.
  const [mobileDrawerOpenedOnPath, setMobileDrawerOpenedOnPath] = useState<string | null>(null)
  const isMobileMenuOpen = mobileDrawerOpenedOnPath === currentPathname

  const menuButtonRef = useRef<HTMLButtonElement | null>(null)
  const closeButtonRef = useRef<HTMLButtonElement | null>(null)

  const openMobileMenu = useCallback(() => {
    setMobileDrawerOpenedOnPath(currentPathname)
  }, [currentPathname])

  const closeMobileMenu = useCallback((returnFocus = true) => {
    setMobileDrawerOpenedOnPath(null)
    if (returnFocus) {
      requestAnimationFrame(() => {
        menuButtonRef.current?.focus()
      })
    }
  }, [])

  // Manage Escape dismissal, initial focus inside the mobile drawer, and body scroll lock.
  useEffect(() => {
    if (!isMobileMenuOpen) {
      return
    }

    closeButtonRef.current?.focus()

    const previousOverflow = document.body.style.overflow
    document.body.style.overflow = "hidden"

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault()
        closeMobileMenu(true)
      }
    }

    document.addEventListener("keydown", handleKeyDown)
    return () => {
      document.body.style.overflow = previousOverflow
      document.removeEventListener("keydown", handleKeyDown)
    }
  }, [isMobileMenuOpen, closeMobileMenu])

  const handleLinkClick = (
    event: MouseEvent<HTMLAnchorElement>,
    href: string,
    isInsideMobileDrawer: boolean
  ) => {
    onNavigate?.(event, href)
    if (isInsideMobileDrawer) {
      setMobileDrawerOpenedOnPath(null)
    }
  }

  const renderSidebarNavigation = (isInsideMobileDrawer: boolean) => (
    <nav aria-label="Primary navigation" className="flex flex-1 flex-col gap-5 px-3 py-4">
      {SIDEBAR_NAV_SECTIONS.map((section) => (
        <div key={section.id} className="flex flex-col gap-1">
          <p className="px-2.5 pb-1 text-[11px] font-semibold tracking-wider text-muted-foreground uppercase">
            {section.heading}
          </p>
          <ul className="flex flex-col gap-0.5">
            {section.items.map((item) => {
              const Icon = item.icon
              const isActive = isSidebarItemActive(currentPathname, item)
              return (
                <li key={item.href}>
                  <Link
                    href={item.href}
                    aria-current={isActive ? "page" : undefined}
                    onClick={(event) => handleLinkClick(event, item.href, isInsideMobileDrawer)}
                    className={cn(
                      "relative flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
                      isActive
                        ? "bg-primary/10 text-primary"
                        : "text-muted-foreground hover:bg-muted hover:text-foreground"
                    )}
                  >
                    {isActive && (
                      <span
                        aria-hidden="true"
                        className="absolute inset-y-1.5 left-0 w-1 rounded-r-full bg-primary"
                      />
                    )}
                    <Icon
                      className={cn(
                        "size-4 shrink-0",
                        isActive ? "text-primary" : "text-muted-foreground"
                      )}
                      aria-hidden="true"
                    />
                    <span className="truncate">{item.label}</span>
                  </Link>
                </li>
              )
            })}
          </ul>
        </div>
      ))}
    </nav>
  )

  return (
    <div className="relative flex min-h-dvh w-full bg-background">
      {/* Subtle NutriSync ambient radial gradient */}
      <div
        aria-hidden="true"
        className="pointer-events-none fixed inset-0 -z-10 bg-[radial-gradient(ellipse_at_top,_rgba(11,116,184,0.10),_transparent_55%),radial-gradient(ellipse_at_bottom_right,_rgba(24,169,153,0.08),_transparent_50%)] dark:bg-[radial-gradient(ellipse_at_top,_rgba(47,168,230,0.14),_transparent_55%),radial-gradient(ellipse_at_bottom_right,_rgba(41,208,187,0.10),_transparent_50%)]"
      />

      {/* Desktop persistent sticky left sidebar (>= 1024px) */}
      <aside
        aria-label="Sidebar"
        className="sticky top-0 hidden h-dvh w-64 shrink-0 flex-col overflow-y-auto overscroll-contain border-r border-border/70 bg-card/60 backdrop-blur-md lg:flex"
      >
        <div className="flex h-16 shrink-0 items-center border-b border-border/70 px-4">
          <Link
            href="/dashboard"
            aria-label="NutriSync dashboard"
            onClick={(event) => handleLinkClick(event, "/dashboard", false)}
            className="rounded-md focus-visible:outline-2 focus-visible:outline-ring"
          >
            <NutriSyncBrand size="sm" />
          </Link>
        </div>

        {renderSidebarNavigation(false)}

        {userEmail && (
          <div className="mt-auto border-t border-border/60 px-4 py-3">
            <p className="text-[11px] font-medium text-muted-foreground">Signed in as</p>
            <p className="truncate text-xs font-medium text-foreground" title={userEmail}>
              {userEmail}
            </p>
          </div>
        )}
      </aside>

      {/* Mobile & tablet slide-over navigation drawer (< 1024px) */}
      {isMobileMenuOpen && (
        <div className="fixed inset-0 z-50 flex lg:hidden">
          <div
            aria-hidden="true"
            onClick={() => closeMobileMenu(true)}
            className="fixed inset-0 bg-black/50 backdrop-blur-xs transition-opacity"
          />
          <div
            id={drawerId}
            role="dialog"
            aria-modal="true"
            aria-label="Navigation menu"
            className="relative z-10 flex h-dvh w-72 max-w-[85%] flex-col overflow-y-auto overscroll-contain border-r border-border/70 bg-card shadow-xl"
          >
            <div className="flex h-16 shrink-0 items-center justify-between border-b border-border/70 px-4">
              <Link
                href="/dashboard"
                aria-label="NutriSync dashboard"
                onClick={(event) => handleLinkClick(event, "/dashboard", true)}
                className="rounded-md focus-visible:outline-2 focus-visible:outline-ring"
              >
                <NutriSyncBrand size="sm" />
              </Link>
              <Button
                ref={closeButtonRef}
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label="Close navigation menu"
                onClick={() => closeMobileMenu(true)}
              >
                <X className="size-4" aria-hidden="true" />
              </Button>
            </div>

            {renderSidebarNavigation(true)}

            {userEmail && (
              <div className="mt-auto border-t border-border/60 px-4 py-3">
                <p className="text-[11px] font-medium text-muted-foreground">Signed in as</p>
                <p className="truncate text-xs font-medium text-foreground" title={userEmail}>
                  {userEmail}
                </p>
              </div>
            )}
          </div>
        </div>
      )}

      {/* Main workspace column */}
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-30 w-full border-b border-border/70 bg-background/85 backdrop-blur-md">
          <div
            className={cn(
              "mx-auto flex h-16 w-full items-center justify-between gap-3 px-4 sm:px-6 lg:px-8",
              contentMaxWidthClassName
            )}
          >
            <div className="flex min-w-0 items-center gap-2.5 sm:gap-3">
              <Button
                ref={menuButtonRef}
                type="button"
                variant="outline"
                size="icon-sm"
                aria-label="Open navigation menu"
                aria-expanded={isMobileMenuOpen}
                aria-controls={drawerId}
                onClick={openMobileMenu}
                className="shrink-0 lg:hidden"
              >
                <Menu className="size-4" aria-hidden="true" />
              </Button>

              <div className="flex min-w-0 flex-col">
                {breadcrumb && <div className="mb-0.5 flex items-center gap-1.5">{breadcrumb}</div>}
                <p className="truncate text-base font-semibold tracking-tight text-foreground sm:text-lg">
                  {pageTitle}
                </p>
                {pageSubtitle && (
                  <p className="hidden truncate text-xs text-muted-foreground sm:block">
                    {pageSubtitle}
                  </p>
                )}
              </div>
            </div>

            <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
              {headerActions}
              <ThemeToggle />
              <LogoutButton />
            </div>
          </div>
        </header>

        <main
          className={cn(
            "mx-auto flex w-full flex-1 flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8 lg:py-8",
            contentMaxWidthClassName
          )}
        >
          {children}
        </main>

        <footer className="border-t border-border/60 px-4 py-5 text-center text-xs text-muted-foreground sm:px-6 lg:px-8">
          NutriSync wellness scores and AI insights are informational and do not replace professional medical advice.
        </footer>
      </div>
    </div>
  )
}
