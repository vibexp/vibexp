import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'

import type {
  OrganizationMember,
  OrganizationMemberList,
  OrganizationTeam,
} from '../organizationMembersService'

export const ORG_ID = 'org-1'
export const ME = 'user-me'

export function organization(
  overrides: Partial<CurrentUserOrganization> = {}
): CurrentUserOrganization {
  return {
    id: ORG_ID,
    name: 'Acme',
    slug: 'acme',
    role: 'member',
    permissions: [],
    ...overrides,
  }
}

export function member(
  overrides: Partial<OrganizationMember> = {}
): OrganizationMember {
  return {
    user_id: 'user-ada',
    email: 'ada@example.com',
    name: 'Ada',
    avatar_url: null,
    role: 'member',
    team_count: 2,
    joined_at: '2026-10-01T10:00:00Z',
    ...overrides,
  }
}

export function memberList(
  members: OrganizationMember[],
  overrides: Partial<OrganizationMemberList> = {}
): OrganizationMemberList {
  return {
    members,
    total_count: members.length,
    page: 1,
    per_page: 20,
    total_pages: 1,
    ...overrides,
  }
}

export function team(
  overrides: Partial<OrganizationTeam> = {}
): OrganizationTeam {
  return {
    id: 'team-1',
    name: 'Platform',
    slug: 'platform',
    description: '',
    owner: { user_id: 'user-ada', name: 'Ada', email: 'ada@example.com' },
    member_count: 3,
    created_at: '2026-10-01T10:00:00Z',
    ...overrides,
  }
}
