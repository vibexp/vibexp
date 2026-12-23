import { useEffect, useState } from 'react'

import type { OrganizationMember } from './organizationMembersService'
import { organizationTeamsService } from './organizationTeamsService'

export const MEMBER_SEARCH_DEBOUNCE_MS = 300

interface MemberSearchState {
  members: OrganizationMember[]
  loading: boolean
  failed: boolean
}

/**
 * The organization directory searched on the server once typing pauses, for
 * the member pickers (the new team's owner, adding people to a team). Runs
 * only while `enabled`, and drops a response that a newer query superseded.
 */
export function useOrganizationMemberSearch({
  organizationId,
  query,
  enabled,
}: {
  organizationId: string
  query: string
  enabled: boolean
}): MemberSearchState {
  const [members, setMembers] = useState<OrganizationMember[]>([])
  const [loading, setLoading] = useState(false)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    if (!enabled) return
    let cancelled = false
    setLoading(true)
    const timer = setTimeout(() => {
      organizationTeamsService
        .searchMembers(organizationId, query.trim())
        .then(result => {
          if (cancelled) return
          setMembers(result)
          setFailed(false)
        })
        .catch((err: unknown) => {
          if (cancelled) return
          console.error('Failed to search the organization members:', err)
          setMembers([])
          setFailed(true)
        })
        .finally(() => {
          if (!cancelled) setLoading(false)
        })
    }, MEMBER_SEARCH_DEBOUNCE_MS)
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [enabled, query, organizationId])

  return { members, loading, failed }
}
