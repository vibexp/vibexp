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

const TARGET_PAGE_SIZE = 100
const MAX_TARGET_PAGES = 100

class OrganizationDefinitionsAndFreshnessService {
  async listAllTeams(
    organizationId: string
  ): Promise<{ id: string; name: string }[]> {
    const collected: { id: string; name: string }[] = []
    for (let page = 1; page <= MAX_TARGET_PAGES; page += 1) {
      const response = await unwrap(
        generatedClient.GET('/api/v1/organizations/{organization_id}/teams', {
          params: {
            path: { organization_id: organizationId },
            query: { page, limit: TARGET_PAGE_SIZE },
          },
        })
      )
      for (const team of response.teams) {
        collected.push({ id: team.id, name: team.name })
      }
      if (response.teams.length === 0 || page >= (response.total_pages || 1)) {
        break
      }
    }
    return collected
  }

  async listAllProjects(
    organizationId: string
  ): Promise<{ id: string; teamId: string; name: string }[]> {
    const collected: { id: string; teamId: string; name: string }[] = []
    for (let page = 1; page <= MAX_TARGET_PAGES; page += 1) {
      const response = await unwrap(
        generatedClient.GET(
          '/api/v1/organizations/{organization_id}/projects',
          {
            params: {
              path: { organization_id: organizationId },
              query: { page, limit: TARGET_PAGE_SIZE },
            },
          }
        )
      )
      for (const project of response.projects) {
        collected.push({
          id: project.id,
          teamId: project.team.id,
          name: project.name,
        })
      }
      if (
        response.projects.length === 0 ||
        page >= (response.total_pages || 1)
      ) {
        break
      }
    }
    return collected
  }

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
