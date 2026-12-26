import { useEffect, useSyncExternalStore } from 'react'

import { useTeam } from '@/contexts/TeamContext'
import type {
  StatusDefinition,
  StatusResourceType,
} from '@/services/statusService'

import {
  getStatusCatalog,
  requestStatusCatalog,
  subscribeStatusCatalog,
} from './statusCatalogStore'

const NO_STATUSES: readonly StatusDefinition[] = []

export interface UseStatusCatalogResult {
  /** System statuses first, then the team's custom ones. Empty until known. */
  statuses: readonly StatusDefinition[]
  /**
   * True until the first answer for this team and resource type arrives —
   * including while the team itself is still resolving. A failed request is an
   * answer: the catalog is then unknown, not pending.
   */
  isLoading: boolean
}

/**
 * The statuses the current team may give a resource of `resourceType`.
 *
 * `undefined` is for a kind that has no catalog (an agent's status is a closed
 * enum): nothing is fetched and nothing is ever loading.
 */
export function useStatusCatalog(
  resourceType: StatusResourceType | undefined
): UseStatusCatalogResult {
  const teamId = useTeam().currentTeam?.id
  const key = teamId && resourceType ? `${teamId}:${resourceType}` : undefined

  useEffect(() => {
    if (key && teamId && resourceType)
      requestStatusCatalog(key, teamId, resourceType)
  }, [key, teamId, resourceType])

  const entry = useSyncExternalStore(subscribeStatusCatalog, () =>
    key ? getStatusCatalog(key) : undefined
  )

  if (!resourceType) return { statuses: NO_STATUSES, isLoading: false }
  return {
    statuses: entry?.statuses ?? NO_STATUSES,
    isLoading: !entry || (entry.statuses === null && !entry.failed),
  }
}
