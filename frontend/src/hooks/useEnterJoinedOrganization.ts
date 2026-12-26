import { useCallback } from 'react'

import { STORAGE_KEYS } from '@/constants/storageKeys'
import { useOrganization } from '@/contexts/OrganizationContext'
import { useAuth } from '@/contexts/useAuth'
import type { AcceptInvitationResponse } from '@/services/teamService'
import { teamService } from '@/services/teamService'
import { welcomeName } from '@/utils/invitationDisplay'
import { sessionStore } from '@/utils/storage'

/** Only the answer to an organization invitation names the organization. */
async function organizationOf(
  joined: AcceptInvitationResponse
): Promise<string | undefined> {
  if (joined.organization_id) return joined.organization_id
  try {
    return (await teamService.getTeamDetails(joined.team_id)).organization_id
  } catch (error) {
    console.error('Failed to look up the joined team:', error)
    return undefined
  }
}

/**
 * After an invitation was accepted, switches to its organization and opens the
 * joined team there. Resolves to false, having done nothing, when the user
 * already works in that organization.
 */
export function useEnterJoinedOrganization() {
  const { refreshUser } = useAuth()
  const { currentOrganization, switchOrganization } = useOrganization()
  const currentId = currentOrganization?.id

  return useCallback(
    async (joined: AcceptInvitationResponse): Promise<boolean> => {
      const organizationId = await organizationOf(joined)
      if (!organizationId || organizationId === currentId) return false
      // The session does not list the organization until it is read again.
      await refreshUser()
      sessionStore.set(STORAGE_KEYS.INVITATION_JUST_ACCEPTED, {
        team_id: joined.team_id,
        team_name: joined.team_name,
        welcome_name: welcomeName(joined),
      })
      switchOrganization(organizationId, `/teams/${joined.team_id}`)
      return true
    },
    [currentId, refreshUser, switchOrganization]
  )
}
