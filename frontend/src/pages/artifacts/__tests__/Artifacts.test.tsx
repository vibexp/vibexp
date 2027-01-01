import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, useLocation } from 'react-router'
import type { Mock } from 'vitest'

import type { Project } from '@/services/projectService'

// The team's status catalog (#1263), settable per test. Empty and answered by
// default — a team with no custom statuses — so every other case in this file
// sees the page exactly as the descriptor alone describes it.
const statusCatalog = vi.hoisted(() => ({
  statuses: [] as unknown[],
  isLoading: false,
}))
vi.mock('@/hooks/useStatusCatalog', () => ({
  useStatusCatalog: () => statusCatalog,
}))

// Mock Radix Select — it can loop in JSDOM (same approach as Feeds.test.tsx)
vi.mock('@/components/ui/select', () => ({
  Select: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="select">{children}</div>
  ),
  SelectTrigger: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="select-trigger">{children}</div>
  ),
  SelectValue: ({ placeholder }: { placeholder?: string }) => (
    <span>{placeholder}</span>
  ),
  SelectContent: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="select-content">{children}</div>
  ),
  SelectItem: ({
    children,
    value,
  }: {
    children: React.ReactNode
    value: string
  }) => <div data-value={value}>{children}</div>,
}))

vi.mock('@/services/artifactService', () => ({
  artifactService: {
    getArtifacts: vi.fn(),
    deleteArtifact: vi.fn(),
  },
}))

vi.mock('@/hooks/useTypes', () => ({
  useTypes: () => ({ types: [], loading: false }),
}))

// Only the catalog client is mocked; parseMetadataFilter/serializeMetadataFilter
// stay real, since the URL round-trip is exactly what these tests assert.
vi.mock('@/services/metadataService', async () => {
  const actual = await vi.importActual<
    typeof import('@/services/metadataService')
  >('@/services/metadataService')
  return {
    ...actual,
    metadataService: { listKeys: vi.fn(), listValues: vi.fn() },
  }
})

// MetadataFilter is a Radix Popover + cmdk, which the Select mock above does
// not cover; these are the layout APIs jsdom lacks.
beforeAll(() => {
  global.ResizeObserver = class {
    observe(): void {}
    unobserve(): void {}
    disconnect(): void {}
  }
  Element.prototype.scrollIntoView = vi.fn()
  Element.prototype.hasPointerCapture = vi.fn()
  Element.prototype.releasePointerCapture = vi.fn()
})

// Mock TeamContext — stable references
// usePermissions (#225) reads the signed-in user for own-vs-any delete gating.
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: 'user-1' } }),
}))

vi.mock('@/contexts/TeamContext', () => {
  const currentTeam = {
    id: 'team-1',
    name: 'Test Team',
    access: 'member',
    permissions: [
      'resource.create',
      'resource.update.any',
      'resource.delete.own',
      'resource.delete.any',
    ],
  }
  return {
    useTeam: () => ({ currentTeam, teams: [currentTeam], isLoading: false }),
  }
})

// Mock ProjectContext — mutable so tests choose the global selection
const projectContextValue: {
  currentProject: Project | null
  setCurrentProject: Mock
  isLoading: boolean
} = {
  currentProject: null,
  setCurrentProject: vi.fn(),
  isLoading: false,
}
vi.mock('@/contexts/ProjectContext', () => ({
  useProject: () => projectContextValue,
}))

vi.mock('@/hooks', () => {
  const showSuccess = vi.fn()
  const showError = vi.fn()
  const trackEvent = vi.fn()
  return {
    useAlerts: () => ({ showSuccess, showError }),
    useAnalytics: () => ({ trackEvent }),
  }
})

vi.mock('@/hooks/useErrorHandler', () => {
  const handleError = vi.fn()
  return {
    useErrorHandler: () => ({ handleError }),
  }
})

import React from 'react'

import { artifactService } from '@/services/artifactService'
import { metadataService } from '@/services/metadataService'

import { Artifacts } from '../Artifacts'

const emptyResponse = {
  artifacts: [],
  total_count: 0,
  page: 1,
  per_page: 20,
  total_pages: 0,
}

