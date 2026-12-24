import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '../lib/apiClientGenerated'

// Generated wire types for the embedding-provider domain — the OpenAPI spec is
// the single source of truth; do not hand-write request/response shapes here.
export type EmbeddingProvider = components['schemas']['EmbeddingProvider']
export type EmbeddingProviderResponse =
  components['schemas']['EmbeddingProviderResponse']
// Renamed in the spec from `EmbeddingProviderListResponse`; the alias tracks
// the schema name so it stays greppable against the spec. Nothing consumes it
// today — the list call infers its own type — but every other wire type in this
// file is aliased here, so dropping it would be the odd one out.
export type EmbeddingProviderArrayResponse =
  components['schemas']['EmbeddingProviderArrayResponse']
export type EmbeddingCoverageResponse =
  components['schemas']['EmbeddingCoverageResponse']
export type EmbeddingCoverageItem =
  components['schemas']['EmbeddingCoverageItem']
export type ClearEmbeddingsResponse =
  components['schemas']['ClearEmbeddingsResponse']

// EMBEDDING_VECTOR_DIMENSIONS is the fixed vector width VibeXP stores (locked to
// the vector(1024) column). It is displayed read-only; a provider is accepted
// only if it returns embeddings of this width.
export const EMBEDDING_VECTOR_DIMENSIONS = 1024

/**
 * Embedding-provider settings service backed by
 * `/api/v1/{team_id}/settings/embedding-providers`.
 *
 * What a team can still do with embeddings: see the provider of its own it had
 * before its organization took over (#1755), and look after its stored
 * embeddings. The provider itself is set in the organization's settings. Every
 * call is nested under the current team's id. Authentication is the httpOnly session cookie sent by
 * `generatedClient` (`credentials: 'include'`); no `Authorization` header is
 * attached. The list route returns a bare array (no pagination envelope).
 */
class EmbeddingProviderService {
  async getEmbeddingProviders(
    teamId: string
  ): Promise<EmbeddingProviderResponse[]> {
    return unwrap(
      generatedClient.GET('/api/v1/{team_id}/settings/embedding-providers', {
        params: { path: { team_id: teamId } },
      })
    )
  }

  /**
   * Derived, team-scoped embedding coverage (total / embedded / pending / %
   * per entity type) measured against the team's active provider model. Counts
   * come from existing rows — a non-decreasing pending count is the signal that
   * embedding is stuck.
   */
  async getEmbeddingCoverage(
    teamId: string
  ): Promise<EmbeddingCoverageResponse> {
    return unwrap(
      generatedClient.GET(
        '/api/v1/{team_id}/settings/embedding-providers/coverage',
        { params: { path: { team_id: teamId } } }
      )
    )
  }

  /**
   * Enqueue a background re-drive of missing embeddings. Reprocess is
   * team-scoped (a provider is per-team), so `id` identifies the team's active
   * provider; the backend responds 202 and regenerates in the background.
   */
  async reprocessEmbeddingProvider(teamId: string, id: string): Promise<void> {
    await unwrap(
      generatedClient.POST(
        '/api/v1/{team_id}/settings/embedding-providers/{id}/reprocess',
        { params: { path: { team_id: teamId, id } } }
      )
    )
  }

  /**
   * Permanently delete (truncate) every stored embedding for the team, returning
   * how many rows were removed. This is a destructive maintenance action: unlike
   * reprocess it does not regenerate anything, so the team's content stays
   * unembedded — and semantic search returns nothing for it — until a reprocess
   * or an identity-changing provider update re-embeds the team.
   */
  async clearEmbeddings(teamId: string): Promise<ClearEmbeddingsResponse> {
    return unwrap(
      generatedClient.DELETE(
        '/api/v1/{team_id}/settings/embedding-providers/embeddings',
        { params: { path: { team_id: teamId } } }
      )
    )
  }
}

export const embeddingProviderService = new EmbeddingProviderService()
