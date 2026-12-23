import { act, renderHook } from '@testing-library/react'
import type { Mocked } from 'vitest'

vi.mock('../organizationTeamsService', () => ({
  organizationTeamsService: { searchMembers: vi.fn() },
}))

import { organizationTeamsService } from '../organizationTeamsService'
import {
  MEMBER_SEARCH_DEBOUNCE_MS,
  useOrganizationMemberSearch,
} from '../useOrganizationMemberSearch'

const service = organizationTeamsService as Mocked<
  typeof organizationTeamsService
>

const ada = {
  user_id: 'u-ada',
  email: 'ada@example.com',
  name: 'Ada',
  avatar_url: null,
  role: 'member' as const,
  team_count: 0,
  joined_at: '2026-12-01T00:00:00Z',
}

async function settle() {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(MEMBER_SEARCH_DEBOUNCE_MS + 10)
  })
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.clearAllMocks()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('useOrganizationMemberSearch', () => {
  it('does not search while disabled', async () => {
    renderHook(() =>
      useOrganizationMemberSearch({
        organizationId: 'org-1',
        query: '',
        enabled: false,
      })
    )
    await settle()
    expect(service.searchMembers).not.toHaveBeenCalled()
  })

  it('searches the trimmed query once typing pauses', async () => {
    service.searchMembers.mockResolvedValue([ada])
    const { result, rerender } = renderHook(
      ({ query }) =>
        useOrganizationMemberSearch({
          organizationId: 'org-1',
          query,
          enabled: true,
        }),
      { initialProps: { query: ' a' } }
    )
    expect(result.current.loading).toBe(true)
    rerender({ query: ' ad ' })
    await settle()

    expect(service.searchMembers).toHaveBeenCalledTimes(1)
    expect(service.searchMembers).toHaveBeenCalledWith('org-1', 'ad')
    expect(result.current).toEqual({
      members: [ada],
      loading: false,
      failed: false,
    })
  })

  it('reports a failed search with no members', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
    service.searchMembers.mockRejectedValue(new Error('boom'))
    const { result } = renderHook(() =>
      useOrganizationMemberSearch({
        organizationId: 'org-1',
        query: '',
        enabled: true,
      })
    )
    await settle()

    expect(result.current).toEqual({
      members: [],
      loading: false,
      failed: true,
    })
  })
})
