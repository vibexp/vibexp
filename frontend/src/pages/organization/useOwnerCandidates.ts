import { useEffect, useState } from 'react'

import type { OrganizationMember } from './organizationMembersService'
import { organizationMembersService } from './organizationMembersService'

/** The most active members a new-owner picker offers. */
const CANDIDATE_LIMIT = 100

/**
 * Active members who could take something over from `excludeUserId`: the
 * people a "new owner" picker offers. Loaded only while `enabled` (the dialog
 * is open). A failed load leaves the list empty, so the picker falls back to
 * its default (the caller) rather than blocking the action.
 */
export function useOwnerCandidates(
  organizationId: string,
  excludeUserId: string | undefined,
  enabled: boolean
): OrganizationMember[] {
  const [candidates, setCandidates] = useState<OrganizationMember[]>([])

  useEffect(() => {
    if (!enabled || !excludeUserId) return
    let cancelled = false
    organizationMembersService
      .listMembers(organizationId, {
        status: 'active',
        page: 1,
        limit: CANDIDATE_LIMIT,
      })
      .then(response => {
        if (cancelled) return
        setCandidates(response.members.filter(m => m.user_id !== excludeUserId))
      })
      .catch((error: unknown) => {
        if (cancelled) return
        console.error('Failed to load the organization members:', error)
        setCandidates([])
      })
    return () => {
      cancelled = true
    }
  }, [organizationId, excludeUserId, enabled])

  return candidates
}
