import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import type { Mocked } from 'vitest'

import type {
  StatusDefinition,
  StatusResourceType,
} from '@/services/statusService'
import type { Team } from '@/services/teamService'
import { ApiError } from '@/types/errors'

const adminTeam = {
  id: 'team-1',
  name: 'Test Team',
  role: 'member',
  permissions: ['team.settings.update'],
} as unknown as Team

const memberTeam = {
  id: 'team-1',
  name: 'Test Team',
  role: 'owner',
  permissions: ['resource.create'],
} as unknown as Team

const mockUseTeam = vi.hoisted(() => vi.fn())
vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => mockUseTeam(),
}))

const mockUseAuth = vi.hoisted(() => vi.fn())
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => mockUseAuth(),
}))

vi.mock('@/services/statusService', async () => {
  const actual = await vi.importActual<
    typeof import('@/services/statusService')
  >('@/services/statusService')
  return {
    ...actual,
    statusService: {
      list: vi.fn(),
      create: vi.fn(),
      rename: vi.fn(),
      remove: vi.fn(),
    },
  }
})

const mockHandleError = vi.hoisted(() => vi.fn(() => ({})))
vi.mock('@/hooks/useErrorHandler', () => ({
  useErrorHandler: () => ({ handleError: mockHandleError }),
}))

const mockToastSuccess = vi.hoisted(() => vi.fn())
vi.mock('@/lib/toast', () => ({
  toast: {
    success: (...a: unknown[]) => mockToastSuccess(...a),
    error: vi.fn(),
  },
}))

import { statusService } from '@/services/statusService'

import { Statuses } from '../Statuses'

const mocked = statusService as Mocked<typeof statusService>

const system = (
  resourceType: StatusResourceType,
  slug: string,
  name: string,
  usage = 0
): StatusDefinition => ({
  resource_type: resourceType,
  slug,
  name,
  is_system: true,
  source: 'system',
  is_live: slug !== 'draft',
  usage_count: usage,
})

const custom = (
  overrides: Partial<StatusDefinition> = {}
): StatusDefinition => ({
  id: 'status-1',
  resource_type: 'prompt',
  slug: 'in-review',
  name: 'In review',
  is_system: false,
  source: 'team',
  is_live: true,
  usage_count: 12,
  created_at: '2026-10-01T00:00:00Z',
  updated_at: '2026-10-01T00:00:00Z',
  ...overrides,
})

const promptStatuses = [
  system('prompt', 'draft', 'Draft', 4),
  system('prompt', 'published', 'Published', 9),
  custom(),
]

const artifactStatuses = [
  system('artifact', 'active', 'Active', 7),
  system('artifact', 'draft', 'Draft'),
  system('artifact', 'archived', 'Archived'),
  custom({
    id: 'status-2',
    resource_type: 'artifact',
    slug: 'approved',
    name: 'Approved',
    usage_count: 1,
  }),
]

const apiError = (status: number, detail: string) =>
  new ApiError({
    type: 'about:blank',
    title: 'Error',
    status,
    detail,
    code: status === 409 ? 'RESOURCE_ALREADY_EXISTS' : 'BAD_REQUEST',
    request_id: 'req-1',
    timestamp: '2026-10-01T00:00:00Z',
  })

const renderPage = (team: Team = adminTeam) =>
  render(
    <MemoryRouter>
      <Statuses team={team} />
    </MemoryRouter>
  )

beforeEach(() => {
  vi.clearAllMocks()
  mockUseTeam.mockReturnValue({ currentTeam: adminTeam, teams: [adminTeam] })
  mockUseAuth.mockReturnValue({ user: { id: 'user-1', organizations: [] } })
  mocked.list.mockImplementation((_teamId, resourceType) =>
    Promise.resolve(
      resourceType === 'artifact' ? artifactStatuses : promptStatuses
    )
  )
})

const rows = () => screen.getAllByTestId('status-item')