/** One row: enough for the list to stop being a blank slate. */
const oneArtifactResponse = {
  ...emptyResponse,
  artifacts: [
    {
      id: 'artifact-1',
      project_id: 'proj-1',
      slug: 'sprint-report',
      user_id: 'user-1',
      title: 'Sprint Report',
      description: '',
      content: '',
      type: 'general',
      status: 'active',
      metadata: {},
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-02T00:00:00Z',
    },
  ],
  total_count: 1,
  total_pages: 1,
}

const alpha: Project = {
  id: 'p1',
  user_id: 'user-1',
  team_id: 'team-1',
  name: 'Alpha Project',
  slug: 'alpha-project',
  description: '',
  git_url: '',
  homepage: '',
  created_at: '2024-01-01T00:00:00Z',
  updated_at: '2024-01-01T00:00:00Z',
  version: 1,
  github_connected: false,
}

let currentSearch = ''

function LocationProbe() {
  currentSearch = useLocation().search
  return null
}

/** The filter object of the most recent getArtifacts call. */
const lastQuery = () => {
  const { calls } = (artifactService.getArtifacts as Mock).mock
  return calls[calls.length - 1][1] as Record<string, unknown>
}

function artifactsTree(initialEntry: string) {
  return (
    <MemoryRouter initialEntries={[initialEntry]}>
      <Artifacts />
      <LocationProbe />
    </MemoryRouter>
  )
}

function renderArtifacts(initialEntry = '/artifacts') {
  currentSearch = ''
  return render(artifactsTree(initialEntry))
}

describe('Artifacts page — global project filter', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    projectContextValue.currentProject = null
    projectContextValue.isLoading = false
    ;(artifactService.getArtifacts as Mock).mockResolvedValue(emptyResponse)
    ;(metadataService.listKeys as Mock).mockResolvedValue({
      keys: ['env', 'team'],
      truncated: false,
    })
    ;(metadataService.listValues as Mock).mockResolvedValue({
      values: ['prod', 'staging'],
      truncated: false,
    })
  })

  it('fetches without project_id under "All projects"', async () => {
    renderArtifacts()

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalledWith(
        'team-1',
        expect.objectContaining({ project_id: undefined })
      )
    })
  })

  it('fetches scoped to the globally selected project', async () => {
    projectContextValue.currentProject = alpha
    renderArtifacts()

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalledWith(
        'team-1',
        expect.objectContaining({ project_id: 'p1' })
      )
    })
  })

  it('does not fetch while the persisted project selection is restoring', async () => {
    projectContextValue.isLoading = true
    renderArtifacts()

    // Flush pending effects/microtasks, then assert no fetch happened
    await new Promise(resolve => setTimeout(resolve, 0))
    expect(artifactService.getArtifacts).not.toHaveBeenCalled()
  })

  it('a selected project alone is NOT a page filter', async () => {
    // The project comes from the global header selector, not this page's filter
    // bar, so counting it would promise a `Clear filters` that cannot clear it
    // (#523, matching #522).
    projectContextValue.currentProject = alpha
    renderArtifacts()

    await waitFor(() => {
      expect(screen.getByText('No artifacts yet')).toBeInTheDocument()
    })
    expect(
      screen.queryByRole('button', { name: 'Clear filters' })
    ).not.toBeInTheDocument()
  })

  it('a restoring persisted project does not clobber a shared link’s page', async () => {
    projectContextValue.isLoading = true
    projectContextValue.currentProject = null

    const { rerender } = renderArtifacts('/artifacts?page=3')
    expect(artifactService.getArtifacts).not.toHaveBeenCalled()

    projectContextValue.isLoading = false
    projectContextValue.currentProject = alpha
    rerender(artifactsTree('/artifacts?page=3'))

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery().page).toBe(3)
    expect(lastQuery().project_id).toBe('p1')
  })
})

