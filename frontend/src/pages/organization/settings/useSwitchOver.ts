import { useCallback, useEffect, useRef, useState } from 'react'

import { getErrorMessage } from '@/utils/errorHandling'

import type { EmbeddingSwitchOver } from './embeddingProviderService'
import { organizationEmbeddingService } from './embeddingProviderService'
import { isUnderWay } from './switchOver'

/** The API asks for five seconds or slower. */
export const SWITCH_POLL_INTERVAL_MS = 5000

/**
 * The state of the switch of an organization's teams, read again every five
 * seconds while one is under way. A failed refresh keeps the last state and
 * tries again; only a failed first read has nothing to show.
 */
export function useSwitchOver(organizationId: string) {
  const [over, setOver] = useState<EmbeddingSwitchOver | null>(null)
  const [error, setError] = useState<string | null>(null)
  // Counts the finished reads, so a failed one schedules the next as well.
  const [reads, setReads] = useState(0)
  // A read that started before a newer read or a start must not replace it.
  const latest = useRef(0)

  const load = useCallback(async () => {
    const id = ++latest.current
    try {
      const next =
        await organizationEmbeddingService.getSwitchOver(organizationId)
      if (id !== latest.current) return
      setOver(next)
      setError(null)
    } catch (err) {
      if (id !== latest.current) return
      setError(getErrorMessage(err, 'Failed to load the state of the teams'))
    }
    setReads(count => count + 1)
  }, [organizationId])

  useEffect(() => {
    void load()
    return () => {
      latest.current++
    }
  }, [load])

  const polling = over !== null && isUnderWay(over)
  useEffect(() => {
    if (!polling) return
    const timer = setTimeout(() => {
      void load()
    }, SWITCH_POLL_INTERVAL_MS)
    return () => {
      clearTimeout(timer)
    }
  }, [polling, reads, load])

  /** Throws when the start is refused; the state stays as it was then. */
  const start = async (teamIds: string[] | null) => {
    const next = await organizationEmbeddingService.startSwitchOver(
      organizationId,
      teamIds
    )
    latest.current++
    setOver(next)
    setError(null)
    setReads(count => count + 1)
  }

  return { over, error, reload: load, start }
}
