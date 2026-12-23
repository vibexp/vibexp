import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '@/lib/apiClientGenerated'

export type OrganizationMember = components['schemas']['OrganizationMember']
export type OrganizationMemberList =
  components['schemas']['OrganizationMemberListResponse']
export type OrganizationMemberStatus =
  components['schemas']['OrganizationMemberStatus']
export type OrganizationRole = components['schemas']['OrganizationRole']
export type OrganizationTeam = components['schemas']['OrganizationTeam']

/** A member as a list row: `ListTable` keys its rows on `id`. */
export type OrganizationMemberRow = OrganizationMember & { id: string }

export function toMemberRow(member: OrganizationMember): OrganizationMemberRow {
  return { ...member, id: member.user_id }
}

export interface ListMembersParams {
  status: OrganizationMemberStatus
  page: number
  limit: number
  search?: string
}

/** The largest page the organization's list endpoints accept. */
const MAX_PAGE_SIZE = 100

/**
 * Thin wrappers over the organization member operations (#1739, #1746,
 * #1747). Every call is authorized by the server; the page only hides what
 * the caller's `permissions` say they cannot do.
 */
export const organizationMembersService = {
  listMembers(
    organizationId: string,
    { status, page, limit, search }: ListMembersParams
  ): Promise<OrganizationMemberList> {
    return unwrap(
      generatedClient.GET('/api/v1/organizations/{organization_id}/members', {
        params: {
          path: { organization_id: organizationId },
          query: {
            status,
            page,
            limit,
            search: search === '' ? undefined : search,
          },
        },
      })
    )
  },

  updateRole(
    organizationId: string,
    userId: string,
    role: OrganizationRole
  ): Promise<OrganizationMember> {
    return unwrap(
      generatedClient.PATCH(
        '/api/v1/organizations/{organization_id}/members/{user_id}',
        {
          params: {
            path: { organization_id: organizationId, user_id: userId },
          },
          body: { role },
        }
      )
    )
  },

  async removeMember(
    organizationId: string,
    userId: string,
    newTeamOwnerId?: string
  ): Promise<void> {
    await unwrap(
      generatedClient.DELETE(
        '/api/v1/organizations/{organization_id}/members/{user_id}',
        {
          params: {
            path: { organization_id: organizationId, user_id: userId },
            query: newTeamOwnerId
              ? { new_team_owner_id: newTeamOwnerId }
              : undefined,
          },
        }
      )
    )
  },

  restoreMember(
    organizationId: string,
    userId: string
  ): Promise<OrganizationMember> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/members/{user_id}/restore',
        {
          params: {
            path: { organization_id: organizationId, user_id: userId },
          },
        }
      )
    )
  },

  transferWorkspace(
    organizationId: string,
    userId: string,
    request: { name: string; owner_user_id?: string }
  ): Promise<OrganizationTeam> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/members/{user_id}/transfer-workspace',
        {
          params: {
            path: { organization_id: organizationId, user_id: userId },
          },
          body: request,
        }
      )
    )
  },

  /**
   * Every shared team of the organization (it needs `org.team.manage`),
   * paging through the whole list.
   */
  async listTeams(organizationId: string): Promise<OrganizationTeam[]> {
    const teams: OrganizationTeam[] = []
    for (let page = 1; ; page++) {
      const response = await unwrap(
        generatedClient.GET('/api/v1/organizations/{organization_id}/teams', {
          params: {
            path: { organization_id: organizationId },
            query: { page, limit: MAX_PAGE_SIZE },
          },
        })
      )
      teams.push(...response.teams)
      if (page >= response.total_pages || response.teams.length === 0) {
        return teams
      }
    }
  },

  /**
   * The organization's teams that `userId` owns, which change owner when that
   * person is removed. Filters the whole team list on the owner client-side,
   * since the endpoint has no owner filter.
   */
  async listOwnedTeams(
    organizationId: string,
    userId: string
  ): Promise<OrganizationTeam[]> {
    const teams = await organizationMembersService.listTeams(organizationId)
    return teams.filter(t => t.owner.user_id === userId)
  },
}
