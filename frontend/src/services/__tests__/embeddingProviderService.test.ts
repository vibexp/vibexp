import type { EmbeddingProviderResponse } from '../embeddingProviderService'

// Mock the generated client; unwrap stays real so service tests exercise the
// same success/error resolution production uses.
const mockGeneratedClient = vi.hoisted(() => ({
  GET: vi.fn(),
  POST: vi.fn(),
  PUT: vi.fn(),
  DELETE: vi.fn(),
}))

vi.mock('../../lib/apiClientGenerated', async () => {
  const actual = await vi.importActual<
    typeof import('../../lib/apiClientGenerated')
  >('../../lib/apiClientGenerated')
  return {
    ...actual,
    generatedClient: mockGeneratedClient,
  }
})

import { embeddingProviderService } from '../embeddingProviderService'

const teamId = 'team-1'
const providerId = 'provider-123'
const base = '/api/v1/{team_id}/settings/embedding-providers'
const byId = `${base}/{id}`

const okResponse = { ok: true, status: 200, statusText: 'OK' } as Response

const success = <T>(data: T, response: Response = okResponse) =>
  Promise.resolve({ data, response })

// An RFC 9457 problem-details error body as openapi-fetch surfaces it.
const problem = (status: number, detail: string, code: string) =>
  Promise.resolve({
    error: {
      type: `https://api.vibexp.io/errors/${code}`,
      title: code,
      status,
      detail,
      code,
      request_id: 'req-1',
      timestamp: '2024-01-01T00:00:00Z',
    },
    response: { ok: false, status, statusText: code } as Response,
  })

const provider: EmbeddingProviderResponse = {
  id: providerId,
  user_id: 'user-456',
  name: 'OpenAI Provider',
  provider_type: 'openai',
  model: 'text-embedding-3-small',
  chunk_size: 1000,
  chunk_overlap: 200,
  concurrency: 1,
  batch_size: 32,
  request_timeout_seconds: 30,
  is_default: true,
  base_url: 'https://api.openai.com/v1',
  configuration: '{}',
  created_at: '2023-01-01T00:00:00Z',
  updated_at: '2023-01-01T00:00:00Z',
  version: 1,
  has_api_key: true,
}

describe('EmbeddingProviderService', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  describe('getEmbeddingProviders', () => {
    it('lists providers as a bare array from the settings endpoint', async () => {
      const providers = [provider, { ...provider, id: 'provider-2' }]
      mockGeneratedClient.GET.mockReturnValue(success(providers))

      const result =
        await embeddingProviderService.getEmbeddingProviders(teamId)

      expect(mockGeneratedClient.GET).toHaveBeenCalledWith(base, {
        params: { path: { team_id: teamId } },
      })
      expect(result).toEqual(providers)
    })

    it('throws ApiError on a server error', async () => {
      mockGeneratedClient.GET.mockReturnValue(
        problem(500, 'Failed to retrieve embedding providers', 'INTERNAL_ERROR')
      )

      await expect(
        embeddingProviderService.getEmbeddingProviders(teamId)
      ).rejects.toThrow('Failed to retrieve embedding providers')
    })
  })

  describe('getEmbeddingCoverage', () => {
    const coverage = {
      has_active_provider: true,
      active_model: 'text-embedding-3-small',
      coverage: [
        {
          entity_type: 'prompt' as const,
          total: 120,
          embedded: 90,
          pending: 30,
          embedded_percent: 75,
        },
      ],
    }

    it('gets team-scoped coverage from the settings coverage endpoint', async () => {
      mockGeneratedClient.GET.mockReturnValue(success(coverage))

      const result = await embeddingProviderService.getEmbeddingCoverage(teamId)

      expect(mockGeneratedClient.GET).toHaveBeenCalledWith(`${base}/coverage`, {
        params: { path: { team_id: teamId } },
      })
      expect(result).toEqual(coverage)
    })

    it('throws ApiError on a server error', async () => {
      mockGeneratedClient.GET.mockReturnValue(
        problem(500, 'Failed to retrieve embedding coverage', 'DATABASE_ERROR')
      )

      await expect(
        embeddingProviderService.getEmbeddingCoverage(teamId)
      ).rejects.toThrow('Failed to retrieve embedding coverage')
    })
  })

  describe('reprocessEmbeddingProvider', () => {
    it('posts to the by-id reprocess endpoint and resolves void on a 202', async () => {
      mockGeneratedClient.POST.mockReturnValue(
        success({ success: true }, {
          ok: true,
          status: 202,
          statusText: 'Accepted',
        } as Response)
      )

      await expect(
        embeddingProviderService.reprocessEmbeddingProvider(teamId, providerId)
      ).resolves.toBeUndefined()

      expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
        `${byId}/reprocess`,
        { params: { path: { team_id: teamId, id: providerId } } }
      )
    })

    it('throws a not-found ApiError when the provider is missing', async () => {
      mockGeneratedClient.POST.mockReturnValue(
        problem(404, 'Embedding provider not found', 'PROVIDER_NOT_FOUND')
      )

      await expect(
        embeddingProviderService.reprocessEmbeddingProvider(teamId, providerId)
      ).rejects.toThrow('Embedding provider not found')
    })
  })

  describe('clearEmbeddings', () => {
    it('deletes the team embeddings endpoint and returns the deleted count', async () => {
      mockGeneratedClient.DELETE.mockReturnValue(success({ deleted_count: 42 }))

      const result = await embeddingProviderService.clearEmbeddings(teamId)

      expect(mockGeneratedClient.DELETE).toHaveBeenCalledWith(
        `${base}/embeddings`,
        { params: { path: { team_id: teamId } } }
      )
      expect(result).toEqual({ deleted_count: 42 })
    })

    it('throws ApiError on a server error', async () => {
      mockGeneratedClient.DELETE.mockReturnValue(
        problem(500, 'Failed to clear embeddings', 'DATABASE_ERROR')
      )

      await expect(
        embeddingProviderService.clearEmbeddings(teamId)
      ).rejects.toThrow('Failed to clear embeddings')
    })
  })
})
