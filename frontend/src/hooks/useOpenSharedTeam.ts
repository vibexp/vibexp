import type { MouseEvent } from 'react'
import { useCallback } from 'react'

import { useTeam } from '@/contexts/TeamContext'

/**
 * True only for an unmodified primary (left) click that has not already been
 * handled. Modified clicks (Cmd/Ctrl/Shift/Alt) and middle clicks are left to
 * the browser (e.g. open in new tab) without switching the current tab's team.
 */
export function isPlainLeftClick(
  event: Pick<
    MouseEvent,
    | 'defaultPrevented'
    | 'button'
    | 'metaKey'
    | 'ctrlKey'
    | 'shiftKey'
    | 'altKey'
  >
): boolean {
  return (
    !event.defaultPrevented &&
    event.button === 0 &&
    !event.metaKey &&
    !event.ctrlKey &&
    !event.shiftKey &&
    !event.altKey
  )
}

/**
 * Returns a callback that switches the active team to a shared source team
 * before navigating to one of its resources (e.g. from search results, AI
 * Summary sources, or the Command Palette, #1715).
 *
 * Switches synchronously when the team is already in `TeamContext.teams` so
 * the destination detail page immediately loads under the shared team's
 * read-only view, and falls back to `refreshTeams` if the share arrived after
 * initial load.
 */
export function useOpenSharedTeam(): (targetTeamId: string) => void {
  const { currentTeam, teams, setCurrentTeam, refreshTeams } = useTeam()

  return useCallback(
    (targetTeamId: string) => {
      if (!targetTeamId || targetTeamId === currentTeam?.id) return
      const targetTeam = teams.find(team => team.id === targetTeamId)
      if (targetTeam) {
        setCurrentTeam(targetTeam)
        return
      }
      void Promise.resolve(refreshTeams())
        .then(refreshed => {
          if (!Array.isArray(refreshed)) return
          const found = refreshed.find(team => team.id === targetTeamId)
          if (found) setCurrentTeam(found)
        })
        .catch((error: unknown) => {
          console.warn(
            'Failed to refresh teams when opening shared resource:',
            error
          )
        })
    },
    [currentTeam?.id, teams, setCurrentTeam, refreshTeams]
  )
}
