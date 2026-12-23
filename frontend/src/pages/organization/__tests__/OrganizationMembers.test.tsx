import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { organizationInvitationService } from '@/services/organizationInvitationService'

import { OrganizationMembers } from '../OrganizationMembers'
import { organizationMembersService } from '../organizationMembersService'
import {
  invitation,
  invitationList,
  ME,
  member,
  memberList,
  ORG_ID,
  organization,
  team,
} from './fixtures'

vi.mock(
  '@/components/ui/select',
  async () => (await import('./selectMock')).selectMock
)

vi.mock('../organizationMembersService', async importActual => ({
  ...(await importActual<typeof import('../organizationMembersService')>()),
  organizationMembersService: {
    listMembers: vi.fn(),
    updateRole: vi.fn(),
    removeMember: vi.fn(),
    restoreMember: vi.fn(),
    transferWorkspace: vi.fn(),
    listOwnedTeams: vi.fn(),
    listTeams: vi.fn(),
  },
}))
vi.mock('@/services/organizationInvitationService', () => ({
  organizationInvitationService: {
    list: vi.fn(),
    create: vi.fn(),
    resend: vi.fn(),
    revoke: vi.fn(),
  },
}))

const handleError = vi.hoisted(() => vi.fn())
vi.mock('@/hooks/useErrorHandler', () => ({
  useErrorHandler: () => ({ handleError }),
}))
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))
const refreshUser = vi.hoisted(() => vi.fn(() => Promise.resolve()))
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: ME, organizations: [] }, refreshUser }),
}))

const service = vi.mocked(organizationMembersService)
const invitations = vi.mocked(organizationInvitationService)

const ADA = member()
const GRACE = member({
  user_id: 'user-grace',
  name: 'Grace',
  email: 'grace@example.com',
  role: 'admin',
})
const SELF = member({ user_id: ME, name: 'Me', email: 'me@example.com' })

const ADMIN_PERMISSIONS: CurrentUserOrganization['permissions'] = [
  'org.member.role.update',
  'org.member.remove',
  'org.team.manage',
]

function LocationProbe() {
  const location = useLocation()
  return <div data-testid="location">{location.search}</div>
}

function renderPage(
  org: CurrentUserOrganization,
  initial = '/organization/members'
) {
  return render(
    <MemoryRouter initialEntries={[initial]}>
      <Routes>
        <Route
          path="/organization/members"
          element={
            <>
              <OrganizationMembers organization={org} />
              <LocationProbe />
            </>
          }
        />
      </Routes>
    </MemoryRouter>
  )
}

function rowOf(name: string) {
  const row = screen.getByText(name).closest('tr')
  if (!row) throw new Error(`no row for ${name}`)
  return row
}

beforeEach(() => {
  vi.clearAllMocks()
  service.listMembers.mockImplementation((_org, { status }) =>
    Promise.resolve(
      status === 'removed'
        ? memberList([
            member({
              user_id: 'user-old',
              name: 'Old',
              removed_at: '2026-12-01T10:00:00Z',
              purge_after: '2026-12-31T10:00:00Z',
            }),
          ])
        : memberList([ADA, GRACE, SELF])
    )
  )
  service.listOwnedTeams.mockResolvedValue([])
  service.listTeams.mockResolvedValue([])
  invitations.list.mockResolvedValue(invitationList([]))
})

