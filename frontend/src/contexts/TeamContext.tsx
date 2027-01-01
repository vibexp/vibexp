import type { ReactNode } from 'react'
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react'

import { useCurrentOrganization } from '@/hooks/useOrganizationPermissions'
import { isSharedTeamAccess } from '@/hooks/usePermissions'

import { STORAGE_KEYS } from '../constants/storageKeys'
import type { Team } from '../services/teamService'
import { teamService } from '../services/teamService'
import { sessionStore, storage } from '../utils/storage'

export interface TeamContextValue {
  currentTeam: Team | null
  teams: Team[]
  setCurrentTeam: (team: Team) => void
  /**
   * Refetch the user's teams. Returns the newly fetched list so callers that
   * need to react to the post-refresh state (e.g. switch to a just-joined
   * team) can do so without a second round-trip. The internal state is also
   * mutated as before, so existing callers that ignore the return value still
   * work.
   */
  refreshTeams: () => Promise<Team[]>
  isLoading: boolean
}

const TeamContext = createContext<TeamContextValue | undefined>(undefined)

interface TeamProviderProps {
  children: ReactNode
}

/**
 * Holds the user's teams in the current organization and which one is open.
 * Mounted inside `OrganizationScope`, so it never outlives the organization.
 */
export function TeamProvider({ children }: Readonly<TeamProviderProps>) {
  const organization = useCurrentOrganization()
  const organizationId = organization?.id
  const defaultTeamId = organization?.default_team_id
  const [currentTeam, setCurrentTeam] = useState<Team | null>(null)
  const [teams, setTeams] = useState<Team[]>([])
  const [isLoading, setIsLoading] = useState(true)

  // A list that arrives after the organization was left must not write its team
  // into storage, where the next organization reads it.
  const mounted = useRef(false)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])

  // Fetch teams function (extracted for reuse; also serves as `refreshTeams`)
  const fetchTeams = useCallback(async (): Promise<Team[]> => {
    try {
      setIsLoading(true)
      const fetchedTeams = await teamService.getTeams(organizationId)
      if (!mounted.current) return fetchedTeams
      setTeams(fetchedTeams)

      // Try to load team from localStorage
      const storedTeamId = getStoredTeamId()

      // Prefer the stored team (if still accessible), then `default_team_id`,
      // then a member team before falling back to a shared team (#1714).
      const start =
        fetchedTeams.find(t => t.id === storedTeamId) ??
        fetchedTeams.find(t => t.id === defaultTeamId) ??
        fetchedTeams.find(t => !isSharedTeamAccess(t)) ??
        fetchedTeams.at(0)
      if (start) {
        setCurrentTeam(start)
        if (start.id !== storedTeamId) saveTeamId(start.id)
      }
      return fetchedTeams
    } catch (error) {
      console.error('Failed to fetch teams:', error)
      return []
    } finally {
      setIsLoading(false)
    }
  }, [organizationId, defaultTeamId])

  // Fetch teams on mount
  useEffect(() => {
    void fetchTeams()
  }, [fetchTeams])

  const value = useMemo<TeamContextValue>(
    () => ({
      currentTeam,
      teams,
      setCurrentTeam: (team: Team) => {
        if (organizationId && team.organization_id !== organizationId) {
          console.error('Not opening a team of another organization:', team.id)
          return
        }
        setCurrentTeam(team)
        saveTeamId(team.id)
      },
      refreshTeams: fetchTeams,
      isLoading,
    }),
    [currentTeam, teams, isLoading, fetchTeams, organizationId]
  )

  return <TeamContext.Provider value={value}>{children}</TeamContext.Provider>
}

export function useTeam(): TeamContextValue {
  const context = useContext(TeamContext)
  if (context === undefined) {
    throw new Error('useTeam must be used within TeamProvider')
  }
  return context
}

// Helper functions for storage operations with fallbacks
function getStoredTeamId(): string | null {
  try {
    const value = storage.get(STORAGE_KEYS.CURRENT_TEAM_ID)
    if (value) return value
    return null
  } catch (error) {
    console.error('Failed to read from storage:', error)
    try {
      const value = sessionStore.get(STORAGE_KEYS.CURRENT_TEAM_ID)
      if (value) return value
      return null
    } catch (sessionError) {
      console.error('Failed to read from session storage:', sessionError)
      return null
    }
  }
}

function saveTeamId(teamId: string): void {
  try {
    storage.set(STORAGE_KEYS.CURRENT_TEAM_ID, teamId)
  } catch (error) {
    console.error('Failed to write to storage:', error)
    try {
      sessionStore.set(STORAGE_KEYS.CURRENT_TEAM_ID, teamId)
    } catch (sessionError) {
      console.error('Failed to write to session storage:', sessionError)
    }
  }
}
