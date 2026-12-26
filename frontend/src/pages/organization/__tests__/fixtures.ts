import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import type {
  OrganizationInvitation,
  OrganizationInvitationList,
} from '@/services/organizationInvitationService'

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
    status: 'active',
    role: 'member',
    permissions: [],
    default_team_id: null,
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
    // The row actions follow it (#1830): pass what the caller may do there.
    permissions: [],
    ...overrides,
  }
}

export function invitation(
  overrides: Partial<OrganizationInvitation> = {}
): OrganizationInvitation {
  return {
    id: 'inv-1',
    organization_id: ORG_ID,
    inviter_id: ME,
    invitee_email: 'new@example.com',
    role: 'member',
    team_assignments: [],
    token: 'tok-1',
    status: 'pending',
    expires_at: '2999-01-01T10:00:00Z',
    created_at: '2026-12-01T10:00:00Z',
    ...overrides,
  }
}

export function invitationList(
  invitations: OrganizationInvitation[],
  overrides: Partial<OrganizationInvitationList> = {}
): OrganizationInvitationList {
  return {
    invitations,
    total_count: invitations.length,
    page: 1,
    per_page: 20,
    total_pages: 1,
    ...overrides,
  }
}
