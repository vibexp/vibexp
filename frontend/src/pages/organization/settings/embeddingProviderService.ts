import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '@/lib/apiClientGenerated'
import { ApiError } from '@/types/errors'

export type OrganizationEmbeddingProvider =
  components['schemas']['OrganizationEmbeddingProvider']
export type UpdateOrganizationEmbeddingProviderRequest =
  components['schemas']['UpdateOrganizationEmbeddingProviderRequest']
export type EmbeddingSwitchOver = components['schemas']['EmbeddingSwitchOver']
export type EmbeddingSwitchTeam = components['schemas']['EmbeddingSwitchTeam']
export type EmbeddingSwitchWorkspaces =
  components['schemas']['EmbeddingSwitchWorkspaces']

type ValidateRequest = components['schemas']['ValidateEmbeddingProviderRequest']
type ValidateResponse =
  components['schemas']['ValidateEmbeddingProviderResponse']

/**
 * The organization's one embedding provider and the switch of its teams onto it
 * (#1763). Every call needs `org.settings.update`.
 */
export const organizationEmbeddingService = {
  /** The provider, or null when the organization has none. */
  async get(
    organizationId: string
  ): Promise<OrganizationEmbeddingProvider | null> {
    try {
      return await unwrap(
        generatedClient.GET(
          '/api/v1/organizations/{organization_id}/settings/embedding-provider',
          { params: { path: { organization_id: organizationId } } }
        )
      )
    } catch (error) {
      if (error instanceof ApiError && error.code === 'PROVIDER_NOT_FOUND') {
        return null
      }
      throw error
    }
  },

  save(
    organizationId: string,
    request: UpdateOrganizationEmbeddingProviderRequest
  ): Promise<OrganizationEmbeddingProvider> {
    return unwrap(
      generatedClient.PUT(
        '/api/v1/organizations/{organization_id}/settings/embedding-provider',
        {
          params: { path: { organization_id: organizationId } },
          body: request,
        }
      )
    )
  },

  async remove(organizationId: string): Promise<void> {
    await unwrap(
      generatedClient.DELETE(
        '/api/v1/organizations/{organization_id}/settings/embedding-provider',
        { params: { path: { organization_id: organizationId } } }
      )
    )
  },

  validate(
    organizationId: string,
    request: ValidateRequest
  ): Promise<ValidateResponse> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/settings/embedding-provider/validate',
        {
          params: { path: { organization_id: organizationId } },
          body: request,
        }
      )
    )
  },

  getSwitchOver(organizationId: string): Promise<EmbeddingSwitchOver> {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/settings/embedding-provider/switch-over',
        { params: { path: { organization_id: organizationId } } }
      )
    )
  },

  /** Queues the given teams, or every team and private workspace for null. */
  startSwitchOver(
    organizationId: string,
    teamIds: string[] | null
  ): Promise<EmbeddingSwitchOver> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/settings/embedding-provider/switch-over',
        {
          params: { path: { organization_id: organizationId } },
          body: { team_ids: teamIds },
        }
      )
    )
  },
}
