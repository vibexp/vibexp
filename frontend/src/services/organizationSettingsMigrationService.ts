import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '@/lib/apiClientGenerated'

export type OrganizationSettingsTeamUsage =
  components['schemas']['OrganizationSettingsTeamUsage']
export type OrganizationSettingGroupUsage =
  components['schemas']['OrganizationSettingGroupUsage']
export type OrganizationSettingTeamUsage =
  components['schemas']['OrganizationSettingTeamUsage']
export type OrganizationLegacyDefinitionsGroupUsage =
  components['schemas']['OrganizationLegacyDefinitionsGroupUsage']
export type OrganizationGitHubMigrationPreview =
  components['schemas']['OrganizationGitHubMigrationPreview']
export type CopyOrganizationModelProvidersResponse =
  components['schemas']['CopyOrganizationModelProvidersResponse']
export type CopyOrganizationAiSummarySettingsResponse =
  components['schemas']['CopyOrganizationAISummarySettingsResponse']
export type MoveOrganizationGitHubAppResponse =
  components['schemas']['MoveOrganizationGitHubAppResponse']

export type SwitchableSettingGroup =
  'model_providers' | 'search' | 'ai_summary' | 'email' | 'github' | 'freshness'

class OrganizationSettingsMigrationService {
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

  async copySearchFromTeam(
    organizationId: string,
    sourceTeamId: string,
    replace: boolean
  ) {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/settings/search/copy-from-team',
        {
          params: { path: { organization_id: organizationId } },
          body: { source_team_id: sourceTeamId, replace },
        }
      )
    )
  }

  async copyAiSummaryFromTeam(
    organizationId: string,
    sourceTeamId: string,
    replace: boolean
  ): Promise<CopyOrganizationAiSummarySettingsResponse> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/settings/ai-summary/copy-from-team',
        {
          params: { path: { organization_id: organizationId } },
          body: { source_team_id: sourceTeamId, replace },
        }
      )
    )
  }

  async copyFreshnessDefaultsFromTeam(
    organizationId: string,
    sourceTeamId: string,
    replace: boolean
  ) {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/settings/freshness/copy-from-team',
        {
          params: { path: { organization_id: organizationId } },
          body: { source_team_id: sourceTeamId, replace },
        }
      )
    )
  }

  async copyModelProvidersFromTeam(
    organizationId: string,
    sourceTeamId: string,
    options: { providerIds?: string[]; replace: boolean }
  ): Promise<CopyOrganizationModelProvidersResponse> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/settings/model-providers/copy-from-team',
        {
          params: { path: { organization_id: organizationId } },
          body: {
            source_team_id: sourceTeamId,
            provider_ids: options.providerIds,
            replace: options.replace,
          },
        }
      )
    )
  }

  async copyEmailProviderFromTeam(
    organizationId: string,
    sourceTeamId: string,
    replace: boolean
  ) {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/settings/email-provider/copy-from-team',
        {
          params: { path: { organization_id: organizationId } },
          body: { source_team_id: sourceTeamId, replace },
        }
      )
    )
  }

  async getGitHubMigrationPreview(
    organizationId: string,
    sourceTeamId?: string
  ): Promise<OrganizationGitHubMigrationPreview> {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/settings/integrations/github/migration-preview',
        {
          params: {
            path: { organization_id: organizationId },
            query: sourceTeamId ? { source_team_id: sourceTeamId } : undefined,
          },
        }
      )
    )
  }

  async moveGitHubAppFromTeam(
    organizationId: string,
    sourceTeamId: string,
    replace: boolean
  ): Promise<MoveOrganizationGitHubAppResponse> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/organizations/{organization_id}/settings/integrations/github/app/move-from-team',
        {
          params: { path: { organization_id: organizationId } },
          body: { source_team_id: sourceTeamId, replace },
        }
      )
    )
  }
}

export const organizationSettingsMigrationService =
  new OrganizationSettingsMigrationService()
