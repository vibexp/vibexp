import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'
import type { Mock } from 'vitest'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import type { PendingTeamInvitation, Team } from '@/services/teamService'

vi.mock('@/services/teamService', () => ({
  teamService: {
    getTeams: vi.fn(),
    getPendingInvitations: vi.fn(),
    rejectInvitation: vi.fn(),
  },
}))

// The accept flow (accept → refresh teams → switch → navigate → toast) lives
// in useAcceptAndEnterTeam and is not this page's logic — stub the hook and
// assert only the page's reaction to its typed result.
const mockAcceptAndEnterTeam = vi.hoisted(() => vi.fn())
vi.mock('@/hooks/useAcceptAndEnterTeam', () => ({
  useAcceptAndEnterTeam: () => mockAcceptAndEnterTeam,
}))

const mockHandleError = vi.hoisted(() => vi.fn())
vi.mock('@/hooks/useErrorHandler', () => ({
  useErrorHandler: () => ({ handleError: mockHandleError }),
}))

vi.mock('@/lib/toast', () => ({
  toast: {
    info: vi.fn(),
    success: vi.fn(),
    error: vi.fn(),
  },
}))

vi.mock('@/components/invitations/invitationEvents', () => ({
  emitInvitationsChanged: vi.fn(),
}))

// The create dialog has its own service wiring (create + refresh); probe it so
// this suite only asserts the open/close/success plumbing from the page.
vi.mock('@/pages/organization/CreateOrganizationTeamDialog', () => ({
  CreateOrganizationTeamDialog: ({
    open,
    organizationId,
    onClose,
    onCreated,
  }: {
    open: boolean
    organizationId: string
    onClose: () => void
    onCreated: () => void
  }) =>
    open ? (
      <div data-testid="create-team-modal" data-org={organizationId}>
        <button type="button" onClick={onClose}>
          probe-modal-close
        </button>
        <button type="button" onClick={onCreated}>
          probe-modal-success
        </button>
      </div>
    ) : null,
}))

// The user's organization, whose `permissions` (never `role`) gate creating.
const auth = vi.hoisted(() => ({
  organizations: [] as CurrentUserOrganization[],
}))
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: 'me', organizations: auth.organizations } }),
}))

function org(
  role: CurrentUserOrganization['role'],
  permissions: CurrentUserOrganization['permissions']
): CurrentUserOrganization {
  return {
    id: 'org-1',
    name: 'Acme',
    slug: 'acme',
    status: 'active',
    role,
    permissions,
    default_team_id: null,
  }
}

/** An org admin: creates teams and manages all of them. */
const ADMIN_ORG = org('member', ['org.team.create', 'org.team.manage'])

import { emitInvitationsChanged } from '@/components/invitations/invitationEvents'
import { toast } from '@/lib/toast'
import { teamService } from '@/services/teamService'

import { Teams } from '../Teams'

function buildTeam(overrides: Partial<Team> = {}): Team {
  return {
    id: 'team-1',
    organization_id: 'org-1',
    owner_id: 'user-1',
    name: 'Engineering',
    slug: 'engineering',
    description: 'Core engineering group',
    is_personal: false,
    role: 'owner',
    access: 'member',
    permissions: [],
    member_count: 5,
    created_at: '2026-01-15T10:30:00Z',
    updated_at: '2026-01-20T14:45:00Z',
    ...overrides,
  }
}

function buildInvitation(
  overrides: Partial<PendingTeamInvitation> = {}
): PendingTeamInvitation {
  return {
    id: 'inv-1',
    token: 'token-abc',
    team_id: 'team-9',
    team_name: 'Acme Corp',
    status: 'pending',
    invited_by: { name: 'Alice', email: 'alice@example.com' },
    created_at: '2026-02-01T00:00:00Z',
    expires_at: '2026-03-01T00:00:00Z',
    ...overrides,
  }
}

function renderTeams() {
  return render(
    <MemoryRouter initialEntries={['/teams']}>
      <Routes>
        <Route path="/teams" element={<Teams />} />
        <Route
          path="/teams/:id"
          element={<div data-testid="team-details-probe">Team details</div>}
        />
      </Routes>
    </MemoryRouter>
  )
}

