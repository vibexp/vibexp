import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import type { Mocked } from 'vitest'

import type { Team } from '@/services/teamService'
import type { Type } from '@/services/typeService'

const urlTeam = {
  id: 'team-1',
  name: 'Test Team',
  permissions: ['resource.create'],
} as unknown as Team

const mockUseAuth = vi.hoisted(() => vi.fn())
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => mockUseAuth(),
}))

vi.mock('@/services/typeService', () => ({
  typeService: {
    getTypes: vi.fn(),
    createType: vi.fn(),
    deleteType: vi.fn(),
    copyTypesFromTeam: vi.fn(),
  },
}))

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

import { typeService } from '@/services/typeService'

import { Customization } from '../Customization'

const systemType: Type = {
  id: 'type-sys',
  resource_type: 'artifacts',
  slug: 'general',
  name: 'General',
  is_system: true,
  source: 'system',
  created_at: '2026-06-15T09:00:00Z',
}

const customType: Type = {
  id: 'type-custom',
  team_id: 'team-1',
  resource_type: 'artifacts',
  slug: 'bug-report',
  name: 'Bug report',
  is_system: false,
  source: 'team',
  created_at: '2026-06-15T10:00:00Z',
}

const mockedService = typeService as Mocked<typeof typeService>

const renderPage = (team: Team = urlTeam) =>
  render(
    <MemoryRouter>
      <Customization team={team} />
    </MemoryRouter>
  )

beforeEach(() => {
  vi.clearAllMocks()
  mockUseAuth.mockReturnValue({ user: { id: 'user-1', organizations: [] } })
  mockedService.getTypes.mockResolvedValue([systemType, customType])
})

it('lists system and legacy team types with no create or copy-from-team controls (#2003)', async () => {
  renderPage()

  expect(await screen.findByText('General')).toBeInTheDocument()
  expect(screen.getByText('Bug report')).toBeInTheDocument()
  expect(mockedService.getTypes).toHaveBeenCalledWith('team-1', 'artifacts')

  // Create and Copy from another team are removed on team pages.
  expect(screen.queryByTestId('create-type-button')).not.toBeInTheDocument()
  expect(screen.queryByTestId('copy-types-button')).not.toBeInTheDocument()
  expect(screen.getByTestId('team-legacy-warning')).toBeInTheDocument()
  expect(screen.getByText('Legacy (team)')).toBeInTheDocument()

  // Exactly one delete button — the legacy team type (system default is read-only).
  const deleteButtons = screen.getAllByTestId('delete-type-button')
  expect(deleteButtons).toHaveLength(1)
  expect(deleteButtons[0]).toHaveAttribute('aria-label', 'Delete Bug report')
})

it('shows the managed-by-organization notice (not the warning) when the team has no own types', async () => {
  mockUseAuth.mockReturnValue({
    user: {
      id: 'user-1',
      organizations: [
        { id: 'org-1', name: 'Acme', permissions: ['org.settings.update'] },
      ],
    },
  })
  mockedService.getTypes.mockResolvedValue([
    systemType,
    { ...customType, id: 'type-org', name: 'Runbook', source: 'organization' },
  ])
  renderPage()

  const row = (await screen.findByText('Runbook')).closest('tr')
  assert(row)
  expect(within(row).getByText('From organization')).toBeInTheDocument()
  expect(within(row).queryByRole('button')).toBeNull()
  expect(screen.queryByTestId('team-legacy-warning')).not.toBeInTheDocument()
  expect(screen.getByTestId('team-managed-by-org-notice')).toBeInTheDocument()
  expect(
    screen.getByRole('link', { name: /Manage in organization artifact types/i })
  ).toHaveAttribute('href', '/organization/settings/artifact-types')
})

it('tells non-org-admins to ask an organization owner or admin', async () => {
  renderPage()

  await screen.findByText('Bug report')
  expect(
    screen.queryByRole('link', { name: /Manage in/i })
  ).not.toBeInTheDocument()
  expect(
    screen.getByText(/Ask an organization owner or admin/i)
  ).toBeInTheDocument()
})

it('deletes a legacy team type and reloads, surfacing the reassignment in the confirm copy', async () => {
  mockedService.deleteType.mockResolvedValue()
  const user = userEvent.setup()
  renderPage()

  await screen.findByText('Bug report')
  await user.click(screen.getByTestId('delete-type-button'))

  const dialog = await screen.findByRole('alertdialog')
  expect(within(dialog).getByText(/moved to/i)).toBeInTheDocument()

  await user.click(within(dialog).getByRole('button', { name: 'Delete' }))

  await waitFor(() => {
    expect(mockedService.deleteType).toHaveBeenCalledWith(
      'team-1',
      'type-custom'
    )
  })
  expect(mockToastSuccess).toHaveBeenCalled()
  expect(mockedService.getTypes).toHaveBeenCalledTimes(2)
})

describe('cold deep-link (#584)', () => {
  it('fetches artifact types for the URL team, never the ambient one', async () => {
    const urlTeamB = { id: 'team-b', name: 'Team B' } as unknown as Team
    renderPage(urlTeamB)

    await waitFor(() => {
      expect(mockedService.getTypes).toHaveBeenCalledWith('team-b', 'artifacts')
    })
    expect(mockedService.getTypes).not.toHaveBeenCalledWith(
      'team-a',
      'artifacts'
    )
  })
})
