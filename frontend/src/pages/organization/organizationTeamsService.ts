import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '@/lib/apiClientGenerated'

import type {
  OrganizationMember,
  OrganizationTeam,
} from './organizationMembersService'

export type OrganizationTeamList =
  components['schemas']['OrganizationTeamListResponse']
export type Team = components['schemas']['Team']

/** Rows per page on the Teams page. */
export const TEAMS_PAGE_SIZE = 20
/** How many members the owner picker offers per search. */
const OWNER_SEARCH_LIMIT = 20

export interface CreateOrganizationTeamParams {
  organizationId: string
  name: string
  description: string
  /** Left out when the caller owns the team: the server defaults to them. */
  ownerId?: string
}

/**
 * The calls behind the organization's Teams page (#1751). Every one is
 * authorized by the server; the page only hides what the caller's
 * organization `permissions` say they cannot do.
 */
export const organizationTeamsService = {
  /** One page of the organization's shared teams (needs `org.team.manage`). */
  list(
    organizationId: string,
    { page, search }: { page: number; search?: string }
  ): Promise<OrganizationTeamList> {
    return unwrap(
      generatedClient.GET('/api/v1/organizations/{organization_id}/teams', {
        params: {
          path: { organization_id: organizationId },
          query: {
            page,
            limit: TEAMS_PAGE_SIZE,
            search: search === '' ? undefined : search,
          },
        },
      })
    )
  },

  /** Creates a team in the organization, owned by `ownerId` or the caller. */
  create({
    organizationId,
    name,
    description,
    ownerId,
  }: CreateOrganizationTeamParams): Promise<Team> {
    return unwrap(
      generatedClient.POST('/api/v1/teams', {
        body: {
          name,
          description,
          organization_id: organizationId,
          ...(ownerId ? { owner_id: ownerId } : {}),
        },
      })
    )
  },

  /** Active members matching `search`, for the owner picker. */
  async searchMembers(
    organizationId: string,
    search: string
  ): Promise<OrganizationMember[]> {
    const response = await unwrap(
      generatedClient.GET('/api/v1/organizations/{organization_id}/members', {
        params: {
          path: { organization_id: organizationId },
          query: {
            status: 'active',
            page: 1,
            limit: OWNER_SEARCH_LIMIT,
            search: search === '' ? undefined : search,
          },
        },
      })
    )
    return response.members
  },
}

export type { OrganizationTeam }