describe('Statuses — reading and legacy notices (#2003)', () => {
  it('lists system statuses then legacy team ones with no create or rename buttons', async () => {
    renderPage()

    await screen.findByText('In review')
    expect(mocked.list).toHaveBeenCalledWith('team-1', 'prompt')
    expect(screen.getByTestId('team-legacy-warning')).toBeInTheDocument()
    expect(screen.queryByTestId('create-status-button')).not.toBeInTheDocument()
    expect(screen.queryByTestId('rename-status-button')).not.toBeInTheDocument()

    const [draft, published, inReview] = rows()
    expect(within(draft).getByText('Draft')).toBeInTheDocument()
    expect(within(draft).getByText('System')).toBeInTheDocument()
    expect(within(draft).getByTestId('status-usage')).toHaveTextContent('4')
    expect(within(published).getByText('System')).toBeInTheDocument()
    expect(within(inReview).getByText('in-review')).toBeInTheDocument()
    expect(within(inReview).getByText('Legacy (team)')).toBeInTheDocument()
    expect(within(inReview).getByTestId('status-usage')).toHaveTextContent('12')
  })

  it('shows managed-by-organization notice with org link when team has no own statuses', async () => {
    mockUseAuth.mockReturnValue({
      user: {
        id: 'user-1',
        organizations: [
          { id: 'org-1', name: 'Acme', permissions: ['org.settings.update'] },
        ],
      },
    })
    mocked.list.mockResolvedValue([
      system('prompt', 'draft', 'Draft', 4),
      custom({ id: 'status-org', name: 'Reviewed', source: 'organization' }),
    ])
    renderPage()

    await screen.findByText('Reviewed')
    const [, inherited] = rows()
    expect(within(inherited).getByText('From organization')).toBeInTheDocument()
    expect(within(inherited).queryByRole('button')).toBeNull()
    expect(screen.queryByTestId('team-legacy-warning')).not.toBeInTheDocument()
    expect(screen.getByTestId('team-managed-by-org-notice')).toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: /Manage in organization statuses/i })
    ).toHaveAttribute('href', '/organization/settings/statuses')
  })

  it('offers one tab per resource type and loads tabs lazily', async () => {
    const user = userEvent.setup()
    renderPage()
    expect(screen.getAllByRole('tab').map(tab => tab.textContent)).toEqual([
      'Prompts',
      'Blueprints',
      'Memories',
      'Artifacts',
    ])
    await screen.findByText('In review')
    expect(mocked.list).toHaveBeenCalledTimes(1)

    await user.click(screen.getByRole('tab', { name: 'Artifacts' }))

    expect(await screen.findByText('Approved')).toBeInTheDocument()
    expect(mocked.list).toHaveBeenLastCalledWith('team-1', 'artifact')
    expect(screen.queryByText('In review')).not.toBeInTheDocument()
  })

  it('shows a skeleton while loading and retries on failure', async () => {
    const user = userEvent.setup()
    mocked.list.mockRejectedValueOnce(new Error('statuses down'))
    renderPage()

    const alert = await screen.findByTestId('statuses-error')
    expect(alert).toHaveTextContent("Couldn't load the prompt statuses")
    await user.click(within(alert).getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('In review')).toBeInTheDocument()
  })

  it('reads the team from its prop, never the ambient one (#584)', async () => {
    mockUseTeam.mockReturnValue({
      currentTeam: { id: 'team-a', name: 'Team A', permissions: [] },
      teams: [],
    })
    const urlTeam: Team = { ...adminTeam, id: 'team-b' }
    renderPage(urlTeam)

    await screen.findByText('In review')
    expect(mocked.list).toHaveBeenCalledWith('team-b', 'prompt')
    expect(mocked.list).not.toHaveBeenCalledWith('team-a', 'prompt')
    // URL team has team.settings.update -> delete button is shown (never create/rename).
    expect(screen.getByTestId('delete-status-button')).toBeInTheDocument()
    expect(screen.queryByTestId('create-status-button')).not.toBeInTheDocument()
  })
})

describe('Statuses — permission gating', () => {
  it('shows a member the full list and no delete control', async () => {
    renderPage(memberTeam)

    await screen.findByText('In review')
    expect(rows()).toHaveLength(3)
    expect(screen.queryByTestId('create-status-button')).not.toBeInTheDocument()
    expect(screen.queryByTestId('rename-status-button')).not.toBeInTheDocument()
    expect(screen.queryByTestId('delete-status-button')).not.toBeInTheDocument()
  })

  it('shows only delete on legacy custom rows with team.settings.update', async () => {
    renderPage(adminTeam)

    await screen.findByText('In review')
    expect(screen.queryByTestId('create-status-button')).not.toBeInTheDocument()
    expect(screen.queryByTestId('rename-status-button')).not.toBeInTheDocument()

    const deleteButtons = screen.getAllByTestId('delete-status-button')
    expect(deleteButtons).toHaveLength(1)
    expect(deleteButtons[0]).toHaveAttribute('aria-label', 'Delete In review')
    const [draft, published] = rows()
    expect(within(draft).queryByRole('button')).not.toBeInTheDocument()
    expect(within(published).queryByRole('button')).not.toBeInTheDocument()
  })
})

describe('Statuses — delete', () => {
  it('states how many items move and where, then reports what the server moved', async () => {
    const user = userEvent.setup()
    mocked.remove.mockResolvedValue({
      reassigned_count: 12,
      reassigned_to: 'draft',
    })
    renderPage()
    await screen.findByText('In review')

    await user.click(screen.getByTestId('delete-status-button'))

    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent(
      'This will permanently delete In review. 12 prompts will move to Draft.'
    )

    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))

    await waitFor(() => {
      expect(mocked.remove).toHaveBeenCalledWith('team-1', 'status-1')
    })
    expect(mockToastSuccess).toHaveBeenCalledWith(
      'Status deleted. 12 prompts moved to Draft'
    )
    await waitFor(() => {
      expect(mocked.list).toHaveBeenCalledTimes(3)
    })
  })

  it('names Active as the destination outside prompts and uses singular for 1 item', async () => {
    const user = userEvent.setup()
    renderPage()
    await screen.findByText('In review')
    await user.click(screen.getByRole('tab', { name: 'Artifacts' }))
    await screen.findByText('Approved')

    await user.click(screen.getByTestId('delete-status-button'))
    expect(await screen.findByRole('alertdialog')).toHaveTextContent(
      '1 artifact will move to Active.'
    )
  })

  it('says nothing will move when unused and handles failures cleanly', async () => {
    const user = userEvent.setup()
    mocked.list.mockResolvedValue([
      system('prompt', 'draft', 'Draft'),
      custom({ usage_count: 0 }),
    ])
    const failure = apiError(404, 'No custom status with this id')
    mocked.remove.mockRejectedValueOnce(failure)
    renderPage()
    await screen.findByText('In review')

    await user.click(screen.getByTestId('delete-status-button'))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('No prompts use it, so nothing will move.')

    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    await waitFor(() => {
      expect(mockHandleError).toHaveBeenCalledWith(
        failure,
        'Failed to delete status'
      )
    })
  })
})
