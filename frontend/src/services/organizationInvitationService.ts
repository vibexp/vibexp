import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '@/lib/apiClientGenerated'

export type OrganizationInvitation =
  components['schemas']['OrganizationInvitation']
export type OrganizationInvitationList =
  components['schemas']['OrganizationInvitationListResponse']
export type OrganizationInvitationRole =
  components['schemas']['OrganizationInvitationRole']
export type OrganizationTeamAssignment =
  components['schemas']['OrganizationTeamAssignment']
export type CreateOrganizationInvitationsRequest =
  components['schemas']['CreateOrganizationInvitationsRequest']
export type CreateOrganizationInvitationsResponse =
  components['schemas']['CreateOrganizationInvitationsResponse']

/**
 * The organization invitation operations (#1740). Every call needs
 * `org.member.invite`, which the server checks; the page only hides the
 * controls from a caller whose `permissions` lack it.
 */
export const organizationInvitationService = {
  list(
    organizationId: string,
    page: number,
    limit: number
  ): Promise<OrganizationInvitationList> {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/invitations',
        {
          params: {
            path: { organization_id: organizationId },
            query: { page, limit },
          },
        }
      )
    )
  },

  create(
    organizationId: string,
    body: CreateOrganizationInvitationsRequest
  ): Promise<CreateOrganizationInvitationsResponse> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/invitations',
        { params: { path: { organization_id: organizationId } }, body }
      )
    )
  },

  resend(
    organizationId: string,
    invitationId: string
  ): Promise<OrganizationInvitation> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/invitations/{invitation_id}/resend',
        {
          params: {
            path: {
              organization_id: organizationId,
              invitation_id: invitationId,
            },
          },
        }
      )
    )
  },

  async revoke(organizationId: string, invitationId: string): Promise<void> {
    await unwrap(
      generatedClient.DELETE(
        '/api/v1/organizations/{organization_id}/invitations/{invitation_id}',
        {
          params: {
            path: {
              organization_id: organizationId,
              invitation_id: invitationId,
            },
          },
        }
      )
    )
  },
}
