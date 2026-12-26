import type {
  StatusDefinition,
  StatusResourceType,
} from '@/services/statusService'
import { statusService } from '@/services/statusService'

/*
 * The team's status catalog, shared by every reader on the page.
 *
 * A status badge sits in every row of a list, next to the filter that offers
 * the same vocabulary and the URL guard that checks against it. Each of those
 * fetching for itself would be one request per row, so the answer is held here
 * once per team and resource type and every mounted reader subscribes to it.
 *
 * `useStatuses` reads the same endpoint for the settings page that manages
 * the catalog, and is deliberately not this: it takes an explicit team (the
 * one in the settings URL), fetches for its one caller, and exposes the error
 * and a `reload` — what an editor of the list needs, and the opposite of what
 * dozens of read-only consumers on one page need.
 *
 * It is a cache with a short memory on purpose. A reader that mounts more than
 * `FRESH_FOR_MS` after the last request started asks again, and keeps showing
 * the answer it has until the new one lands — so a status created on the
 * settings page is offered by the next form that opens, with no invalidation
 * call for the two pages to keep in step.
 */

/** How long an answer is reused without asking again. */
export const FRESH_FOR_MS = 5000

export interface StatusCatalogEntry {
  /** The last answer, kept while a newer request is in flight or has failed. */
  readonly statuses: readonly StatusDefinition[] | null
  readonly inFlight: boolean
  /** The latest request failed. */
  readonly failed: boolean
  readonly startedAt: number
}

const entries = new Map<string, StatusCatalogEntry>()
const listeners = new Set<() => void>()
// Bumped by `resetStatusCatalog`, so a request started before a reset never
// writes into the fresh cache.
let generation = 0

export function subscribeStatusCatalog(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

function store(key: string, entry: StatusCatalogEntry) {
  entries.set(key, entry)
  listeners.forEach(listener => {
    listener()
  })
}

export function requestStatusCatalog(
  key: string,
  teamId: string,
  resourceType: StatusResourceType
) {
  const current = entries.get(key)
  if (current?.inFlight) return
  if (current && Date.now() - current.startedAt < FRESH_FOR_MS) return
  const startedAt = Date.now()
  const requestGeneration = generation
  const settle = (entry: StatusCatalogEntry) => {
    if (requestGeneration === generation) store(key, entry)
  }
  const previous = current?.statuses ?? null
  store(key, { statuses: previous, inFlight: true, failed: false, startedAt })
  statusService
    .list(teamId, resourceType)
    .then(statuses => {
      settle({ statuses, inFlight: false, failed: false, startedAt })
    })
    .catch(() => {
      settle({
        statuses: previous,
        inFlight: false,
        failed: true,
        startedAt,
      })
    })
}

/** Forgets every answer, also those still on their way: the user switched organization. */
export function resetStatusCatalog() {
  generation += 1
  entries.clear()
  listeners.forEach(listener => {
    listener()
  })
}

export function getStatusCatalog(key: string): StatusCatalogEntry | undefined {
  return entries.get(key)
}
