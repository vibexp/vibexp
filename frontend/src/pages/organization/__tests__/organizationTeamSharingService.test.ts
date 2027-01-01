import { beforeEach, describe, expect, it, vi } from 'vitest'

const mockClient = vi.hoisted(() => ({
  GET: vi.fn(),
  PUT: vi.fn(),
}))

vi.mock('@/lib/apiClientGenerated', () => ({
  generatedClient: mockClient,
  unwrap: async <T>(promise: Promise<{ data?: T; error?: unknown }>) => {
    const result = await promise
    if (result.error) {
      throw result.error instanceof Error
        ? result.error
        : new Error('unexpected error')
    }
    return result.data as T
  },
}))

import {
  formatTeamSharingLabel,
  organizationTeamSharingService,
} from '../organizationTeamSharingService'

beforeEach(() => {
  vi.clearAllMocks()
})

describe('organizationTeamSharingService', () => {
  it('fetches team sharing settings via GET', async () => {
    const payload = {
      team_id: 'team-1',
      mode: 'all' as const,
      target_team_ids: [],
    }
    mockClient.GET.mockResolvedValue({ data: payload })

    const result = await organizationTeamSharingService.get('org-1', 'team-1')

    expect(mockClient.GET).toHaveBeenCalledWith(
      '/api/v1/organizations/{organization_id}/teams/{team_id}/sharing',
      { params: { path: { organization_id: 'org-1', team_id: 'team-1' } } }
    )
    expect(result).toEqual(payload)
  })

  it('updates team sharing settings via PUT', async () => {
    const body = { mode: 'selected' as const, target_team_ids: ['team-2'] }
    const payload = {
      team_id: 'team-1',
      mode: 'selected' as const,
      target_team_ids: ['team-2'],
    }
    mockClient.PUT.mockResolvedValue({ data: payload })

    const result = await organizationTeamSharingService.update(
      'org-1',
      'team-1',
      body
    )

    expect(mockClient.PUT).toHaveBeenCalledWith(
      '/api/v1/organizations/{organization_id}/teams/{team_id}/sharing',
      {
        params: { path: { organization_id: 'org-1', team_id: 'team-1' } },
        body,
      }
    )
    expect(result).toEqual(payload)
  })
})

describe('formatTeamSharingLabel', () => {
  it('returns null when sharing is undefined or off', () => {
    expect(formatTeamSharingLabel(undefined)).toBeNull()
    expect(
      formatTeamSharingLabel({ mode: 'off', target_team_ids: [] })
    ).toBeNull()
  })

  it('formats all and selected sharing modes cleanly', () => {
    expect(formatTeamSharingLabel({ mode: 'all', target_team_ids: [] })).toBe(
      'Shared · All teams'
    )
    expect(
      formatTeamSharingLabel({ mode: 'selected', target_team_ids: ['t1'] })
    ).toBe('Shared · 1 team')
    expect(
      formatTeamSharingLabel({
        mode: 'selected',
        target_team_ids: ['t1', 't2'],
      })
    ).toBe('Shared · 2 teams')
  })
})
