import { useEffect, useState } from 'react'

import {
  type TeamOverridePolicy,
  teamOverridePolicyService,
} from '@/services/teamOverridePolicyService'

interface TeamOverridePolicyState {
  /** Null while loading, and when it could not be read. */
  policy: TeamOverridePolicy | null
  loading: boolean
}

/**
 * Which settings the team may have of its own. A failed read blocks nothing on
 * the page: the server refuses what is not allowed.
 */
export function useTeamOverridePolicy(teamId: string): TeamOverridePolicyState {
  const [state, setState] = useState<
    TeamOverridePolicyState & { teamId: string }
  >({ teamId, policy: null, loading: true })

  useEffect(() => {
    let cancelled = false
    teamOverridePolicyService
      .get(teamId)
      .then(policy => {
        if (!cancelled) setState({ teamId, policy, loading: false })
      })
      .catch((error: unknown) => {
        console.error('Failed to load the team override policy', error)
        if (!cancelled) setState({ teamId, policy: null, loading: false })
      })
    return () => {
      cancelled = true
    }
  }, [teamId])

  // Until the effect has run for a new team, the state is the previous team's.
  return state.teamId === teamId ? state : { policy: null, loading: true }
}
