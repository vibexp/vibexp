/**
 * useAdminTeamSearch (#461): the paginated, debounced team search behind the
 * admin team picker.
 *
 * Tested directly because the two behaviours that matter — bounded page size and
 * the stale-response guard — are invisible through the picker UI.
 */
import { act, render, screen, waitFor } from '@testing-library/react'
import type { Mocked } from 'vitest'

import type {
  AdminTeamListItem,
  AdminTeamListResponse,
} from '@/services/adminService'

vi.mock('@/services/adminService', () => ({
  adminService: { listTeams: vi.fn() },
}))

import { adminService } from '@/services/adminService'

import { useAdminTeamSearch } from '../useAdminTeamSearch'

/** The #1138 count and configuration fields every team list row carries. */
const TEAM_COUNTS = {
  owner_count: 1,
  admin_count: 0,
  project_count: 1,
  resource_counts: {
    prompts: 0,
    memories: 0,
    artifacts: 0,
    blueprints: 0,
    agents: 0,
    feeds: 0,
    feed_items: 0,
    comments: 0,
    attachments: 0,
    total: 0,
  },
  configuration: {
    embedding_configured: false,
    llm_configured: false,
    ai_summary_enabled: false,
    email_configured: false,
    github_configured: false,
    search_settings_customized: false,
    freshness_enabled: false,
  },
} satisfies Partial<AdminTeamListItem>

const mockAdminService = adminService as Mocked<typeof adminService>

function team(id: string, name: string): AdminTeamListItem {
  return {
    id,
    name,
    slug: name.toLowerCase(),
    is_personal: false,
    owner: { id: `o-${id}`, email: `${id}@example.com`, name: 'Owner' },
    member_count: 1,
    ...TEAM_COUNTS,
    created_at: '2026-01-01T00:00:00Z',
  }
}

function pageOf(
  teams: AdminTeamListItem[],
  page: number,
  totalPages: number
): AdminTeamListResponse {
  return {
    teams,
    total_count: totalPages * 25,
    page,
    per_page: 25,
    total_pages: totalPages,
  }
}

/**
 * Fake timers that move only when a test moves them. The repo-wide default
 * (`shouldAdvanceTime` in vitest.config.ts) also lets real time through, so on
 * a busy machine a 300 ms debounce fired before the test reached 300 ms (#1861).
 */
function freezeTimers() {
  vi.useFakeTimers({ shouldAdvanceTime: false })
}

let hook: ReturnType<typeof useAdminTeamSearch>

function Probe() {
  hook = useAdminTeamSearch()
  return (
    <ul data-testid="names">
      {hook.teams.map(t => (
        <li key={t.id}>{t.name}</li>
      ))}
    </ul>
  )
}

beforeEach(() => {
  vi.clearAllMocks()
})

it('loads the first page sorted by name, bounded in size', async () => {
  mockAdminService.listTeams.mockResolvedValue(
    pageOf([team('t1', 'Alpha')], 1, 1)
  )
  render(<Probe />)

  await waitFor(() => {
    expect(screen.getByText('Alpha')).toBeInTheDocument()
  })
  const query = mockAdminService.listTeams.mock.calls[0][0]
  // Bounded: "fetch every team to fill a dropdown" grows without limit on an
  // instance with a personal workspace per user.
  expect(query.limit).toBe(25)
  expect(query.page).toBe(1)
  expect(query.sort_by).toBe('name')
  expect(query.sort_order).toBe('asc')
  expect(query.search).toBeUndefined()
})

it('appends the next page instead of replacing the list', async () => {
  mockAdminService.listTeams
    .mockResolvedValueOnce(pageOf([team('t1', 'Alpha')], 1, 2))
    .mockResolvedValueOnce(pageOf([team('t2', 'Beta')], 2, 2))
  render(<Probe />)
  await waitFor(() => {
    expect(screen.getByText('Alpha')).toBeInTheDocument()
  })
  expect(hook.hasMore).toBe(true)

  act(() => {
    hook.loadMore()
  })

  await waitFor(() => {
    expect(screen.getByText('Beta')).toBeInTheDocument()
  })
  expect(screen.getByText('Alpha')).toBeInTheDocument()
  expect(hook.hasMore).toBe(false)
})