describe('Artifacts page — URL-synced filters (#523)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    projectContextValue.currentProject = null
    projectContextValue.isLoading = false
    ;(artifactService.getArtifacts as Mock).mockResolvedValue(emptyResponse)
    ;(metadataService.listKeys as Mock).mockResolvedValue({
      keys: ['env', 'team'],
      truncated: false,
    })
    ;(metadataService.listValues as Mock).mockResolvedValue({
      values: ['prod', 'staging'],
      truncated: false,
    })
  })

  it('keeps defaults out of the URL and sends no filter params', async () => {
    renderArtifacts()

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery()).toEqual(
      expect.objectContaining({
        page: 1,
        limit: 20,
        search: undefined,
        type: undefined,
        status: undefined,
        metadata: undefined,
        sort_order: 'desc',
      })
    )
    expect(currentSearch).toBe('')
  })

  it('rehydrates search, status and metadata from the URL on mount', async () => {
    renderArtifacts(
      '/artifacts?search=spec&status=draft&metadata=%7B%22env%22%3A%5B%22prod%22%5D%7D&page=2'
    )

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    const query = lastQuery()
    expect(query.search).toBe('spec')
    expect(query.status).toBe('draft')
    // The param goes on the wire as the raw JSON object, encoded exactly once.
    expect(query.metadata).toBe('{"env":["prod"]}')
    expect(query.page).toBe(2)
    expect(
      screen.getByRole('textbox', { name: 'Search artifacts' })
    ).toHaveValue('spec')
    expect(screen.getByTestId('metadata-chip-env')).toHaveTextContent(
      'env: prod'
    )
  })

  it('ignores a malformed metadata param instead of sending garbage', async () => {
    renderArtifacts('/artifacts?metadata=not-json')

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery().metadata).toBeUndefined()
    expect(screen.queryByTestId('metadata-chip-env')).not.toBeInTheDocument()
    expect(await screen.findByText('No artifacts yet')).toBeInTheDocument()
  })

  it('ignores an empty type param rather than forwarding an empty string', async () => {
    // `type` is an open string, so unlike `status` there is no enum coercion to
    // absorb a junk value.
    renderArtifacts('/artifacts?type=')

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery().type).toBeUndefined()
  })

  it('ignores a status outside the enum rather than forwarding it', async () => {
    renderArtifacts('/artifacts?status=nonsense')

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery().status).toBeUndefined()
  })

  it('committing a metadata chip sends the JSON param and resets to page 1', async () => {
    // The filter row only exists once the list holds something (it is
    // dropped on a blank slate), so the first load returns a row.
    ;(artifactService.getArtifacts as Mock).mockResolvedValueOnce(
      oneArtifactResponse
    )
    renderArtifacts('/artifacts?page=4')
    await waitFor(() => {
      expect(lastQuery().page).toBe(4)
    })

    const user = userEvent.setup()
    await user.click(
      screen.getByRole('combobox', { name: 'Filter artifacts by metadata' })
    )
    await user.click(await screen.findByText('env'))
    await user.click(await screen.findByText('prod'))
    await user.click(screen.getByRole('button', { name: 'Apply env filter' }))

    await waitFor(() => {
      expect(lastQuery().metadata).toBe('{"env":["prod"]}')
    })
    expect(lastQuery().page).toBe(1)
    expect(currentSearch).toContain('metadata=')
  })

  it('removing the chip drops the param entirely', async () => {
    renderArtifacts('/artifacts?metadata=%7B%22env%22%3A%5B%22prod%22%5D%7D')
    await waitFor(() => {
      expect(lastQuery().metadata).toBe('{"env":["prod"]}')
    })

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Remove env filter' }))

    await waitFor(() => {
      expect(lastQuery().metadata).toBeUndefined()
    })
    expect(currentSearch).not.toContain('metadata')
  })

  it('debounces the search box into a single request', async () => {
    // The filter row only exists once the list holds something (it is
    // dropped on a blank slate), so the first load returns a row.
    ;(artifactService.getArtifacts as Mock).mockResolvedValueOnce(
      oneArtifactResponse
    )
    renderArtifacts()
    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    const before = (artifactService.getArtifacts as Mock).mock.calls.length

    const user = userEvent.setup()
    await user.type(
      screen.getByRole('textbox', { name: 'Search artifacts' }),
      'api'
    )

    await waitFor(
      () => {
        expect(lastQuery().search).toBe('api')
      },
      { timeout: 2000 }
    )
    expect((artifactService.getArtifacts as Mock).mock.calls).toHaveLength(
      before + 1
    )
    expect(currentSearch).toContain('search=api')
  })

  it('Clear filters empties the URL, the search box and the chips', async () => {
    renderArtifacts(
      '/artifacts?search=nope&status=draft&metadata=%7B%22env%22%3A%5B%22prod%22%5D%7D'
    )
    await screen.findByText('No artifacts match your filters')

    const user = userEvent.setup()
    // Unfiltered, the list has a row: a blank slate would drop the filter row
    // this test goes on to read.
    ;(artifactService.getArtifacts as Mock).mockResolvedValue(
      oneArtifactResponse
    )
    const [clear] = screen.getAllByRole('button', { name: 'Clear filters' })
    await user.click(clear)

    await waitFor(() => {
      expect(lastQuery().search).toBeUndefined()
    })
    expect(lastQuery().status).toBeUndefined()
    expect(lastQuery().metadata).toBeUndefined()
    expect(currentSearch).toBe('')
    expect(
      screen.getByRole('textbox', { name: 'Search artifacts' })
    ).toHaveValue('')
    expect(screen.queryByTestId('metadata-chip-env')).not.toBeInTheDocument()
  })
})