describe('OrganizationMembers — a member without org.member.* permissions', () => {
  it('shows the directory with no admin controls and no Removed tab', async () => {
    // `role: 'admin'` with an empty array: the role must grant nothing.
    renderPage(organization({ role: 'admin', permissions: [] }))

    expect(await screen.findByText('Ada')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Acme' })).toBeInTheDocument()
    expect(within(rowOf('Grace')).getByText('Admin')).toBeInTheDocument()
    expect(within(rowOf('Ada')).getByText('2')).toBeInTheDocument()
    expect(screen.queryByRole('combobox')).toBeNull()
    expect(screen.queryByTestId('org-member-remove')).toBeNull()
    expect(screen.queryByRole('tab', { name: 'Removed' })).toBeNull()
    expect(service.listMembers).toHaveBeenCalledWith(ORG_ID, {
      status: 'active',
      page: 1,
      limit: 20,
      search: '',
    })
  })

  it('ignores ?tab=removed without the permission', async () => {
    renderPage(organization(), '/organization/members?tab=removed')
    expect(await screen.findByText('Ada')).toBeInTheDocument()
    expect(service.listMembers).not.toHaveBeenCalledWith(
      ORG_ID,
      expect.objectContaining({ status: 'removed' })
    )
  })

  it('searches on the server after a pause, and pages', async () => {
    service.listMembers.mockResolvedValue(
      memberList([ADA], { total_count: 41, total_pages: 3 })
    )
    const user = userEvent.setup()
    renderPage(organization())
    await screen.findByText('Ada')

    await user.type(screen.getByLabelText('Search members'), 'ad')
    await waitFor(() => {
      expect(service.listMembers).toHaveBeenLastCalledWith(
        ORG_ID,
        expect.objectContaining({ search: 'ad', page: 1 })
      )
    })
    expect(screen.getByTestId('location')).toHaveTextContent('search=ad')

    await user.click(screen.getByRole('button', { name: 'Next' }))
    await waitFor(() => {
      expect(service.listMembers).toHaveBeenLastCalledWith(
        ORG_ID,
        expect.objectContaining({ search: 'ad', page: 2 })
      )
    })
  })
})

describe('OrganizationMembers — permissions, not role', () => {
  it('shows Remove to a member granted org.member.remove', async () => {
    renderPage(
      organization({ role: 'member', permissions: ['org.member.remove'] })
    )
    await screen.findByText('Ada')
    expect(
      within(rowOf('Ada')).getByRole('button', { name: 'Remove Ada' })
    ).toBeInTheDocument()
    // No role select without org.member.role.update.
    expect(screen.queryByRole('combobox')).toBeNull()
    expect(screen.getByRole('tab', { name: 'Removed' })).toBeInTheDocument()
  })

  it('offers no Remove on the caller’s own row', async () => {
    renderPage(organization({ permissions: ADMIN_PERMISSIONS }))
    await screen.findByText('Me')
    expect(within(rowOf('Me')).queryByTestId('org-member-remove')).toBeNull()
  })
})

describe('OrganizationMembers — changing a role', () => {
  it('shows the server’s answer on success', async () => {
    service.updateRole.mockResolvedValue({
      ...ADA,
      role: 'admin',
      team_count: 5,
    })
    const user = userEvent.setup()
    renderPage(organization({ permissions: ['org.member.role.update'] }))
    await screen.findByText('Ada')

    await user.selectOptions(
      within(rowOf('Ada')).getByRole('combobox'),
      'admin'
    )

    expect(service.updateRole).toHaveBeenCalledWith(ORG_ID, 'user-ada', 'admin')
    await waitFor(() => {
      expect(within(rowOf('Ada')).getByText('5')).toBeInTheDocument()
    })
    expect(within(rowOf('Ada')).getByRole('combobox')).toHaveValue('admin')
  })

  it('re-reads /auth/me after a change to the caller’s own role', async () => {
    service.updateRole.mockResolvedValue({ ...SELF, role: 'admin' })
    const user = userEvent.setup()
    renderPage(organization({ permissions: ['org.member.role.update'] }))
    await screen.findByText('Me')

    await user.selectOptions(within(rowOf('Me')).getByRole('combobox'), 'admin')

    await waitFor(() => {
      expect(refreshUser).toHaveBeenCalledTimes(1)
    })
  })

  it('does not re-read /auth/me for someone else’s role', async () => {
    service.updateRole.mockResolvedValue({ ...ADA, role: 'admin' })
    const user = userEvent.setup()
    renderPage(organization({ permissions: ['org.member.role.update'] }))
    await screen.findByText('Ada')

    await user.selectOptions(
      within(rowOf('Ada')).getByRole('combobox'),
      'admin'
    )

    await waitFor(() => {
      expect(within(rowOf('Ada')).getByRole('combobox')).toHaveValue('admin')
    })
    expect(refreshUser).not.toHaveBeenCalled()
  })

  it('reverts the row and reports a rejected change (409)', async () => {
    const conflict = new Error('The organization needs at least one owner')
    service.updateRole.mockRejectedValue(conflict)
    const user = userEvent.setup()
    renderPage(organization({ permissions: ['org.member.role.update'] }))
    await screen.findByText('Ada')

    await user.selectOptions(
      within(rowOf('Ada')).getByRole('combobox'),
      'owner'
    )

    await waitFor(() => {
      expect(handleError).toHaveBeenCalledWith(
        conflict,
        'Failed to change the role'
      )
    })
    expect(within(rowOf('Ada')).getByRole('combobox')).toHaveValue('member')
  })
})

describe('OrganizationMembers — removing and the Removed tab', () => {
  it('removes a member and refetches', async () => {
    service.removeMember.mockResolvedValue()
    service.listOwnedTeams.mockResolvedValue([team()])
    const user = userEvent.setup()
    renderPage(organization({ permissions: ADMIN_PERMISSIONS }))
    await screen.findByText('Ada')

    await user.click(screen.getByRole('button', { name: 'Remove Ada' }))
    const dialog = await screen.findByRole('dialog')
    expect(await within(dialog).findByText('Platform')).toBeInTheDocument()
    const calls = service.listMembers.mock.calls.length

    await user.click(within(dialog).getByTestId('confirm-remove-member'))

    expect(service.removeMember).toHaveBeenCalledWith(
      ORG_ID,
      'user-ada',
      undefined
    )
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull()
    })
    await waitFor(() => {
      expect(service.listMembers.mock.calls.length).toBeGreaterThan(calls)
    })
  })

  it('lists removed members with their purge date and restores one', async () => {
    service.restoreMember.mockResolvedValue(
      member({ user_id: 'user-old', name: 'Old' })
    )
    const user = userEvent.setup()
    renderPage(organization({ permissions: ADMIN_PERMISSIONS }))
    await screen.findByText('Ada')

    await user.click(screen.getByRole('tab', { name: 'Removed' }))
    expect(await screen.findByText('Old')).toBeInTheDocument()
    expect(screen.getByTestId('location')).toHaveTextContent('tab=removed')
    expect(screen.getByTestId('org-member-purge-date')).toHaveTextContent(
      '2026'
    )

    await user.click(screen.getByRole('button', { name: 'Restore Old' }))
    const confirm = await screen.findByRole('alertdialog')
    await user.click(within(confirm).getByRole('button', { name: 'Restore' }))

    expect(service.restoreMember).toHaveBeenCalledWith(ORG_ID, 'user-old')
    await waitFor(() => {
      expect(screen.queryByRole('alertdialog')).toBeNull()
    })
  })

  it('keeps the restore dialog open and reports a failure', async () => {
    const gone = new Error('The 30 days have passed')
    service.restoreMember.mockRejectedValue(gone)
    const user = userEvent.setup()
    renderPage(
      organization({ permissions: ADMIN_PERMISSIONS }),
      '/organization/members?tab=removed'
    )
    await screen.findByText('Old')
    await user.click(screen.getByRole('button', { name: 'Restore Old' }))
    const confirm = await screen.findByRole('alertdialog')
    await user.click(within(confirm).getByRole('button', { name: 'Restore' }))

    await waitFor(() => {
      expect(handleError).toHaveBeenCalledWith(
        gone,
        'Failed to restore the member'
      )
    })
    expect(screen.getByRole('alertdialog')).toBeInTheDocument()
  })

  it('transfers a removed member’s workspace to a named team', async () => {
    service.transferWorkspace.mockResolvedValue(team({ name: 'Old notes' }))
    const user = userEvent.setup()
    renderPage(
      organization({ permissions: ADMIN_PERMISSIONS }),
      '/organization/members?tab=removed'
    )
    await screen.findByText('Old')

    await user.click(
      screen.getByRole('button', { name: 'Transfer the workspace of Old' })
    )
    const dialog = await screen.findByRole('dialog')
    const name = within(dialog).getByLabelText(/Team name/)
    expect(name).toHaveValue("Old's workspace")
    await user.clear(name)
    expect(
      within(dialog).getByTestId('confirm-transfer-workspace')
    ).toBeDisabled()
    await user.type(name, 'Old notes')
    await act(async () => {
      await user.click(within(dialog).getByTestId('confirm-transfer-workspace'))
    })

    expect(service.transferWorkspace).toHaveBeenCalledWith(ORG_ID, 'user-old', {
      name: 'Old notes',
    })
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull()
    })
  })

  it('shows the empty state of the Removed tab', async () => {
    service.listMembers.mockResolvedValue(memberList([]))
    renderPage(
      organization({ permissions: ADMIN_PERMISSIONS }),
      '/organization/members?tab=removed'
    )
    expect(await screen.findByText('No removed members')).toBeInTheDocument()
  })

  it('shows a load failure', async () => {
    service.listMembers.mockRejectedValue(new Error('boom'))
    renderPage(organization())
    expect(
      await screen.findByText('Failed to load the members')
    ).toBeInTheDocument()
  })
})

