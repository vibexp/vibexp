import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useParams } from 'react-router'

import { useBreadcrumbLeaf } from '@/components/layout/ShellContext'
import { Skeleton } from '@/components/ui/skeleton'
import { useTeam } from '@/contexts/TeamContext'
import {
  useCurrentOrganization,
  useOrganizationPermissions,
} from '@/hooks/useOrganizationPermissions'
import { hasTeamContentAccess } from '@/hooks/usePermissions'
import { OtherOrganizationTeam } from '@/pages/teams/OtherOrganizationTeam'
import { activeTeamTab } from '@/pages/teams/team-tabs'
import { TeamRoutes } from '@/pages/teams/TeamRoutes'
import { TeamScopeHeader } from '@/pages/teams/TeamScopeHeader'
import { TeamTabs } from '@/pages/teams/TeamTabs'
import { TeamUnavailable } from '@/pages/teams/TeamUnavailable'
import type { Team } from '@/services/teamService'
import { teamService } from '@/services/teamService'
import { ApiError } from '@/types/errors'

type FallbackResolution =
  | { id: string; status: 'loading' }
  | { id: string; status: 'loaded'; team: Team }
  | { id: string; status: 'unavailable' }

/**
 * Layout owning the `:id` in `/teams/:id/**` (#539).
 *
 * Responsibilities, in order:
 *  1. Resolve the team named by the URL — **not** the ambient current team.
 *  2. Fail closed if the user is not a member, or the id does not exist.
 *  3. Sync `TeamContext.currentTeam` to the URL's team, so the rest of the app
 *     (header switcher, project scope) agrees with the address bar — unless
 *     the user only manages the team and cannot read its content (#1817).
 *  4. Render the team chrome (page header + tab bar) around the nested routes.
 *
 * Mirrors the `AdminShell` + `AdminRoutes` pairing rather than using
 * `<Outlet>`, which appears nowhere in this codebase.
 *
 * The chrome is one header block — escape hatch, identity, actions, tabs — with
 * the routes below it, so the tab bar reads as the seam between page chrome and
 * page content (#666).
 */
export function TeamScopeLayout() {
  const { id } = useParams<{ id: string }>()
  const { teams, currentTeam, setCurrentTeam, isLoading, refreshTeams } =
    useTeam()

  // Bumped whenever a header action changes the team or its roster, so the
  // active tab reloads its own data. The header owns the modals (it renders on
  // every team route); the tabs own their data — this is the seam between them.
  const [reloadToken, setReloadToken] = useState(0)
  const handleTeamChanged = useCallback(() => {
    setReloadToken(token => token + 1)
    void refreshTeams()
  }, [refreshTeams])

  const [fallback, setFallback] = useState<FallbackResolution | null>(null)

  // Finding the id in the team list avoids a request for teams the user belongs
  // to (or reads as a non-manager). For a shared team viewed by an org manager
  // (`org.team.manage`), GET /api/v1/teams always returns `access: 'shared'`
  // with empty permissions, so we still fetch GET /api/v1/teams/{id} to obtain
  // `access: 'manager_shared'` and management permissions.
  const teamFromList = useMemo(
    () => teams.find(team => team.id === id) ?? null,
    [teams, id]
  )

  // A team of another organization is never opened here, only named as such.
  const organization = useCurrentOrganization()
  const { can: canOrg } = useOrganizationPermissions(organization)
  const needsManagerUpgrade =
    teamFromList !== null &&
    teamFromList.access === 'shared' &&
    canOrg('org.team.manage')

  const matchedFallback = fallback?.id === id ? fallback : null
  const fallbackTeam =
    matchedFallback?.status === 'loaded' ? matchedFallback.team : null
  const foreign =
    fallbackTeam !== null &&
    organization !== null &&
    fallbackTeam.organization_id !== organization.id
  const resolvedListTeam = needsManagerUpgrade ? null : teamFromList
  const team = resolvedListTeam ?? (foreign ? null : fallbackTeam)

  // "VibeXP / Teams / <team> / Projects": the team, then the tab on screen
  // (the Overview tab is the team's own page, so it adds no crumb).
  const { pathname } = useLocation()
  const activeTab = team ? activeTeamTab(team, pathname) : undefined
  useBreadcrumbLeaf(team ? [team.name, activeTab?.label] : null)

  // A stale list (team joined in another tab) or a shared team viewed by an org
  // manager must resolve from GET /api/v1/teams/{id}. A 403/404 from here is
  // authoritative: no access, or no such team.
  const needsFallbackFetch =
    !isLoading && Boolean(id) && (teamFromList === null || needsManagerUpgrade)
  const requestSeq = useRef(0)
  useEffect(() => {
    if (!needsFallbackFetch || !id) return

    const seq = ++requestSeq.current
    setFallback({ id, status: 'loading' })

    teamService
      .getTeamDetails(id)
      .then(fetched => {
        if (seq !== requestSeq.current) return
        setFallback({ id, status: 'loaded', team: fetched })
      })
      .catch((error: unknown) => {
        if (seq !== requestSeq.current) return
        // Anything else (network, 5xx) is also unrenderable for this scope;
        // log it so a genuine outage isn't reported to the user as "no access".
        if (!(error instanceof ApiError && [403, 404].includes(error.status))) {
          console.error('Failed to resolve team for /teams/:id', error)
        }
        setFallback({ id, status: 'unavailable' })
      })

    return () => {
      // Invalidate in-flight work for a previous id.
      requestSeq.current++
    }
  }, [id, needsFallbackFetch])

  // Keep the ambient team pointing at the URL's team (epic #536 decision 3:
  // this persists, so leaving the subtree leaves you in that team). Comparing
  // ids first is what stops the effect re-running on the context change it
  // just caused.
  //
  // Not for a team the user only manages (#1817): the ambient team drives the
  // sidebar's resource navigation and the project scope, which are content and
  // answer 403 to a manager. The user's previous current team stays.
  useEffect(() => {
    if (team && hasTeamContentAccess(team) && currentTeam?.id !== team.id) {
      setCurrentTeam(team)
    }
  }, [team, currentTeam?.id, setCurrentTeam])

  // Never 404 while the team list is still hydrating or while a fallback fetch
  // (stale list or manager_shared upgrade) has not settled yet.
  const awaitingFallback =
    needsFallbackFetch &&
    (matchedFallback === null || matchedFallback.status === 'loading')
  if (isLoading || awaitingFallback) {
    return (
      <div className="space-y-6" data-testid="team-scope-loading">
        <Skeleton className="h-9 w-64" />
        <Skeleton className="h-8 w-full max-w-md" />
        <Skeleton className="h-64 w-full" />
      </div>
    )
  }

  if (!team && foreign) {
    return (
      <OtherOrganizationTeam organizationId={fallbackTeam.organization_id} />
    )
  }

  if (!team) {
    return <TeamUnavailable />
  }

  return (
    <div>
      <TeamScopeHeader team={team} onTeamChanged={handleTeamChanged} />
      {/* The rule under the tabs is the seam into the content, so it runs the
          full width of the main region: the negative inline margins cancel the
          app shell's horizontal padding, and the inner div puts it back so the
          tabs still line up with the title above them. The `max-w-screen-xl`
          cap in `components/layout/Layout.tsx` still applies — the layout keeps
          owning the container and nothing overflows. */}
      <div className="border-border -mx-4 border-b md:-mx-6 lg:-mx-8">
        <div className="px-4 md:px-6 lg:px-8">
          <TeamTabs team={team} />
        </div>
      </div>
      <div className="pt-6">
        <TeamRoutes team={team} reloadToken={reloadToken} />
      </div>
    </div>
  )
}