describe('Artifacts page — stale filter (#738)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    projectContextValue.currentProject = null
    projectContextValue.isLoading = false
    ;(artifactService.getArtifacts as Mock).mockResolvedValue(emptyResponse)
    ;(metadataService.listKeys as Mock).mockResolvedValue({
      keys: [],
      truncated: false,
    })
    ;(metadataService.listValues as Mock).mockResolvedValue({
      values: [],
      truncated: false,
    })
  })

  it('sends no freshness param by default', async () => {
    renderArtifacts()

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery().freshness).toBeUndefined()
  })

  it('forwards ?freshness=stale from the URL to the API', async () => {
    renderArtifacts('/artifacts?freshness=stale')

    await waitFor(() => {
      expect(lastQuery().freshness).toBe('stale')
    })
  })

  it('counts as an active filter, so Clear filters is offered', async () => {
    renderArtifacts('/artifacts?freshness=stale')
    await waitFor(() => {
      expect(lastQuery().freshness).toBe('stale')
    })

    expect(
      screen.getAllByRole('button', { name: 'Clear filters' }).length
    ).toBeGreaterThan(0)
  })

  it('Clear filters drops the filter from both the request and the URL', async () => {
    // The URL round-trip is what makes a "show me the stale ones" view
    // shareable; clearing must restore the unfiltered list exactly.
    renderArtifacts('/artifacts?freshness=stale')
    await waitFor(() => {
      expect(lastQuery().freshness).toBe('stale')
    })
    expect(currentSearch).toContain('freshness=stale')

    const user = userEvent.setup()
    const [clear] = screen.getAllByRole('button', { name: 'Clear filters' })
    await user.click(clear)

    await waitFor(() => {
      expect(lastQuery().freshness).toBeUndefined()
    })
    expect(currentSearch).not.toContain('freshness')
  })

  it('drops a junk URL value instead of forwarding a 400', async () => {
    // The API rejects anything but `stale`, and a silently ignored filter would
    // return the full list looking like a legitimate answer.
    renderArtifacts('/artifacts?freshness=bogus')

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery().freshness).toBeUndefined()
  })
})

describe('Artifacts page — descriptor-driven sorting (#908)', () => {
  // The table (and therefore the sortable headers) only renders once the list
  // is non-empty; an empty list swaps in the EmptyState instead.
  const oneArtifact = {
    ...emptyResponse,
    artifacts: [
      {
        id: 'artifact-1',
        project_id: 'proj-1',
        slug: 'sprint-report',
        user_id: 'user-1',
        title: 'Sprint Report',
        description: '',
        content: '',
        type: 'general',
        status: 'active',
        metadata: {},
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-02T00:00:00Z',
      },
    ],
    total_count: 1,
    total_pages: 1,
  }

  beforeEach(() => {
    vi.clearAllMocks()
    projectContextValue.currentProject = null
    projectContextValue.isLoading = false
    ;(artifactService.getArtifacts as Mock).mockResolvedValue(oneArtifact)
  })

  it('sorts by title, which the descriptor declares and the endpoint accepts', async () => {
    renderArtifacts()
    await screen.findByText('Sprint Report')

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Title' }))

    await waitFor(() => {
      expect(lastQuery()).toEqual(
        expect.objectContaining({ sort_by: 'title', sort_order: 'asc' })
      )
    })
    expect(currentSearch).toContain('sort_by=title')

    // Re-clicking the active column only flips the direction.
    await user.click(screen.getByRole('button', { name: 'Title' }))
    await waitFor(() => {
      expect(lastQuery()).toEqual(
        expect.objectContaining({ sort_by: 'title', sort_order: 'desc' })
      )
    })
  })

  it('leaves the status column unsortable — this endpoint 400s on sort_by=status', async () => {
    renderArtifacts()
    await screen.findByText('Sprint Report')

    expect(
      screen.queryByRole('button', { name: 'Status' })
    ).not.toBeInTheDocument()
  })

  it('falls back to updated_at when the URL names an undeclared sort column', async () => {
    renderArtifacts('/artifacts?sort_by=status')

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery().sort_by).toBe('updated_at')
  })
})

