import { useEffect, useRef } from 'react'

import {
  type EmbeddingCoverageResponse,
  type EmbeddingProviderResponse,
  embeddingProviderService,
} from '@/services/embeddingProviderService'

/** How often the page reads again while a switch-over is under way. */
export const SWITCH_REFRESH_MS = 10_000

/**
 * Reads the coverage and the providers again while the team's switch waits or
 * runs; a finished switch also deletes the team's own provider. A failed read
 * keeps what is shown, and the next one may work.
 */
export function useSwitchOverRefresh(
  teamId: string,
  switchOver: EmbeddingCoverageResponse['switch_over'] | undefined,
  onRead: (
    coverage: EmbeddingCoverageResponse,
    providers: EmbeddingProviderResponse[]
  ) => void
) {
  const latest = useRef(onRead)
  useEffect(() => {
    latest.current = onRead
  })

  const switching =
    switchOver?.status === 'pending' || switchOver?.status === 'running'
  useEffect(() => {
    if (!switching) return
    let cancelled = false
    const timer = setInterval(() => {
      Promise.all([
        embeddingProviderService.getEmbeddingCoverage(teamId),
        embeddingProviderService.getEmbeddingProviders(teamId),
      ])
        .then(([coverage, providers]) => {
          if (!cancelled) latest.current(coverage, providers)
        })
        .catch((error: unknown) => {
          console.error('Failed to refresh the switch-over', error)
        })
    }, SWITCH_REFRESH_MS)
    return () => {
      cancelled = true
      clearInterval(timer)
    }
  }, [switching, teamId])
}