describe('Teams page', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    // Deliberately a `member` role holding the permissions: the gate must
    // follow the permissions array, not the role.
    auth.organizations = [ADMIN_ORG]
    ;(teamService.getTeams as Mock).mockResolvedValue([])
    ;(teamService.getPendingInvitations as Mock).mockResolvedValue([])
  })

  describe('data states', () => {
    it('shows loading skeletons while the fetches are in flight', () => {
      ;(teamService.getTeams as Mock).mockImplementation(
        () => new Promise(() => undefined)
      )
      ;(teamService.getPendingInvitations as Mock).mockImplementation(
        () => new Promise(() => undefined)
      )

      const { container } = renderTeams()

      expect(
        container.querySelectorAll('.animate-pulse').length
      ).toBeGreaterThan(0)
      expect(screen.queryByText('Your Teams')).not.toBeInTheDocument()
    })

    it('renders the team list with role badges — role is display-only, no action gating on this page', async () => {
      ;(teamService.getTeams as Mock).mockResolvedValue([
        buildTeam(),
        buildTeam({
          id: 'team-2',
          name: 'Design',
          description: '',
          role: 'admin',
          member_count: 3,
        }),
        buildTeam({
          id: 'team-3',
          name: 'Docs',
          description: '',
          role: 'member',
          member_count: 2,
        }),
      ])

      renderTeams()

      await screen.findByText('Engineering')
      expect(screen.getByText('Core engineering group')).toBeInTheDocument()
      const engineeringRow = screen
        .getByText('Engineering')
        .closest('tr') as HTMLElement
      expect(within(engineeringRow).getByText('Owner')).toBeInTheDocument()
      expect(within(engineeringRow).getByText('5')).toBeInTheDocument()
      const designRow = screen.getByText('Design').closest('tr') as HTMLElement
      expect(within(designRow).getByText('Admin')).toBeInTheDocument()
      const docsRow = screen.getByText('Docs').closest('tr') as HTMLElement
      expect(within(docsRow).getByText('Member')).toBeInTheDocument()
      // Create team follows the organization's `org.team.create`; per-team
      // management gating lives on the details page.
      expect(screen.getByTestId('create-team-button')).toBeInTheDocument()
    })

    it('falls back to the member role badge and shows the member count for personal teams', async () => {
      ;(teamService.getTeams as Mock).mockResolvedValue([
        buildTeam({
          name: 'Personal',
          description: '',
          is_personal: true,
          role: undefined,
          member_count: 1,
        }),
      ])

      renderTeams()

      const row = (await screen.findByText('Personal')).closest(
        'tr'
      ) as HTMLElement
      expect(within(row).getByText('Member')).toBeInTheDocument()
      // The count comes from the payload like any other team's; a dash here
      // read as missing data.
      expect(within(row).getByText('1')).toBeInTheDocument()
      expect(within(row).queryByText('-')).not.toBeInTheDocument()
    })

    it('renders a Shared badge for teams shared with the user (#1714)', async () => {
      ;(teamService.getTeams as Mock).mockResolvedValue([
        buildTeam({
          id: 'team-shared',
          name: 'Org Brain',
          description: 'Shared knowledge',
          role: '',
          access: 'shared',
          permissions: [],
          member_count: 8,
        }),
      ])

      renderTeams()

      const row = (await screen.findByText('Org Brain')).closest(
        'tr'
      ) as HTMLElement
      expect(within(row).getByText('Shared')).toBeInTheDocument()
      expect(within(row).queryByText('Member')).not.toBeInTheDocument()
      expect(within(row).getByText('8')).toBeInTheDocument()
    })

    it('shows the error alert and empties the lists when loading fails', async () => {
      ;(teamService.getTeams as Mock).mockRejectedValue(
        new Error('teams service down')
      )

      renderTeams()

      await screen.findByText('Error')
      expect(screen.getByText('teams service down')).toBeInTheDocument()
      expect(mockHandleError).toHaveBeenCalledWith(
        expect.any(Error),
        'Failed to load teams'
      )
      expect(screen.getByText('No teams yet')).toBeInTheDocument()
    })

    it('shows the empty state with a create action when there are no teams', async () => {
      renderTeams()

      await screen.findByText('No teams yet')
      expect(
        screen.getByText(
          'Create your first team or wait for an invitation to join an existing team.'
        )
      ).toBeInTheDocument()
      expect(screen.queryByText('Pending Invitations')).not.toBeInTheDocument()
    })
  })

  describe('navigation', () => {
    it('navigates to the team details when a team name is clicked', async () => {
      ;(teamService.getTeams as Mock).mockResolvedValue([buildTeam()])

      renderTeams()
      const user = userEvent.setup()

      await user.click(await screen.findByText('Engineering'))

      expect(screen.getByTestId('team-details-probe')).toBeInTheDocument()
    })

    it('exposes a stable test hook on every team row', async () => {
      // The e2e suite opens a team through `[data-testid="team-row-link"]`.
      // Before #559 it selected `a[href*="/teams/"]`, which matches nothing
      // here — the name cell is a <button>, not a link — so three journey
      // tests silently asserted nothing for as long as they existed. This
      // guards the replacement hook: dropping it in a refactor must fail a
      // fast unit test rather than quietly re-hollow the e2e suite, which
      // only runs on demand (ci-e2e.yml is workflow_dispatch-only).
      ;(teamService.getTeams as Mock).mockResolvedValue([
        buildTeam(),
        buildTeam({ id: 'team-2', name: 'Design', slug: 'design' }),
      ])

      renderTeams()

      expect(await screen.findByText('Design')).toBeInTheDocument()
      expect(screen.getAllByTestId('team-row-link')).toHaveLength(2)
      expect(screen.getAllByTestId('team-row')).toHaveLength(2)
    })
  })

  describe('create team modal', () => {
    it('opens from the header button and refetches on success', async () => {
      renderTeams()
      const user = userEvent.setup()

      await screen.findByText('No teams yet')
      expect(screen.queryByTestId('create-team-modal')).not.toBeInTheDocument()

      await user.click(screen.getByTestId('create-team-button'))
      expect(screen.getByTestId('create-team-modal')).toBeInTheDocument()

      const fetchesBefore = (teamService.getTeams as Mock).mock.calls.length
      await user.click(
        screen.getByRole('button', { name: 'probe-modal-success' })
      )

      await waitFor(() => {
        expect(
          (teamService.getTeams as Mock).mock.calls.length
        ).toBeGreaterThan(fetchesBefore)
      })
    })

    it('also opens from the empty-state action', async () => {
      renderTeams()
      const user = userEvent.setup()

      await screen.findByText('No teams yet')
      // Header button + empty-state button.
      const createButtons = screen.getAllByRole('button', {
        name: /Create team/,
      })
      expect(createButtons).toHaveLength(2)
      await user.click(createButtons[1])

      expect(screen.getByTestId('create-team-modal')).toHaveAttribute(
        'data-org',
        'org-1'
      )
    })

    it('links an org admin to all of the organization’s teams from the empty state', async () => {
      renderTeams()

      await screen.findByText('No teams yet')
      expect(
        screen.getByRole('link', { name: 'All organization teams' })
      ).toHaveAttribute('href', '/organization/teams')
    })
  })

  describe('without org.team.create', () => {
    it('shows a plain member no Create team, even with an admin role', async () => {
      auth.organizations = [org('admin', [])]
      renderTeams()

      await screen.findByText('No teams yet')
      expect(screen.queryByTestId('create-team-button')).not.toBeInTheDocument()
      expect(
        screen.queryByRole('button', { name: /Create team/ })
      ).not.toBeInTheDocument()
      expect(
        screen.queryByRole('link', { name: 'All organization teams' })
      ).not.toBeInTheDocument()
      expect(
        screen.getByText('Ask an organization admin to add you to a team.')
      ).toBeInTheDocument()
    })

    it('offers nothing to a user with no organization', async () => {
      auth.organizations = []
      renderTeams()

      await screen.findByText('No teams yet')
      expect(screen.queryByTestId('create-team-button')).not.toBeInTheDocument()
    })

    it('links a manager without create to the organization’s teams only', async () => {
      auth.organizations = [org('owner', ['org.team.manage'])]
      renderTeams()

      await screen.findByText('No teams yet')
      expect(screen.queryByTestId('create-team-button')).not.toBeInTheDocument()
      expect(
        screen.getByRole('link', { name: 'All organization teams' })
      ).toBeInTheDocument()
    })
  })

  describe('pending invitations', () => {
    it('lists pending invitations with a count badge and inviter details', async () => {
      ;(teamService.getPendingInvitations as Mock).mockResolvedValue([
        buildInvitation(),
        buildInvitation({
          id: 'inv-2',
          token: 'token-def',
          team_name: 'Beta',
          invited_by: undefined,
        }),
      ])

      renderTeams()

      await screen.findByText('Pending Invitations')
      expect(screen.getByText('Acme Corp')).toBeInTheDocument()
      expect(screen.getByText('Beta')).toBeInTheDocument()
      expect(
        screen.getByText('Invited by Alice (alice@example.com)')
      ).toBeInTheDocument()
      const heading = screen
        .getByText('Pending Invitations')
        .closest('div') as HTMLElement
      expect(within(heading).getByText('2')).toBeInTheDocument()
    })

    it('accept success removes the card and notifies other surfaces', async () => {
      ;(teamService.getPendingInvitations as Mock).mockResolvedValue([
        buildInvitation(),
      ])
      mockAcceptAndEnterTeam.mockResolvedValue({
        ok: true,
        team: null,
        teamId: 'team-9',
        teamName: 'Acme Corp',
      })

      renderTeams()
      const user = userEvent.setup()

      await screen.findByText('Acme Corp')
      await user.click(screen.getByRole('button', { name: /Accept/ }))

      await waitFor(() => {
        expect(screen.queryByText('Acme Corp')).not.toBeInTheDocument()
      })
      expect(mockAcceptAndEnterTeam).toHaveBeenCalledWith('token-abc')
      expect(emitInvitationsChanged).toHaveBeenCalled()
      expect(screen.queryByText('Pending Invitations')).not.toBeInTheDocument()
    })

    it('accept failure keeps the invitation card (the hook already toasts)', async () => {
      ;(teamService.getPendingInvitations as Mock).mockResolvedValue([
        buildInvitation(),
      ])
      mockAcceptAndEnterTeam.mockResolvedValue({
        ok: false,
        error: new Error('expired'),
      })

      renderTeams()
      const user = userEvent.setup()

      await screen.findByText('Acme Corp')
      await user.click(screen.getByRole('button', { name: /Accept/ }))

      await waitFor(() => {
        expect(mockAcceptAndEnterTeam).toHaveBeenCalledWith('token-abc')
      })
      expect(screen.getByText('Acme Corp')).toBeInTheDocument()
      expect(emitInvitationsChanged).not.toHaveBeenCalled()
    })

    it('decline rejects via the service, toasts, removes the card and notifies', async () => {
      ;(teamService.getPendingInvitations as Mock).mockResolvedValue([
        buildInvitation(),
      ])
      ;(teamService.rejectInvitation as Mock).mockResolvedValue(undefined)

      renderTeams()
      const user = userEvent.setup()

      await screen.findByText('Acme Corp')
      await user.click(screen.getByRole('button', { name: /Decline/ }))

      await waitFor(() => {
        expect(teamService.rejectInvitation).toHaveBeenCalledWith('token-abc')
      })
      expect(toast.info).toHaveBeenCalledWith(
        'Invitation to Acme Corp has been declined.'
      )
      await waitFor(() => {
        expect(screen.queryByText('Acme Corp')).not.toBeInTheDocument()
      })
      expect(emitInvitationsChanged).toHaveBeenCalled()
    })

    it('decline failure reports the error and keeps the card', async () => {
      ;(teamService.getPendingInvitations as Mock).mockResolvedValue([
        buildInvitation(),
      ])
      ;(teamService.rejectInvitation as Mock).mockRejectedValue(
        new Error('cannot reject')
      )

      renderTeams()
      const user = userEvent.setup()

      await screen.findByText('Acme Corp')
      await user.click(screen.getByRole('button', { name: /Decline/ }))

      await waitFor(() => {
        expect(mockHandleError).toHaveBeenCalledWith(
          expect.any(Error),
          'Failed to reject invitation'
        )
      })
      expect(screen.getByText('Acme Corp')).toBeInTheDocument()
      expect(emitInvitationsChanged).not.toHaveBeenCalled()
    })
  })
})
