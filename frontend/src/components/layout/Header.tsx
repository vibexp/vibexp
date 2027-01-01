import { Eye, Info, Menu, PanelLeft, PanelRight } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useLocation } from 'react-router'

import { CommandPalette } from '@/components/layout/CommandPalette'
import { HeaderBreadcrumb } from '@/components/layout/HeaderBreadcrumb'
import { MobileSidebar } from '@/components/layout/MobileSidebar'
import { isPersonalPath } from '@/components/layout/nav-items'
import { NotificationBell } from '@/components/layout/NotificationBell'
import { ProjectSwitcher } from '@/components/layout/ProjectSwitcher'
import { useShell } from '@/components/layout/ShellContext'
import { UserMenu } from '@/components/layout/UserMenu'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetContent,
  SheetTitle,
  SheetTrigger,
} from '@/components/ui/sheet'
import { useOptionalTeam } from '@/contexts/useOptionalTeam'
import { isSharedTeamAccess } from '@/hooks/usePermissions'

/**
 * Top bar (#886).
 *
 * - `< md`: a hamburger opens the navigation drawer, which also hosts the
 *   team/project switchers and search. The bar keeps only the breadcrumb,
 *   notifications and the user menu.
 * - The bar holds page-level controls only: the project filter (where the page
 *   filters by project), search, notifications and the user menu. The
 *   workspace switcher is in the sidebar — it is global scope, not a filter —
 *   and the theme choice is in the user menu.
 * - `md–lg`: the navigation is a fixed icon rail, so there is no nav button.
 * - `lg+`: a nav button folds the sidebar between expanded and rail.
 * - A details toggle appears only while a reading page has registered a
 *   details panel: it folds the details column where there is one (`xl+` on a
 *   reading page, `lg+` on an edit page) and opens the details drawer below
 *   that.
 */
export function Header() {
  const {
    isTablet,
    isDesktop,
    detailsInline,
    focusMode,
    navExpanded,
    toggleNav,
    detailsRegistered,
    detailsOpen,
    toggleDetails,
    setDetailsSheetOpen,
  } = useShell()
  const { pathname } = useLocation()
  const currentTeam = useOptionalTeam()?.currentTeam
  const isTeamScopePath = pathname.startsWith('/teams/')
  const showSharedReadOnlyBadge =
    !isPersonalPath(pathname) &&
    !isTeamScopePath &&
    isSharedTeamAccess(currentTeam)
  const [drawerOpen, setDrawerOpen] = useState(false)

  // Any navigation (a nav link, a search submit, a switcher change that
  // redirects) closes the drawer, so it never lingers over the new page.
  useEffect(() => {
    setDrawerOpen(false)
  }, [pathname])

  // In focus mode both side panels are hidden, and so are their toggles: the
  // reading toolbar's focus control (or Escape) is the way back.
  const showDetailsToggle = detailsRegistered && !focusMode
  const detailsPressed = detailsInline ? detailsOpen : undefined
  const DetailsIcon = detailsInline ? PanelRight : Info
  let detailsLabel: string
  if (!detailsInline) {
    detailsLabel = 'Open details'
  } else if (detailsOpen) {
    detailsLabel = 'Collapse details'
  } else {
    detailsLabel = 'Expand details'
  }

  return (
    <header className="bg-background sticky top-0 z-30 flex h-header items-center gap-2 border-b px-4 md:px-6">
      {!isTablet && (
        <Sheet open={drawerOpen} onOpenChange={setDrawerOpen}>
          <SheetTrigger asChild>
            <Button variant="ghost" size="icon" aria-label="Open navigation">
              <Menu className="size-5" />
            </Button>
          </SheetTrigger>
          <SheetContent side="left" className="w-72 p-0">
            <SheetTitle className="sr-only">Navigation</SheetTitle>
            <MobileSidebar />
          </SheetContent>
        </Sheet>
      )}

      {isDesktop && !focusMode && (
        <Button
          variant="ghost"
          size="icon"
          aria-label={navExpanded ? 'Collapse navigation' : 'Expand navigation'}
          aria-pressed={!navExpanded}
          data-testid="nav-toggle"
          onClick={toggleNav}
        >
          <PanelLeft className="size-5" />
        </Button>
      )}

      <HeaderBreadcrumb />

      <div className="ml-auto flex min-w-0 items-center gap-1.5">
        {showSharedReadOnlyBadge && (
          <Badge
            variant="secondary"
            className="shrink-0 gap-1 font-normal"
            data-testid="shared-team-readonly-badge"
          >
            <Eye className="size-3.5" aria-hidden />
            Read-only · Shared team
          </Badge>
        )}
        {isTablet && (
          <>
            <ProjectSwitcher />
            <CommandPalette />
          </>
        )}
        <NotificationBell />
        <UserMenu />
        {showDetailsToggle && (
          <Button
            variant={detailsPressed ? 'secondary' : 'ghost'}
            size="icon"
            aria-label={detailsLabel}
            aria-pressed={detailsPressed}
            data-testid="details-toggle"
            onClick={() => {
              if (detailsInline) toggleDetails()
              else setDetailsSheetOpen(true)
            }}
          >
            <DetailsIcon className="size-5" />
          </Button>
        )}
      </div>
    </header>
  )
}
