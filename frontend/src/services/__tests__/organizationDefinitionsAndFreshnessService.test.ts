import { beforeEach, describe, expect, it, vi } from 'vitest'

const client = vi.hoisted(() => ({
  GET: vi.fn(),
  POST: vi.fn(),
}))

vi.mock('@/lib/apiClientGenerated', () => ({
  generatedClient: client,
  unwrap: async <T>(promise: Promise<{ data?: T; error?: unknown }>) => {
    const res = await promise
    if (res.error) {
      throw res.error instanceof Error ? res.error : new Error('Request failed')
    }
    return res.data as T
  },
}))

import { organizationDefinitionsAndFreshnessService } from '../organizationDefinitionsAndFreshnessService'

beforeEach(() => {
  vi.clearAllMocks()
})

describe('organizationDefinitionsAndFreshnessService', () => {
  it('paginates through all organization teams', async () => {
    client.GET.mockResolvedValueOnce({
      data: {
        teams: [{ id: 'team-1', name: 'Platform' }],
        page: 1,
        per_page: 100,
        total_count: 2,
        total_pages: 2,
      },
    }).mockResolvedValueOnce({
      data: {
        teams: [{ id: 'team-2', name: 'Design' }],
        page: 2,
        per_page: 100,
        total_count: 2,
        total_pages: 2,
      },
    })

    const teams =
      await organizationDefinitionsAndFreshnessService.listAllTeams('org-1')
    expect(teams).toEqual([
      { id: 'team-1', name: 'Platform' },
      { id: 'team-2', name: 'Design' },
    ])
    expect(client.GET).toHaveBeenNthCalledWith(
      1,
      '/api/v1/organizations/{organization_id}/teams',
      {
        params: {
          path: { organization_id: 'org-1' },
          query: { page: 1, limit: 100 },
        },
      }
    )
    expect(client.GET).toHaveBeenNthCalledWith(
      2,
      '/api/v1/organizations/{organization_id}/teams',
      {
        params: {
          path: { organization_id: 'org-1' },
          query: { page: 2, limit: 100 },
        },
      }
    )
  })

  it('paginates through all organization projects', async () => {
    client.GET.mockResolvedValueOnce({
      data: {
        projects: [
          {
            id: 'proj-1',
            name: 'Core API',
            team: { id: 'team-1', name: 'Platform' },
          },
        ],
        page: 1,
        per_page: 100,
        total_count: 2,
        total_pages: 2,
      },
    }).mockResolvedValueOnce({
      data: {
        projects: [
          {
            id: 'proj-2',
            name: 'Brand Kit',
            team: { id: 'team-2', name: 'Design' },
          },
        ],
        page: 2,
        per_page: 100,
        total_count: 2,
        total_pages: 2,
      },
    })

    const projects =
      await organizationDefinitionsAndFreshnessService.listAllProjects('org-1')
    expect(projects).toEqual([
      { id: 'proj-1', teamId: 'team-1', name: 'Core API' },
      { id: 'proj-2', teamId: 'team-2', name: 'Brand Kit' },
    ])
    expect(client.GET).toHaveBeenCalledTimes(2)
  })

  it('fetches team usage and copies freshness rules', async () => {
    client.GET.mockResolvedValueOnce({ data: { nothing_left_to_move: true } })
    await organizationDefinitionsAndFreshnessService.getTeamUsage('org-1')
    expect(client.GET).toHaveBeenCalledWith(
      '/api/v1/organizations/{organization_id}/settings/team-usage',
      { params: { path: { organization_id: 'org-1' } } }
    )

    client.POST.mockResolvedValueOnce({ data: { rules: [] } })
    await organizationDefinitionsAndFreshnessService.copyFreshnessRulesFromTeam(
      'org-1',
      { source_team_id: 'team-1', whole_team_target: 'source_team' }
    )
    expect(client.POST).toHaveBeenCalledWith(
      '/api/v1/organizations/{organization_id}/settings/freshness/rules/copy-from-team',
      {
        params: { path: { organization_id: 'org-1' } },
        body: { source_team_id: 'team-1', whole_team_target: 'source_team' },
      }
    )
  })

  it('previews and promotes statuses and artifact types', async () => {
    client.GET.mockResolvedValue({ data: { slug: 'custom' } })
    client.POST.mockResolvedValue({ data: { promoted_teams_count: 1 } })

    await organizationDefinitionsAndFreshnessService.previewPromoteStatus(
      'org-1',
      'prompt',
      'needs-review'
    )
    expect(client.GET).toHaveBeenCalledWith(
      '/api/v1/organizations/{organization_id}/settings/statuses/promote-preview',
      {
        params: {
          path: { organization_id: 'org-1' },
          query: { resource_type: 'prompt', slug: 'needs-review' },
        },
      }
    )

    await organizationDefinitionsAndFreshnessService.promoteStatus('org-1', {
      resource_type: 'prompt',
      slug: 'needs-review',
      name: 'Needs Review',
    })
    expect(client.POST).toHaveBeenCalledWith(
      '/api/v1/organizations/{organization_id}/settings/statuses/promote',
      {
        params: { path: { organization_id: 'org-1' } },
        body: {
          resource_type: 'prompt',
          slug: 'needs-review',
          name: 'Needs Review',
        },
      }
    )

    await organizationDefinitionsAndFreshnessService.previewPromoteType(
      'org-1',
      'artifact',
      'runbook'
    )
    expect(client.GET).toHaveBeenCalledWith(
      '/api/v1/organizations/{organization_id}/settings/types/promote-preview',
      {
        params: {
          path: { organization_id: 'org-1' },
          query: { resource_type: 'artifact', slug: 'runbook' },
        },
      }
    )

    await organizationDefinitionsAndFreshnessService.promoteType('org-1', {
      resource_type: 'artifact',
      slug: 'runbook',
      name: 'Runbook',
    })
    expect(client.POST).toHaveBeenCalledWith(
      '/api/v1/organizations/{organization_id}/settings/types/promote',
      {
        params: { path: { organization_id: 'org-1' } },
        body: {
          resource_type: 'artifact',
          slug: 'runbook',
          name: 'Runbook',
        },
      }
    )
  })
})
