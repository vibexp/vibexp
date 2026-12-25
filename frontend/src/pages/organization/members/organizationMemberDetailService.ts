import type { components, operations } from '@vibexp/api-client'

import { generatedClient, unwrap } from '@/lib/apiClientGenerated'

type Schemas = components['schemas']

export type OrganizationMemberProfile = Schemas['OrganizationMemberProfile']
export type OrganizationMemberTeam = Schemas['OrganizationMemberTeam']
export type OrganizationMemberInsights = Schemas['OrganizationMemberInsights']
/** A time range and bucket size; an absent bound uses the server's default. */
export type MemberMetricsParams = NonNullable<
  operations['getOrganizationMemberResourceCreationMetrics']['parameters']['query']
>

const ofMember = (organizationId: string, userId: string) => ({
  organization_id: organizationId,
  user_id: userId,
})

/**
 * One member, within the organization's shared teams (#1772). Every call needs
 * `org.member.role.update`.
 */
export const organizationMemberDetailService = {
  get(
    organizationId: string,
    userId: string
  ): Promise<OrganizationMemberProfile> {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/members/{user_id}',
        { params: { path: ofMember(organizationId, userId) } }
      )
    )
  },

  getInsights(
    organizationId: string,
    userId: string
  ): Promise<OrganizationMemberInsights> {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/members/{user_id}/insights',
        { params: { path: ofMember(organizationId, userId) } }
      )
    )
  },

  getCreationMetrics(
    organizationId: string,
    userId: string,
    query: MemberMetricsParams
  ) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/members/{user_id}/resource-creation-metrics',
        { params: { path: ofMember(organizationId, userId), query } }
      )
    )
  },

  getAccessMetrics(
    organizationId: string,
    userId: string,
    query: MemberMetricsParams
  ) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/members/{user_id}/resource-access-metrics',
        { params: { path: ofMember(organizationId, userId), query } }
      )
    )
  },

  /** Emails a one-time setup link; the server never returns the link. */
  emailSetupLink(organizationId: string, userId: string) {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/members/{user_id}/setup-link',
        { params: { path: ofMember(organizationId, userId) } }
      )
    )
  },

  /** Emails a one-time password reset link; the server never returns it. */
  emailResetLink(organizationId: string, userId: string) {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/members/{user_id}/reset-link',
        { params: { path: ofMember(organizationId, userId) } }
      )
    )
  },
}
