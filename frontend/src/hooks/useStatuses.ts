import { useCallback, useEffect, useState } from 'react'

import type { StatusApi } from '@/services/statusApi'
import type {
  StatusDefinition,
  StatusResourceType,
} from '@/services/statusService'

interface UseStatusesResult {
  /** System statuses first, then the custom ones. */
  statuses: StatusDefinition[]
  /** True until the first answer for this owner and resource type arrives. */
  isLoading: boolean
  /** The failure of the latest request, or null. */
  error: unknown
  /** Refetches in place: the current list stays on screen meanwhile. */
  reload: () => void
}

interface Loaded {
  api: StatusApi
  resourceType: StatusResourceType
  statuses: StatusDefinition[]
  error: unknown
}

/**
 * The statuses a team or an organization (#1765) defines for `resourceType`.
 * Memoize `api`: a new one starts over.
 *
 * Same contract as `useTypes`, with one deliberate difference: the owner is
 * an argument rather than the ambient `useTeam()` one. Team settings pages act on
 * the team resolved from the URL (#584), which on a cold deep-link is not yet
 * the ambient team when the first effect runs.
 */
export function useStatuses(
  api: StatusApi,
  resourceType: StatusResourceType
): UseStatusesResult {
  const [loaded, setLoaded] = useState<Loaded | null>(null)
  const [version, setVersion] = useState(0)

  useEffect(() => {
    let cancelled = false
    api
      .list(resourceType)
      .then(statuses => {
        if (!cancelled) setLoaded({ api, resourceType, statuses, error: null })
      })
      .catch((error: unknown) => {
        if (!cancelled) setLoaded({ api, resourceType, statuses: [], error })
      })
    return () => {
      cancelled = true
    }
  }, [api, resourceType, version])

  const reload = useCallback(() => {
    setVersion(current => current + 1)
  }, [])

  // An answer for another owner or resource type is not this one's: until the
  // matching answer lands the hook reports loading rather than stale rows.
  const current =
    loaded?.api === api && loaded.resourceType === resourceType ? loaded : null

  return {
    statuses: current?.statuses ?? [],
    isLoading: current === null,
    error: current?.error ?? null,
    reload,
  }
}
