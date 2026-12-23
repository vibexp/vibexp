import { useContext } from 'react'

import { AuthContext } from '@/contexts/AuthContext'

import { type NavGroup, navGroupsFor, type NavItem } from './nav-items'

/**
 * The sidebar groups for the signed-in user. Read straight from the context,
 * not through `useAuth`, so a shell rendered without an `AuthProvider` (as in
 * isolated component tests) gets the groups a user with no organization sees
 * instead of throwing.
 */
export function useNavGroups(): NavGroup[] {
  const user = useContext(AuthContext)?.user
  return navGroupsFor((user?.organizations.length ?? 0) > 0)
}

/** The same entries as one list, for surfaces that ignore the grouping. */
export function useNavItems(): NavItem[] {
  return useNavGroups().flatMap(g => g.items)
}
