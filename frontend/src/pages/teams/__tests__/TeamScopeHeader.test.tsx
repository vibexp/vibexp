import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import type { Mocked } from 'vitest'

import type { Team } from '@/services/teamService'

vi.mock('@/services/teamService', () => ({
  teamService: {
    getTeamMembers: vi.fn(),
  },
}))

vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => ({ currentTeam: null }),
}))

vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: 'user-1' } }),
}))

// The modals have their own suites; stub them to a marker so this file asserts
// what the header decides to open, not what each dialog renders.
vi.mock('../EditTeamModal', () => ({
  EditTeamModal: () => <div data-testid="edit-team-modal" />,
}))
vi.mock('../DeleteTeamModal', () => ({
  DeleteTeamModal: () => <div data-testid="delete-team-modal" />,
}))
vi.mock('../AddTeamMembersModal', () => ({
  AddTeamMembersModal: ({
    isOpen,
    existingMemberIds,
    onAdded,
  }: {
    isOpen: boolean
    existingMemberIds: ReadonlySet<string>
    onAdded: (count: number) => void
  }) =>
    isOpen ? (
      <div data-testid="add-members-modal">
        <span data-testid="existing-ids">
          {[...existingMemberIds].join(',')}
        </span>
        <button
          type="button"
          onClick={() => {
            onAdded(2)
          }}
        >
          simulate added
        </button>
      </div>
    ) : null,
}))
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock('../TransferOwnershipModal', () => ({
  TransferOwnershipModal: ({ isOpen }: { isOpen: boolean }) =>
    isOpen ? <div data-testid="transfer-ownership-modal" /> : null,
}))

import { toast } from '@/lib/toast'
import { teamService } from '@/services/teamService'

import { TeamScopeHeader } from '../TeamScopeHeader'

const mocked = teamService as Mocked<typeof teamService>

const ownerPermissions: Team['permissions'] = [
  'team.update',
  'team.delete',
  'team.transfer',
  'member.add',
  'resource.create',
]

const makeTeam = (overrides: Partial<Team> = {}): Team => ({
  id: 'team-1',
  organization_id: 'org-1',
  owner_id: 'user-1',
  name: 'Engineering',
  slug: 'engineering',
  description: '',
  is_personal: false,
  role: 'owner',
  access: 'member',
  permissions: ownerPermissions,
  member_count: 2,
  created_at: '2026-07-26T16:48:00Z',
  updated_at: '2026-07-26T16:48:00Z',
  ...overrides,
})

function renderHeader(team: Team = makeTeam(), onTeamChanged = vi.fn()) {
  render(
    <MemoryRouter>
      <TeamScopeHeader team={team} onTeamChanged={onTeamChanged} />
    </MemoryRouter>
  )
  return { onTeamChanged }
}

beforeEach(() => {
  vi.clearAllMocks()
  mocked.getTeamMembers.mockResolvedValue([])
})

describe('TeamScopeHeader — identity (#666)', () => {
  it('renders the team name as the page title, with the role and meta line', () => {
    renderHeader()

    expect(
      screen.getByRole('heading', { level: 1, name: 'Engineering' })
    ).toBeInTheDocument()
    expect(screen.getByText('Owner')).toBeInTheDocument()
    expect(
      screen.getByText(/2 members · created Jul 26, 2026/)
    ).toBeInTheDocument()
  })

  it('links back to the team list', () => {
    renderHeader()

    expect(screen.getByRole('link', { name: /all teams/i })).toHaveAttribute(
      'href',
      '/teams'
    )
  })

  it('omits the member clause when the count is unknown', () => {
    // `member_count` is only populated on list responses, so a team resolved by
    // the layout's deep-link fallback has none — "0 members" would be a lie.
    renderHeader(makeTeam({ member_count: undefined }))

    expect(screen.getByText('created Jul 26, 2026')).toBeInTheDocument()
    expect(screen.queryByText(/\d+ members?/)).not.toBeInTheDocument()
  })

  it('shows no "Managing" badge for a member of the team', () => {
    renderHeader()

    expect(screen.queryByTestId('team-managing-badge')).not.toBeInTheDocument()
  })

  it('shows a "Managing" badge for a team the user only manages (#1817)', () => {
    renderHeader(
      makeTeam({
        role: 'manager',
        access: 'manager',
        permissions: ['team.update', 'team.delete', 'member.add'],
      })
    )

    expect(screen.getByTestId('team-managing-badge')).toHaveTextContent(
      'Managing'
    )
    // It replaces the role badge: no "Manager" beside "Managing".
    expect(screen.queryByText('Manager')).not.toBeInTheDocument()
    // The management controls follow `permissions` as before.
    expect(
      screen.getByRole('button', { name: /edit team/i })
    ).toBeInTheDocument()
    expect(screen.getByTestId('add-members-button')).toBeInTheDocument()
  })

  it('shows a "Read-only · Shared team" badge and no write actions for a share reader (#1714)', () => {
    renderHeader(
      makeTeam({
        role: '',
        access: 'shared',
        permissions: [],
      })
    )

    expect(screen.getByTestId('team-shared-readonly-badge')).toHaveTextContent(
      'Read-only · Shared team'
    )
    expect(
      screen.queryByRole('button', { name: /edit team/i })
    ).not.toBeInTheDocument()
    expect(screen.queryByTestId('add-members-button')).not.toBeInTheDocument()
    expect(screen.queryByTestId('team-actions-menu')).not.toBeInTheDocument()
  })

  it('renders no role badge when the server omits the role', () => {
    renderHeader(makeTeam({ role: undefined }))

    expect(screen.queryByText('Owner')).not.toBeInTheDocument()
  })
})

