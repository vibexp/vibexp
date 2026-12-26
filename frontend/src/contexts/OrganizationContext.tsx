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
import { type NavigateOptions, useNavigate } from 'react-router'

import { STORAGE_KEYS } from '@/constants/storageKeys'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { onTeamForbidden } from '@/lib/teamForbidden'
import { organizationService } from '@/services/organizationService'
import { storage } from '@/utils/storage'

import {
  forgetOrganizationData,
  initialOrganization,
} from './organizationState'
import { useAuth } from './useAuth'

/** The least time between two reads of `/auth/me` that a 403 asked for. */
export const FORBIDDEN_REFRESH_INTERVAL_MS = 30_000

interface OrganizationContextValue {
  /** Null while signed out and for a user with no organization. */
  currentOrganization: CurrentUserOrganization | null
  organizations: readonly CurrentUserOrganization[]
  /**
   * Leaves the current organization for another one of the user and opens `to`,
   * the home page by default. The only way to change organization: it drops
   * everything held of the one being left.
   */
  switchOrganization: (
    organizationId: string,
    to?: string,
    options?: NavigateOptions
  ) => void
}

const OrganizationContext = createContext<OrganizationContextValue | undefined>(
  undefined
)

const NONE: readonly CurrentUserOrganization[] = []

/**
 * Holds which of the user's organizations the app works in. It wraps every
 * route, also those outside the workspace, and holds no team data itself: what
 * does is mounted inside `OrganizationScope`.
 */
export function OrganizationProvider({
  children,
}: Readonly<{ children: ReactNode }>) {
  const { user, refreshUser } = useAuth()
  const navigate = useNavigate()
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const organizations = user?.organizations ?? NONE
  const lastId = user?.last_organization_id

  const currentOrganization = useMemo(
    () =>
      organizations.find(o => o.id === selectedId) ??
      initialOrganization(
        organizations,
        storage.get(STORAGE_KEYS.CURRENT_ORGANIZATION_ID),
        lastId
      ),
    [organizations, selectedId, lastId]
  )

  // Kept once chosen, so an organization that is suspended while it is open
  // shows that instead of turning into another one.
  const currentId = currentOrganization?.id
  useEffect(() => {
    if (!currentId) return
    setSelectedId(currentId)
    storage.set(STORAGE_KEYS.CURRENT_ORGANIZATION_ID, currentId)
  }, [currentId])

  // A team request that is refused may mean the organization was suspended.
  const lastRefresh = useRef(-Infinity)
  useEffect(
    () =>
      onTeamForbidden(() => {
        const now = Date.now()
        if (now - lastRefresh.current < FORBIDDEN_REFRESH_INTERVAL_MS) return
        lastRefresh.current = now
        void refreshUser()
      }),
    [refreshUser]
  )

  const switchOrganization = useCallback(
    (organizationId: string, to = '/', options?: NavigateOptions) => {
      forgetOrganizationData()
      setSelectedId(organizationId)
      organizationService
        .rememberLastOrganization(organizationId)
        .catch((error: unknown) => {
          console.error('Failed to remember the last organization:', error)
        })
      void navigate(to, options)
    },
    [navigate]
  )

  const value = useMemo(
    () => ({ currentOrganization, organizations, switchOrganization }),
    [currentOrganization, organizations, switchOrganization]
  )
  return (
    <OrganizationContext.Provider value={value}>
      {children}
    </OrganizationContext.Provider>
  )
}

export function useOrganization(): OrganizationContextValue {
  const context = useContext(OrganizationContext)
  if (context === undefined) {
    throw new Error('useOrganization must be used within OrganizationProvider')
  }
  return context
}