describe('Artifacts page — custom statuses (#1263)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    projectContextValue.currentProject = null
    projectContextValue.isLoading = false
    ;(artifactService.getArtifacts as Mock).mockResolvedValue(emptyResponse)
    statusCatalog.statuses = [
      { slug: 'in-review', name: 'In review', is_system: false },
    ]
    statusCatalog.isLoading = false
  })

  afterEach(() => {
    statusCatalog.statuses = []
    statusCatalog.isLoading = false
  })

  it('applies a custom status from the URL and sends its slug to the API', async () => {
    renderArtifacts('/artifacts?status=in-review')

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery().status).toBe('in-review')
  })

  // A reload: the page mounts before the catalog has answered. Sending the
  // value could 400 (it may be junk); dropping it would strip the filter the
  // user reloaded with. So the list waits for the answer.
  it('holds the list request for an unconfirmed status until the catalog answers, then sends it', async () => {
    statusCatalog.statuses = []
    statusCatalog.isLoading = true
    const view = renderArtifacts('/artifacts?status=in-review')

    // Long enough for a request that was going to fire to have fired.
    await act(async () => {
      await new Promise(resolve => setTimeout(resolve, 20))
    })
    expect(artifactService.getArtifacts).not.toHaveBeenCalled()

    statusCatalog.statuses = [
      { slug: 'in-review', name: 'In review', is_system: false },
    ]
    statusCatalog.isLoading = false
    view.rerender(artifactsTree('/artifacts?status=in-review'))

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalledTimes(1)
    })
    expect(lastQuery().status).toBe('in-review')
  })

  it('sends no status, and never the unknown value, once the catalog answers without it', async () => {
    statusCatalog.statuses = []
    statusCatalog.isLoading = true
    const view = renderArtifacts('/artifacts?status=deleted-elsewhere')

    await act(async () => {
      await new Promise(resolve => setTimeout(resolve, 20))
    })
    expect(artifactService.getArtifacts).not.toHaveBeenCalled()

    statusCatalog.isLoading = false
    view.rerender(artifactsTree('/artifacts?status=deleted-elsewhere'))

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalledTimes(1)
    })
    expect(lastQuery().status).toBeUndefined()
  })

  it('does not wait for the catalog to filter on a system status', async () => {
    statusCatalog.statuses = []
    statusCatalog.isLoading = true
    renderArtifacts('/artifacts?status=active')

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery().status).toBe('active')
  })

  it('drops a status that is in neither the descriptor nor the answered catalog', async () => {
    renderArtifacts('/artifacts?status=deleted-elsewhere')

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery().status).toBeUndefined()
  })

  it('shows a custom status by its display name, in a neutral badge', async () => {
    ;(artifactService.getArtifacts as Mock).mockResolvedValue({
      ...emptyResponse,
      artifacts: [
        {
          id: 'artifact-1',
          project_id: 'proj-1',
          slug: 'sprint-report',
          user_id: 'user-1',
          title: 'Sprint Report',
          description: '',
          content: '',
          type: 'general',
          status: 'in-review',
          metadata: {},
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-02T00:00:00Z',
        },
      ],
      total_count: 1,
      total_pages: 1,
    })
    renderArtifacts()

    // Scoped to the table: the filter bar offers the same name as an option.
    const table = await screen.findByRole('table')
    expect(within(table).getByText('In review')).toHaveClass('bg-muted')
  })

  it('shows the raw slug, in a neutral badge, for a status the catalog no longer has', async () => {
    statusCatalog.statuses = []
    ;(artifactService.getArtifacts as Mock).mockResolvedValue({
      ...emptyResponse,
      artifacts: [
        {
          id: 'artifact-1',
          project_id: 'proj-1',
          slug: 'sprint-report',
          user_id: 'user-1',
          title: 'Sprint Report',
          description: '',
          content: '',
          type: 'general',
          status: 'in-review',
          metadata: {},
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-02T00:00:00Z',
        },
      ],
      total_count: 1,
      total_pages: 1,
    })
    renderArtifacts()

    const table = await screen.findByRole('table')
    expect(within(table).getByText('in-review')).toHaveClass('bg-muted')
  })
})

