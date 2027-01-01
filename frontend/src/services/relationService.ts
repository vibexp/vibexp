import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '../lib/apiClientGenerated'

// Generated wire types for the relations domain — extended with the #1711
// cross-team relation fields until @vibexp/api-client publishes the updated spec.
export type Relation = components['schemas']['Relation'] & {
  target_team_id?: string
}
export type RelatedResource = components['schemas']['RelatedResource'] & {
  target_team_id?: string
  target_team_name?: string
  unavailable?: boolean
}
export type CreateRelationRequest =
  components['schemas']['CreateRelationRequest'] & {
    target_team_id?: string
  }
export type RelationListResponse = Omit<
  components['schemas']['RelationListResponse'],
  'relations'
> & {
  relations: RelatedResource[]
}

/** A shared team eligible as a cross-team relation target (#1711). */
export interface RelationSharedTeam {
  id: string
  name: string
  slug: string
}

export interface RelationSharedTeamsResponse {
  shared_teams: RelationSharedTeam[]
}

/** The four resource kinds a relation can connect. */
export type RelationResourceType =
  'artifact' | 'memory' | 'prompt' | 'blueprint'

/** The four stored relation types. */
export type RelationType =
  'governed-by' | 'supersedes' | 'built-from' | 'explained-by'

type RawGet = (
  path: string,
  init: { params: { path: Record<string, string> } }
) => Promise<{ data?: unknown; error?: unknown; response: Response }>

/**
 * Thin wrapper over the generated client for typed resource relations
 * (commentService-shaped). Every method resolves through `unwrap` so failures
 * throw the same `ApiError` the rest of the SPA handles.
 */
class RelationService {
  async list(
    teamId: string,
    resourceType: RelationResourceType,
    resourceId: string,
    page?: number,
    limit?: number
  ): Promise<RelationListResponse> {
    return unwrap(
      generatedClient.GET('/api/v1/{team_id}/relations', {
        params: {
          path: { team_id: teamId },
          query: {
            resource_type: resourceType,
            resource_id: resourceId,
            page,
            limit,
          },
        },
      })
    )
  }

  /** Lists teams actively shared with teamId eligible as relation targets (#1711). */
  async listSharedTeams(teamId: string): Promise<RelationSharedTeam[]> {
    const rawGet = generatedClient.GET as unknown as RawGet
    const res = (await unwrap(
      rawGet('/api/v1/{team_id}/relations/shared-teams', {
        params: { path: { team_id: teamId } },
      })
    )) as RelationSharedTeamsResponse
    return res.shared_teams
  }

  /** Creates a human-authored edge (idempotent server-side; 201 new / 200 existing). */
  async create(teamId: string, body: CreateRelationRequest): Promise<Relation> {
    return unwrap(
      generatedClient.POST('/api/v1/{team_id}/relations', {
        params: { path: { team_id: teamId } },
        body,
      })
    )
  }

  /** Promotes a suggested edge to confirmed. */
  async confirm(teamId: string, relationId: string): Promise<Relation> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/{team_id}/relations/{relation_id}/confirm',
        {
          params: { path: { team_id: teamId, relation_id: relationId } },
        }
      )
    )
  }

  async remove(teamId: string, relationId: string): Promise<void> {
    await unwrap(
      generatedClient.DELETE('/api/v1/{team_id}/relations/{relation_id}', {
        params: { path: { team_id: teamId, relation_id: relationId } },
      })
    )
  }
}

export const relationService = new RelationService()
