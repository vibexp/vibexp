import type {
  EmbeddingSwitchOver,
  EmbeddingSwitchTeam,
  OrganizationEmbeddingProvider,
} from '../embeddingProviderService'

export function embeddingProvider(
  overrides: Partial<OrganizationEmbeddingProvider> = {}
): OrganizationEmbeddingProvider {
  return {
    id: 'provider-1',
    name: 'Company embeddings',
    provider_type: 'openai_compatible',
    model: 'text-embedding-3-small',
    base_url: 'https://api.openai.com/v1',
    chunk_size: 1000,
    chunk_overlap: 200,
    concurrency: 1,
    batch_size: 32,
    request_timeout_seconds: 30,
    query_prefix: null,
    document_prefix: null,
    has_api_key: true,
    created_at: '2026-12-01T10:00:00Z',
    updated_at: '2026-12-01T10:00:00Z',
    ...overrides,
  }
}

export function switchTeam(
  overrides: Partial<EmbeddingSwitchTeam> = {}
): EmbeddingSwitchTeam {
  return {
    team_id: 'team-1',
    name: 'Platform',
    is_switched: false,
    previous_model: null,
    status: 'not_started',
    failure_reason: null,
    can_start: true,
    document_count: 10,
    missing_count: 10,
    embedded_count: 0,
    skipped_count: 0,
    ...overrides,
  }
}

export function switchOver(
  teams: EmbeddingSwitchTeam[],
  workspaces: Partial<EmbeddingSwitchOver['private_workspaces']> = {}
): EmbeddingSwitchOver {
  return {
    provider_id: 'provider-1',
    model: 'text-embedding-3-small',
    teams,
    private_workspaces: {
      total_count: 0,
      switched_count: 0,
      in_progress_count: 0,
      failed_count: 0,
      can_start_count: 0,
      document_count: 0,
      missing_count: 0,
      ...workspaces,
    },
  }
}
