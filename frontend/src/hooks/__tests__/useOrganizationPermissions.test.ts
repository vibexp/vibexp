import { renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import {
  type CurrentUserOrganization,
  useCurrentOrganization,
  useOrganizationPermissions,
} from '../useOrganizationPermissions'

const auth = vi.hoisted(() => ({
  user: null as { organizations: CurrentUserOrganization[] } | null,
}))

vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: auth.user }),
}))

function org(
  overrides: Partial<CurrentUserOrganization>
): CurrentUserOrganization {
  return {
    id: 'org-1',
    name: 'Acme',
    slug: 'acme',
    status: 'active',
    role: 'member',
    permissions: [],
    default_team_id: null,
    ...overrides,
  }
}

describe('useOrganizationPermissions', () => {
  beforeEach(() => {
    auth.user = null
  })

  it('fails closed with no signed-in user', () => {
    const { result } = renderHook(() => useOrganizationPermissions())
    expect(result.current.can('org.member.remove')).toBe(false)
  })

  it('fails closed for an explicit null organization', () => {
    auth.user = {
      organizations: [org({ permissions: ['org.member.remove'] })],
    }
    const { result } = renderHook(() => useOrganizationPermissions(null))
    expect(result.current.can('org.member.remove')).toBe(false)
  })

  it('reads the current organization from /auth/me by default', () => {
    auth.user = {
      organizations: [org({ permissions: ['org.member.role.update'] })],
    }
    const { result } = renderHook(() => useOrganizationPermissions())
    expect(result.current.can('org.member.role.update')).toBe(true)
    expect(result.current.can('org.member.remove')).toBe(false)
  })

  it('grants what the array grants, whatever the role says', () => {
    const { result } = renderHook(() =>
      useOrganizationPermissions(
        org({ role: 'member', permissions: ['org.member.remove'] })
      )
    )
    expect(result.current.can('org.member.remove')).toBe(true)
  })

  it('grants nothing on an empty array, even to an admin or owner', () => {
    for (const role of ['admin', 'owner'] as const) {
      const { result } = renderHook(() =>
        useOrganizationPermissions(org({ role, permissions: [] }))
      )
      expect(result.current.can('org.member.remove')).toBe(false)
      expect(result.current.can('org.member.role.update')).toBe(false)
    }
  })
})

describe('useCurrentOrganization', () => {
  it('is the organization the provider holds', () => {
    auth.user = {
      organizations: [org({ id: 'first' }), org({ id: 'second' })],
    }
    const { result } = renderHook(() => useCurrentOrganization())
    expect(result.current?.id).toBe('first')
  })

  it('is null for a user with no organization', () => {
    auth.user = { organizations: [] }
    const { result } = renderHook(() => useCurrentOrganization())
    expect(result.current).toBeNull()
  })
})
