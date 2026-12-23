import { useEffect, useState } from 'react'

import type { OrganizationTeam } from './organizationMembersService'
import { organizationMembersService } from './organizationMembersService'

/**
 * The organization's shared teams, loaded only while `enabled` (the caller
 * holds `org.team.manage`, which the endpoint needs). A failed load leaves
 * the list empty: invitations can still be sent without team assignments.
 */
export function useOrganizationTeams(
  organizationId: string,
  enabled: boolean
): OrganizationTeam[] {
  const [teams, setTeams] = useState<OrganizationTeam[]>([])

  useEffect(() => {
    if (!enabled) return
    let cancelled = false
    organizationMembersService
      .listTeams(organizationId)
      .then(result => {
        if (!cancelled) setTeams(result)
      })
      .catch((error: unknown) => {
        if (cancelled) return
        console.error('Failed to load the organization teams:', error)
        setTeams([])
      })
    return () => {
      cancelled = true
    }
  }, [organizationId, enabled])

  return teams
}