it('does not page past the end', async () => {
  mockAdminService.listTeams.mockResolvedValue(
    pageOf([team('t1', 'Alpha')], 1, 1)
  )
  render(<Probe />)
  await waitFor(() => {
    expect(screen.getByText('Alpha')).toBeInTheDocument()
  })

  act(() => {
    hook.loadMore()
    hook.loadMore()
  })

  // hasMore is false, so the scroll handler calling loadMore freely is safe.
  await waitFor(() => {
    expect(mockAdminService.listTeams).toHaveBeenCalledTimes(1)
  })
})

it('debounces a query change and resets to page 1', async () => {
  mockAdminService.listTeams.mockResolvedValue(
    pageOf([team('t1', 'Alpha')], 1, 3)
  )
  render(<Probe />)
  await waitFor(() => {
    expect(screen.getByText('Alpha')).toBeInTheDocument()
  })
  act(() => {
    hook.loadMore()
  })
  await waitFor(() => {
    expect(mockAdminService.listTeams).toHaveBeenCalledTimes(2)
  })

  act(() => {
    hook.setQuery('de')
    hook.setQuery('des')
  })

  await waitFor(() => {
    const last = mockAdminService.listTeams.mock.calls.at(-1)?.[0]
    expect(last?.search).toBe('des')
  })
  const last = mockAdminService.listTeams.mock.calls.at(-1)?.[0]
  // A new query must start from page 1, or the first screen of results is
  // whatever page the previous query happened to be on.
  expect(last?.page).toBe(1)
  // Two rapid keystrokes, one request.
  expect(mockAdminService.listTeams).toHaveBeenCalledTimes(3)
})

it('keeps the pages scrolled in while the query is unchanged (#1448)', async () => {
  // Fake timers, so "after the debounce" is a step of the test, not a race with
  // how fast the machine runs it.
  freezeTimers()
  try {
    mockAdminService.listTeams
      .mockResolvedValueOnce(pageOf([team('t1', 'Alpha')], 1, 2))
      .mockResolvedValueOnce(pageOf([team('t2', 'Beta')], 2, 2))
      .mockResolvedValue(pageOf([team('t1', 'Alpha')], 1, 2))
    render(<Probe />)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(screen.getByText('Alpha')).toBeInTheDocument()

    // Scrolled to page 2 before the search debounce would have elapsed.
    act(() => {
      hook.loadMore()
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(screen.getByText('Beta')).toBeInTheDocument()

    // Well past the debounce: nothing was typed, so nothing is searched again
    // and the list is not reset to page 1.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000)
    })
    expect(mockAdminService.listTeams).toHaveBeenCalledTimes(2)
    expect(hook.loading).toBe(false)
    expect(screen.getByText('Alpha')).toBeInTheDocument()
    expect(screen.getByText('Beta')).toBeInTheDocument()
  } finally {
    vi.useRealTimers()
  }
})