describe('Artifacts page — lock filter (#1292)', () => {
  const lockedArtifact = {
    id: 'artifact-1',
    project_id: 'proj-1',
    project: null,
    slug: 'sprint-report',
    user_id: 'user-1',
    title: 'Sprint Report',
    description: '',
    content: '',
    type: 'general',
    status: 'active',
    metadata: {},
    labels: [],
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-02T00:00:00Z',
    lock: {
      locked_by: { user_id: 'user-2', display_name: 'Ada Lovelace' },
      comment: 'Used by the nightly release agent',
      locked_at: '2026-10-11T10:15:30Z',
    },
  }

  beforeEach(() => {
    vi.clearAllMocks()
    projectContextValue.currentProject = null
    projectContextValue.isLoading = false
    ;(artifactService.getArtifacts as Mock).mockResolvedValue(emptyResponse)
    ;(metadataService.listKeys as Mock).mockResolvedValue({
      keys: [],
      truncated: false,
    })
    ;(metadataService.listValues as Mock).mockResolvedValue({
      values: [],
      truncated: false,
    })
  })

  it('sends no locked param by default', async () => {
    renderArtifacts()

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery().locked).toBeUndefined()
    expect(currentSearch).toBe('')
  })

  it('forwards ?locked=locked to the API as locked: true', async () => {
    renderArtifacts('/artifacts?locked=locked')

    await waitFor(() => {
      expect(lastQuery().locked).toBe(true)
    })
  })

  it('drops a junk locked value rather than forwarding it', async () => {
    renderArtifacts('/artifacts?locked=bogus')

    await waitFor(() => {
      expect(artifactService.getArtifacts).toHaveBeenCalled()
    })
    expect(lastQuery().locked).toBeUndefined()
  })

  it('shows the lock icon on a locked row, through the real columns', async () => {
    ;(artifactService.getArtifacts as Mock).mockResolvedValue({
      ...emptyResponse,
      artifacts: [lockedArtifact],
      total_count: 1,
      total_pages: 1,
    })
    renderArtifacts()

    const table = await screen.findByRole('table')
    expect(
      within(table).getByRole('img', { name: 'Locked by Ada Lovelace' })
    ).toBeInTheDocument()
  })

  it('keeps the filter in the request and the URL across pagination', async () => {
    ;(artifactService.getArtifacts as Mock).mockResolvedValue({
      ...emptyResponse,
      artifacts: [lockedArtifact],
      total_count: 25,
      total_pages: 2,
    })
    renderArtifacts('/artifacts?locked=locked')
    await screen.findByText('Sprint Report')

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Next' }))

    await waitFor(() => {
      expect(lastQuery().page).toBe(2)
    })
    expect(lastQuery().locked).toBe(true)
    expect(currentSearch).toContain('locked=locked')
    expect(currentSearch).toContain('page=2')
  })

  it('counts as an active filter, and Clear filters drops it', async () => {
    renderArtifacts('/artifacts?locked=locked')
    await waitFor(() => {
      expect(lastQuery().locked).toBe(true)
    })

    const user = userEvent.setup()
    const [clear] = screen.getAllByRole('button', { name: 'Clear filters' })
    await user.click(clear)

    await waitFor(() => {
      expect(lastQuery().locked).toBeUndefined()
    })
    expect(currentSearch).not.toContain('locked')
  })
})
