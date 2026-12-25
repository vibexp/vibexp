import { useCallback } from 'react'

import { AdminSearchPicker } from '@/pages/admin/filters/AdminSearchPicker'
import { useAdminPagedSearch } from '@/pages/admin/filters/useAdminPagedSearch'

import type { OrganizationTeam } from './organizationMembersService'
import { organizationTeamsService } from './organizationTeamsService'

const teamId = (team: OrganizationTeam) => team.id
const teamName = (team: OrganizationTeam) => team.name

/** Paged search over the organization's shared teams (`org.team.manage`). */
export function useOrganizationTeamSearch(organizationId: string) {
  const fetchTeams = useCallback(
    async (search: string | undefined, page: number) => {
      const response = await organizationTeamsService.list(organizationId, {
        page,
        search,
      })
      return { items: response.teams, totalPages: response.total_pages }
    },
    [organizationId]
  )
  return useAdminPagedSearch(fetchTeams, 'Failed to load teams')
}

/** The "All teams" filter of the organization's lists. */
export function OrganizationTeamPicker({
  organizationId,
  value,
  onChange,
  className,
}: Readonly<{
  organizationId: string
  /** The chosen team's id, or '' for every team. */
  value: string
  onChange: (teamId: string) => void
  className?: string
}>) {
  const search = useOrganizationTeamSearch(organizationId)
  return (
    <AdminSearchPicker
      value={value}
      onChange={onChange}
      search={search}
      getId={teamId}
      getLabel={teamName}
      allLabel="All teams"
      selectedFallback="Selected team"
      searchPlaceholder="Search teams…"
      emptyText="No teams found."
      aria-label="Filter by team"
      className={className}
    />
  )
}