it('waits for typing to pause, then searches once from page 1', async () => {
  freezeTimers()
  try {
    mockAdminService.listTeams
      .mockResolvedValueOnce(pageOf([team('t1', 'Alpha')], 1, 2))
      .mockResolvedValueOnce(pageOf([team('t2', 'Beta')], 2, 2))
      .mockResolvedValue(pageOf([team('t3', 'Delta')], 1, 1))
    render(<Probe />)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    // The first page must have settled before loadMore can take the second:
    // wait for it rather than assume one flush is enough, which is what made
    // this test fail under full-suite load.
    await vi.waitFor(() => {
      expect(hook.loading).toBe(false)
    })
    act(() => {
      hook.loadMore()
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    await vi.waitFor(() => {
      expect(hook.loadingMore).toBe(false)
    })
    expect(mockAdminService.listTeams).toHaveBeenCalledTimes(2)

    // Two keystrokes in separate renders, 100 ms apart.
    act(() => {
      hook.setQuery('d')
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(100)
    })
    act(() => {
      hook.setQuery('de')
    })

    // The second keystroke restarted the debounce: nothing yet at 299 ms.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(299)
    })
    expect(mockAdminService.listTeams).toHaveBeenCalledTimes(2)

    // At 300 ms, one request for the last text, from page 1.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(mockAdminService.listTeams).toHaveBeenCalledTimes(3)
    expect(mockAdminService.listTeams.mock.calls[2][0]).toMatchObject({
      search: 'de',
      page: 1,
    })
    expect(screen.getByText('Delta')).toBeInTheDocument()

    // And nothing more afterwards.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000)
    })
    expect(mockAdminService.listTeams).toHaveBeenCalledTimes(3)
  } finally {
    vi.useRealTimers()
  }
})

it('cancels the pending reset when the query is typed back before the debounce', async () => {
  freezeTimers()
  try {
    mockAdminService.listTeams
      .mockResolvedValueOnce(pageOf([team('t1', 'Alpha')], 1, 2))
      .mockResolvedValueOnce(pageOf([team('t2', 'Beta')], 2, 2))
      .mockResolvedValue(pageOf([team('t1', 'Alpha')], 1, 2))
    render(<Probe />)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    act(() => {
      hook.loadMore()
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(screen.getByText('Beta')).toBeInTheDocument()

    // Typed and erased within the debounce: back to the searched text.
    act(() => {
      hook.setQuery('x')
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(100)
    })
    act(() => {
      hook.setQuery('')
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000)
    })

    expect(mockAdminService.listTeams).toHaveBeenCalledTimes(2)
    expect(screen.getByText('Alpha')).toBeInTheDocument()
    expect(screen.getByText('Beta')).toBeInTheDocument()
  } finally {
    vi.useRealTimers()
  }
})

it('replaces the list on a new query rather than appending to it', async () => {
  mockAdminService.listTeams
    .mockResolvedValueOnce(pageOf([team('t1', 'Alpha')], 1, 1))
    .mockResolvedValueOnce(pageOf([team('t2', 'Beta')], 1, 1))
  render(<Probe />)
  await waitFor(() => {
    expect(screen.getByText('Alpha')).toBeInTheDocument()
  })

  act(() => {
    hook.setQuery('be')
  })

  await waitFor(() => {
    expect(screen.getByText('Beta')).toBeInTheDocument()
  })
  expect(screen.queryByText('Alpha')).not.toBeInTheDocument()
})

it('ignores a stale response that resolves after a newer one', async () => {
  let resolveFirst: (value: AdminTeamListResponse) => void = () => undefined
  mockAdminService.listTeams
    .mockReturnValueOnce(
      new Promise<AdminTeamListResponse>(resolve => {
        resolveFirst = resolve
      })
    )
    .mockResolvedValueOnce(pageOf([team('t2', 'Beta')], 1, 1))
  render(<Probe />)

  act(() => {
    hook.setQuery('be')
  })
  await waitFor(() => {
    expect(screen.getByText('Beta')).toBeInTheDocument()
  })

  // The first, now-obsolete request finally answers. Awaiting a resolved promise
  // inside act() lets its .then handlers flush before the assertions below.
  await act(async () => {
    resolveFirst(pageOf([team('t1', 'Alpha')], 1, 1))
    await Promise.resolve()
  })

  // It must not overwrite the newer query's results — the classic search race.
  expect(screen.queryByText('Alpha')).not.toBeInTheDocument()
  expect(screen.getByText('Beta')).toBeInTheDocument()
})

it('surfaces a load failure', async () => {
  mockAdminService.listTeams.mockRejectedValue(new Error('boom'))
  render(<Probe />)

  await waitFor(() => {
    expect(hook.error).toBe('boom')
  })
  expect(hook.loading).toBe(false)
})
