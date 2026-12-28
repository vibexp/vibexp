import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '@/lib/apiClientGenerated'

export type FreshnessRuleCopyWholeTeamTarget =
  components['schemas']['FreshnessRuleCopyWholeTeamTarget']
export type CopyOrganizationFreshnessRulesResponse =
  components['schemas']['OrganizationFreshnessRuleListResponse']
export type OrganizationSettingsTeamUsage =
  components['schemas']['OrganizationSettingsTeamUsage']
export type OrganizationLegacyDefinitionsGroupUsage =
  components['schemas']['OrganizationLegacyDefinitionsGroupUsage']
export type PromoteOrganizationDefinitionPreview =
  components['schemas']['PromoteOrganizationDefinitionPreview']
export type PromoteOrganizationStatusResponse =
  components['schemas']['PromoteOrganizationStatusResponse']
export type PromoteOrganizationTypeResponse =
  components['schemas']['PromoteOrganizationTypeResponse']
export type StatusResourceType = components['schemas']['StatusResourceType']

class OrganizationDefinitionsAndFreshnessService {
  async getTeamUsage(
    organizationId: string
  ): Promise<OrganizationSettingsTeamUsage> {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/settings/team-usage',
        { params: { path: { organization_id: organizationId } } }
      )
    )
  }

  async copyFreshnessRulesFromTeam(
    organizationId: string,
    body: {
      source_team_id: string
      whole_team_target: FreshnessRuleCopyWholeTeamTarget
      rule_ids?: string[]
    }
  ): Promise<CopyOrganizationFreshnessRulesResponse> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/settings/freshness/rules/copy-from-team',
        {
          params: { path: { organization_id: organizationId } },
          body,
        }
      )
    )
  }

  async previewPromoteStatus(
    organizationId: string,
    resourceType: StatusResourceType,
    slug: string
  ): Promise<PromoteOrganizationDefinitionPreview> {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/settings/statuses/promote-preview',
        {
          params: {
            path: { organization_id: organizationId },
            query: { resource_type: resourceType, slug },
          },
        }
      )
    )
  }

  async promoteStatus(
    organizationId: string,
    body: {
      resource_type: StatusResourceType
      slug: string
      name?: string
    }
  ): Promise<PromoteOrganizationStatusResponse> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/settings/statuses/promote',
        {
          params: { path: { organization_id: organizationId } },
          body,
        }
      )
    )
  }

  async previewPromoteType(
    organizationId: string,
    resourceType: string,
    slug: string
  ): Promise<PromoteOrganizationDefinitionPreview> {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/settings/types/promote-preview',
        {
          params: {
            path: { organization_id: organizationId },
            query: { resource_type: resourceType, slug },
          },
        }
      )
    )
  }

  async promoteType(
    organizationId: string,
    body: {
      resource_type: string
      slug: string
      name?: string
    }
  ): Promise<PromoteOrganizationTypeResponse> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/settings/types/promote',
        {
          params: { path: { organization_id: organizationId } },
          body,
        }
      )
    )
  }
}

export const organizationDefinitionsAndFreshnessService =
  new OrganizationDefinitionsAndFreshnessService()