describe('OrganizationMembers — invitations (#1750)', () => {
  it('shows no invite control and no pending list without org.member.invite', async () => {
    renderPage(
      organization({
        role: 'admin',
        permissions: ['org.member.role.update', 'org.team.manage'],
      })
    )

    expect(await screen.findByText('Ada')).toBeInTheDocument()
    expect(screen.queryByTestId('org-invite-button')).toBeNull()
    expect(screen.queryByTestId('org-invitations')).toBeNull()
    expect(invitations.list).not.toHaveBeenCalled()
    expect(service.listTeams).not.toHaveBeenCalled()
  })

  it('invites two people to two teams, and both appear in the pending list', async () => {
    const user = userEvent.setup()
    service.listTeams.mockResolvedValue([
      team({ id: 'team-1', name: 'Platform' }),
      team({ id: 'team-2', name: 'Design' }),
    ])
    const assignments = [
      { team_id: 'team-1', role: 'admin' as const },
      { team_id: 'team-2', role: 'member' as const },
    ]
    const created = [
      invitation({
        id: 'inv-1',
        invitee_email: 'ada2@example.com',
        team_assignments: assignments,
      }),
      invitation({
        id: 'inv-2',
        invitee_email: 'grace2@example.com',
        team_assignments: assignments,
      }),
    ]
    invitations.create.mockResolvedValue({
      invitations: created,
      already_invited: [],
    })
    renderPage(
      organization({
        role: 'admin',
        permissions: ['org.member.invite', 'org.team.manage'],
      })
    )

    expect(
      await screen.findByText('No pending invitations')
    ).toBeInTheDocument()
    await waitFor(() => {
      expect(service.listTeams).toHaveBeenCalledWith(ORG_ID)
    })
    await user.click(screen.getByTestId('org-invite-button'))
    const dialog = await screen.findByRole('dialog')
    await user.type(
      within(dialog).getByLabelText('Email addresses'),
      'ada2@example.com, grace2@example.com'
    )
    await user.click(within(dialog).getByTestId('invite-add-team'))
    await user.click(within(dialog).getByTestId('invite-add-team'))
    const [, firstTeam, firstRole, secondTeam] =
      within(dialog).getAllByRole('combobox')
    await user.selectOptions(firstTeam, 'team-1')
    await user.selectOptions(firstRole, 'admin')
    await user.selectOptions(secondTeam, 'team-2')
    invitations.list.mockResolvedValue(invitationList(created))
    await user.click(within(dialog).getByTestId('org-invite-submit'))

    await waitFor(() => {
      expect(invitations.create).toHaveBeenCalledWith(ORG_ID, {
        emails: ['ada2@example.com', 'grace2@example.com'],
        role: 'member',
        team_assignments: assignments,
      })
    })
    const pending = screen.getByTestId('org-invitations')
    expect(
      await within(pending).findByText('ada2@example.com')
    ).toBeInTheDocument()
    expect(within(pending).getByText('grace2@example.com')).toBeInTheDocument()
    expect(pending).toHaveTextContent('Platform (Admin)')
    expect(pending).toHaveTextContent('Design (Member)')
  })
})
