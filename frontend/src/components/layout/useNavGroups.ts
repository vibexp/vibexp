import { useContext } from 'react'

import { AuthContext } from '@/contexts/AuthContext'
import { useOptionalTeam } from '@/contexts/useOptionalTeam'
import { isSharedTeamAccess } from '@/hooks/usePermissions'

import { type NavGroup, navGroupsFor, type NavItem } from './nav-items'

/**
 * The sidebar groups for the signed-in user and active team. Read straight
 * from contexts rather than throwing hooks, so isolated component tests
 * without providers still render safely.
 */
export function useNavGroups(): NavGroup[] {
  const user = useContext(AuthContext)?.user
  const currentTeam = useOptionalTeam()?.currentTeam
  return navGroupsFor(
    (user?.organizations.length ?? 0) > 0,
    isSharedTeamAccess(currentTeam)
  )
}

/** The same entries as one list, for surfaces that ignore the grouping. */
export function useNavItems(): NavItem[] {
  return useNavGroups().flatMap(g => g.items)
}
