import type { components } from '@vibexp/api-client'
import { useCallback, useMemo } from 'react'

import { useAuth } from '@/contexts/useAuth'

/**
 * A permission the server may grant in an organization.
 *
 * Derived from the generated client, so this union IS the backend's
 * organization matrix (#1738): a typo or a permission the server does not
 * publish is a compile error, not a silently-false check.
 */
export type OrganizationPermission =
  components['schemas']['OrganizationPermission']

export type CurrentUserOrganization =
  components['schemas']['CurrentUserOrganization']

/**
 * The organization the signed-in user works in: the first one `/auth/me`
 * lists, which is the instance's default organization. There is no
 * organization switcher, so this is the one the Organization area shows.
 */
export function useCurrentOrganization(): CurrentUserOrganization | null {
  const { user } = useAuth()
  return user?.organizations[0] ?? null
}

export interface UseOrganizationPermissionsResult {
  /** Whether the organization grants `permission` to the current user. */
  can: (permission: OrganizationPermission) => boolean
}

/**
 * Reads an organization's permissions, as computed by the server.
 *
 * The sibling of `usePermissions` for organizations: the role matrix lives on
 * the backend and is published on every `CurrentUserOrganization`, so this
 * never re-derives anything from `role`. Gating with it is a convenience, the
 * backend authorizes every write regardless.
 *
 * Fails closed: with no organization (`null`, or none on the user), nothing is
 * permitted.
 */
export function useOrganizationPermissions(
  organization?: CurrentUserOrganization | null
): UseOrganizationPermissionsResult {
  const current = useCurrentOrganization()
  const source = organization === undefined ? current : organization
  const permissions = source?.permissions

  const granted = useMemo(
    () => new Set<OrganizationPermission>(permissions ?? []),
    [permissions]
  )

  const can = useCallback(
    (permission: OrganizationPermission) => granted.has(permission),
    [granted]
  )

  return { can }
}
