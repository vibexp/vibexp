import { generatedClient, unwrap } from '@/lib/apiClientGenerated'
import type { TeamMember } from '@/services/teamService'

/** Which team a configuration tab shows. */
export interface TeamConfigTabProps {
  organizationId: string
  teamId: string
}

const inTeam = (organizationId: string, teamId: string) => ({
  params: { path: { organization_id: organizationId, team_id: teamId } },
})

/**
 * What a team of the organization is configured with (#1773), read-only and
 * without secrets. Every call needs `org.team.manage`.
 */
export const organizationTeamConfigService = {
  /** Every member of the team: the endpoint answers at most 100 at a time. */
  async listMembers(teamId: string): Promise<TeamMember[]> {
    const members: TeamMember[] = []
    for (let page = 1; ; page++) {
      const batch = await unwrap(
        generatedClient.GET('/api/v1/teams/{id}/members', {
          params: { path: { id: teamId }, query: { page, page_size: 100 } },
        })
      )
      members.push(...batch.members)
      if (batch.members.length === 0 || members.length >= batch.total_count) {
        return members
      }
    }
  },

  getSearch(organizationId: string, teamId: string) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/teams/{team_id}/config/search',
        inTeam(organizationId, teamId)
      )
    )
  },

  getAISummary(organizationId: string, teamId: string) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/teams/{team_id}/config/ai-summary',
        inTeam(organizationId, teamId)
      )
    )
  },

  getFreshness(organizationId: string, teamId: string) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/teams/{team_id}/config/freshness',
        inTeam(organizationId, teamId)
      )
    )
  },

  getArtifactTypes(organizationId: string, teamId: string) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/teams/{team_id}/config/artifact-types',
        inTeam(organizationId, teamId)
      )
    )
  },

  getModelProviders(organizationId: string, teamId: string) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/teams/{team_id}/config/model-providers',
        inTeam(organizationId, teamId)
      )
    )
  },

  getEmbeddingProviders(organizationId: string, teamId: string) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/teams/{team_id}/config/embedding-providers',
        inTeam(organizationId, teamId)
      )
    )
  },

  getEmailProvider(organizationId: string, teamId: string) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/teams/{team_id}/config/email-provider',
        inTeam(organizationId, teamId)
      )
    )
  },

  getGitHub(organizationId: string, teamId: string) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/teams/{team_id}/config/github',
        inTeam(organizationId, teamId)
      )
    )
  },

  listSettingsAudit(
    organizationId: string,
    teamId: string,
    query: { page: number; limit: number }
  ) {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/teams/{team_id}/config/settings-audit',
        {
          params: {
            path: { organization_id: organizationId, team_id: teamId },
            query,
          },
        }
      )
    )
  },
}
