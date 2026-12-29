import type { components, operations } from '@vibexp/api-client'

import { generatedClient, unwrap } from '../lib/apiClientGenerated'

export type AdminOrganization = components['schemas']['AdminOrganization']
export type AdminOrganizationOwner =
  components['schemas']['AdminOrganizationOwner']
export type AdminOrganizationPendingOwnerInvitation =
  components['schemas']['AdminOrganizationPendingOwnerInvitation']
export type AdminOrganizationUsage =
  components['schemas']['AdminOrganizationUsage']
export type AdminOrganizationListResponse =
  components['schemas']['AdminOrganizationListResponse']
export type AdminOrganizationCreateRequest =
  components['schemas']['AdminOrganizationCreateRequest']
export type AdminOrganizationCreated =
  components['schemas']['AdminOrganizationCreated']
export type AdminOrganizationOwnerInvitation =
  components['schemas']['AdminOrganizationOwnerInvitation']
export type AdminOrganizationUpdateRequest =
  components['schemas']['AdminOrganizationUpdateRequest']
export type AdminOrganizationAppointOwnerRequest =
  components['schemas']['AdminOrganizationAppointOwnerRequest']
export type AdminOrganizationOwnerAppointed =
  components['schemas']['AdminOrganizationOwnerAppointed']
export type AdminTeamMoveRequest = components['schemas']['AdminTeamMoveRequest']
export type AdminTeamMovePerson = components['schemas']['AdminTeamMovePerson']
export type AdminTeamMoveDefinition =
  components['schemas']['AdminTeamMoveDefinition']
export type AdminTeamMoveReport = components['schemas']['AdminTeamMoveReport']

export type AdminOrganizationListParams = NonNullable<
  operations['listAdminOrganizations']['parameters']['query']
>

class AdminOrganizationService {
  async listOrganizations(
    params: AdminOrganizationListParams = {}
  ): Promise<AdminOrganizationListResponse> {
    return unwrap(
      generatedClient.GET('/api/v1/admin/organizations', {
        params: { query: params },
      })
    )
  }

  async createOrganization(
    body: AdminOrganizationCreateRequest
  ): Promise<AdminOrganizationCreated> {
    return unwrap(generatedClient.POST('/api/v1/admin/organizations', { body }))
  }

  async updateOrganization(
    organizationId: string,
    body: AdminOrganizationUpdateRequest
  ): Promise<AdminOrganization> {
    return unwrap(
      generatedClient.PATCH('/api/v1/admin/organizations/{organization_id}', {
        params: { path: { organization_id: organizationId } },
        body,
      })
    )
  }

  async makeDefault(organizationId: string): Promise<AdminOrganization> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/admin/organizations/{organization_id}/default',
        {
          params: { path: { organization_id: organizationId } },
        }
      )
    )
  }

  async suspendOrganization(
    organizationId: string
  ): Promise<AdminOrganization> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/admin/organizations/{organization_id}/suspend',
        {
          params: { path: { organization_id: organizationId } },
        }
      )
    )
  }

  async reactivateOrganization(
    organizationId: string
  ): Promise<AdminOrganization> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/admin/organizations/{organization_id}/reactivate',
        {
          params: { path: { organization_id: organizationId } },
        }
      )
    )
  }

  async scheduleDeletion(organizationId: string): Promise<AdminOrganization> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/admin/organizations/{organization_id}/deletion',
        {
          params: { path: { organization_id: organizationId } },
        }
      )
    )
  }

  async cancelDeletion(organizationId: string): Promise<AdminOrganization> {
    return unwrap(
      generatedClient.DELETE(
        '/api/v1/admin/organizations/{organization_id}/deletion',
        {
          params: { path: { organization_id: organizationId } },
        }
      )
    )
  }

  async appointOwner(
    organizationId: string,
    body: AdminOrganizationAppointOwnerRequest
  ): Promise<AdminOrganizationOwnerAppointed> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/admin/organizations/{organization_id}/owners',
        {
          params: { path: { organization_id: organizationId } },
          body,
        }
      )
    )
  }

  async moveTeam(
    organizationId: string,
    teamId: string,
    body: AdminTeamMoveRequest
  ): Promise<AdminTeamMoveReport> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/admin/organizations/{organization_id}/teams/{team_id}/move',
        {
          params: {
            path: { organization_id: organizationId, team_id: teamId },
          },
          body,
        }
      )
    )
  }
}

export const adminOrganizationService = new AdminOrganizationService()
