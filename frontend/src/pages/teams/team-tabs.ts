import {
  hasTeamContentAccess,
  hasTeamManagementAccess,
  isTeamMember,
} from '@/hooks/usePermissions'
import type { Team } from '@/services/teamService'

/**
 * Secondary navigation for the `/teams/:id/**` scope (#539).
 *
 * Data lives here rather than in `TeamTabs.tsx` because a `.tsx` that exports
 * both a component and a const trips `react-refresh/only-export-components`
 * (an error in this repo's flat config). Keeping it separate also makes the
 * hrefs unit-testable without rendering.
 *
 * Mirrors `pages/admin/admin-nav.ts`: absolute hrefs so `NavLink` active
 * matching is unambiguous, and `end` on the index tab so it is not marked
 * active on every child path.
 */
export interface TeamTab {
  label: string
  /** Absolute path, built from the resolved team id. */
  href: string
  /** `end` for the index tab so child routes don't keep it active. */
  end?: boolean
}

/** The fields of a team the tab bar reads. */
export type TeamTabsSource = Pick<Team, 'id' | 'access'>

/**
 * The tabs for one team (#542, #1817, #1714):
 * - `member`: Overview, Projects, Analytics, Settings.
 * - `shared`: Overview, Projects (read-only content; no Analytics or Settings).
 * - `manager`: Overview, Settings (management only; no content tabs).
 * - `manager_shared`: Overview, Projects, Settings (no member-only Analytics).
 */
export function teamTabsFor(team: TeamTabsSource): TeamTab[] {
  const base = `/teams/${team.id}`
  const tabs: TeamTab[] = [{ label: 'Overview', href: base, end: true }]
  if (hasTeamContentAccess(team)) {
    tabs.push({ label: 'Projects', href: `${base}/projects` })
  }
  if (isTeamMember(team)) {
    tabs.push({ label: 'Analytics', href: `${base}/analytics` })
  }
  if (hasTeamManagementAccess(team)) {
    tabs.push({ label: 'Settings', href: `${base}/settings` })
  }
  return tabs
}

/**
 * The tab a team path is on, other than the index tab: `/teams/t1/projects/x`
 * is on Projects. `undefined` on the team's own page (Overview) and on a path
 * no tab covers.
 */
export function activeTeamTab(
  team: TeamTabsSource,
  pathname: string
): TeamTab | undefined {
  return teamTabsFor(team).find(
    tab =>
      !tab.end && (pathname === tab.href || pathname.startsWith(`${tab.href}/`))
  )
}
