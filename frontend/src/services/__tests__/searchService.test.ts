import type { SearchRequest, SearchResultsResponse } from '../searchService'

// Mock the generated client; unwrap stays real so service tests exercise the
// same success/error resolution production uses.
const mockGeneratedClient = vi.hoisted(() => ({
  POST: vi.fn(),
}))
const mockLongRunningClient = vi.hoisted(() => ({
  POST: vi.fn(),
}))

vi.mock('../../lib/apiClientGenerated', async () => {
  const actual = await vi.importActual<
    typeof import('../../lib/apiClientGenerated')
  >('../../lib/apiClientGenerated')
  return {
    ...actual,
    generatedClient: mockGeneratedClient,
    longRunningClient: mockLongRunningClient,
  }
})

import { searchService } from '../searchService'

const okResponse = { ok: true, status: 200, statusText: 'OK' } as Response

const success = <T>(data: T) => Promise.resolve({ data, response: okResponse })

describe('SearchService', () => {
  const teamId = 'team-123'

  const response: SearchResultsResponse = {
    results: [
      {
        type: 'prompt',
        id: 'prompt-1',
        title: 'My Prompt',
        excerpt: 'an excerpt',
        score: 0.9,
        chunk_id: 'chunk-1',
        updated_at: '2024-01-01T00:00:00Z',
        slug: 'my-prompt',
        team_id: teamId,
        team_name: 'Engineering',
        team_slug: 'engineering',
        shared: false,
        project_id: '7c9e6679-7425-40de-944b-e07fc1f90ae7',
        project_name: 'My Project',
      },
    ],
    total_count: 1,
    page: 1,
    per_page: 20,
    total_pages: 1,
  }

  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('posts to the team-scoped search endpoint with the request payload', async () => {
    mockGeneratedClient.POST.mockReturnValue(success(response))
    const req: SearchRequest = {
      query: 'hello',
      page: 1,
      per_page: 20,
      include_shared: true,
    }

    const result = await searchService.search(teamId, req)

    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/{team_id}/search',
      { params: { path: { team_id: teamId } }, body: req }
    )
    expect(result).toEqual(response)
  })

  it('forwards an optional types filter unchanged', async () => {
    mockGeneratedClient.POST.mockReturnValue(success(response))
    const req: SearchRequest = {
      query: 'hello',
      types: ['prompts', 'memories'],
      page: 1,
      per_page: 20,
      include_shared: true,
    }

    await searchService.search(teamId, req)

    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/{team_id}/search',
      { params: { path: { team_id: teamId } }, body: req }
    )
  })

  it('forwards an optional project_id filter unchanged', async () => {
    mockGeneratedClient.POST.mockReturnValue(success(response))
    const req: SearchRequest = {
      query: 'hello',
      project_id: '7c9e6679-7425-40de-944b-e07fc1f90ae7',
      page: 1,
      per_page: 20,
      include_shared: true,
    }

    await searchService.search(teamId, req)

    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/{team_id}/search',
      { params: { path: { team_id: teamId } }, body: req }
    )
  })

  it('throws ApiError with backend detail on RFC 9457 error', async () => {
    mockGeneratedClient.POST.mockReturnValue(
      Promise.resolve({
        error: {
          type: 'https://api.vibexp.io/errors/BAD_REQUEST',
          title: 'Bad Request',
          status: 400,
          detail: 'query is required',
          code: 'BAD_REQUEST',
          request_id: 'req-1',
          timestamp: '2024-01-01T10:00:00Z',
        },
        response: { ok: false, status: 400, statusText: 'Bad Request' },
      })
    )

    await expect(
      searchService.search(teamId, {
        query: '',
        page: 1,
        per_page: 20,
        include_shared: true,
      })
    ).rejects.toThrow('query is required')
  })

  describe('summarize', () => {
    const summary = {
      summary: 'An answer [1]',
      sources: [],
      model: 'gpt-test',
      provider_id: 'prov-1',
      generated_at: '2024-01-01T00:00:00Z',
    }

    it('posts to the summary endpoint on the long-running client', async () => {
      mockLongRunningClient.POST.mockReturnValue(success(summary))
      const req = {
        query: 'hello',
        types: ['memories' as const],
        include_shared: true,
      }

      const result = await searchService.summarize(teamId, req)

      expect(mockLongRunningClient.POST).toHaveBeenCalledWith(
        '/api/v1/{team_id}/search/summary',
        { params: { path: { team_id: teamId } }, body: req }
      )
      expect(mockGeneratedClient.POST).not.toHaveBeenCalled()
      expect(result).toEqual(summary)
    })

    it('surfaces an AI_SUMMARY_* problem as an ApiError with its code', async () => {
      mockLongRunningClient.POST.mockReturnValue(
        Promise.resolve({
          error: {
            type: 'https://api.vibexp.io/errors/AI_SUMMARY_TIMEOUT',
            title: 'Gateway Timeout',
            status: 504,
            detail: 'the model did not answer in time',
            code: 'AI_SUMMARY_TIMEOUT',
            request_id: 'req-1',
            timestamp: '2024-01-01T10:00:00Z',
          },
          response: { ok: false, status: 504, statusText: 'Gateway Timeout' },
        })
      )

      await expect(
        searchService.summarize(teamId, { query: 'q', include_shared: true })
      ).rejects.toMatchObject({ code: 'AI_SUMMARY_TIMEOUT', status: 504 })
    })
  })
})