describe('TeamScopeHeader — action gating (#666)', () => {
  it('offers every action to an owner', async () => {
    const user = userEvent.setup()
    renderHeader()

    expect(
      screen.getByRole('button', { name: 'Edit team' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /add members/i })
    ).toBeInTheDocument()

    await user.click(screen.getByTestId('team-actions-menu'))
    expect(await screen.findByTestId('transfer-ownership-button')).toBeVisible()
    expect(screen.getByTestId('delete-team-button')).toBeVisible()
  })

  it('shows only what the permissions allow', () => {
    renderHeader(makeTeam({ role: 'member', permissions: [] }))

    expect(
      screen.queryByRole('button', { name: 'Edit team' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /add members/i })
    ).not.toBeInTheDocument()
    // With neither delete nor transfer there is nothing to overflow into.
    expect(screen.queryByTestId('team-actions-menu')).not.toBeInTheDocument()
  })

  it('hides add members, transfer and delete in a personal workspace', () => {
    // A private workspace has nobody to add or hand it to, and cannot be
    // deleted — regardless of the (owner) permissions it reports.
    renderHeader(makeTeam({ is_personal: true }))

    expect(
      screen.getByRole('button', { name: 'Edit team' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /add members/i })
    ).not.toBeInTheDocument()
    expect(screen.queryByTestId('team-actions-menu')).not.toBeInTheDocument()
  })
})

describe('TeamScopeHeader — actions (#666)', () => {
  it('gates Add members on member.add, not role (#1816)', () => {
    // An admin-role team whose permissions lack member.add: role is never
    // what decides.
    renderHeader(makeTeam({ role: 'admin', permissions: ['member.remove'] }))
    expect(
      screen.queryByRole('button', { name: /add members/i })
    ).not.toBeInTheDocument()
  })

  it('shows Add members to a plain member the server granted member.add', () => {
    renderHeader(makeTeam({ role: 'member', permissions: ['member.add'] }))
    expect(
      screen.getByRole('button', { name: /add members/i })
    ).toBeInTheDocument()
  })

  it('opens the add-members dialog with the current roster marked', async () => {
    const user = userEvent.setup()
    mocked.getTeamMembers.mockResolvedValue([
      { user_id: 'user-1' },
      { user_id: 'user-2' },
    ] as Awaited<ReturnType<typeof teamService.getTeamMembers>>)
    renderHeader()

    expect(screen.queryByTestId('add-members-modal')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /add members/i }))

    expect(await screen.findByTestId('add-members-modal')).toBeInTheDocument()
    expect(mocked.getTeamMembers).toHaveBeenCalledWith('team-1')
    expect(screen.getByTestId('existing-ids')).toHaveTextContent(
      'user-1,user-2'
    )
  })

  it('toasts, closes and refreshes the team once members are added', async () => {
    const user = userEvent.setup()
    const { onTeamChanged } = renderHeader()

    await user.click(screen.getByRole('button', { name: /add members/i }))
    await user.click(
      await screen.findByRole('button', { name: 'simulate added' })
    )

    expect(toast.success).toHaveBeenCalledWith('Added 2 members')
    expect(onTeamChanged).toHaveBeenCalledTimes(1)
    expect(screen.queryByTestId('add-members-modal')).not.toBeInTheDocument()
  })

  it('disables Add members while the roster loads', async () => {
    const user = userEvent.setup()
    let resolve: (members: never[]) => void = () => undefined
    mocked.getTeamMembers.mockReturnValue(
      new Promise(r => {
        resolve = r
      })
    )
    renderHeader()

    const button = screen.getByRole('button', { name: /add members/i })
    await user.click(button)
    expect(button).toBeDisabled()

    resolve([])
    expect(await screen.findByTestId('add-members-modal')).toBeInTheDocument()
    expect(button).toBeEnabled()
  })

  it('does not open the dialog when the roster cannot be loaded', async () => {
    const user = userEvent.setup()
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
    mocked.getTeamMembers.mockRejectedValue(new Error('boom'))
    renderHeader()

    await user.click(screen.getByRole('button', { name: /add members/i }))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith('Failed to load team members')
    })
    expect(screen.queryByTestId('add-members-modal')).not.toBeInTheDocument()
  })

  it('loads the roster only when ownership transfer is opened', async () => {
    const user = userEvent.setup()
    renderHeader()

    // Rendering the header on every team route must not cost a roster request.
    expect(mocked.getTeamMembers).not.toHaveBeenCalled()

    await user.click(screen.getByTestId('team-actions-menu'))
    await user.click(await screen.findByTestId('transfer-ownership-button'))

    await waitFor(() => {
      expect(mocked.getTeamMembers).toHaveBeenCalledWith('team-1')
    })
    expect(
      await screen.findByTestId('transfer-ownership-modal')
    ).toBeInTheDocument()
  })
})
