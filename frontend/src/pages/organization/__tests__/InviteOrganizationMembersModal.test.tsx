import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { toast } from '@/lib/toast'
import { organizationInvitationService } from '@/services/organizationInvitationService'

import { InviteOrganizationMembersModal } from '../InviteOrganizationMembersModal'
import { invitation, ORG_ID, team } from './fixtures'

vi.mock(
  '@/components/ui/select',
  async () => (await import('./selectMock')).selectMock
)
vi.mock('@/services/organizationInvitationService', () => ({
  organizationInvitationService: { create: vi.fn() },
}))
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const create = vi.mocked(organizationInvitationService.create)
const PLATFORM = team({ id: 'team-1', name: 'Platform' })
const DESIGN = team({ id: 'team-2', name: 'Design' })

function renderModal(teams = [PLATFORM, DESIGN]) {
  const onClose = vi.fn()
  const onInvited = vi.fn()
  render(
    <InviteOrganizationMembersModal
      open
      organizationId={ORG_ID}
      organizationName="Acme"
      teams={teams}
      onClose={onClose}
      onInvited={onInvited}
    />
  )
  return { user: userEvent.setup(), onClose, onInvited }
}

/** The native selects of the stub, in render order. */
function selects() {
  return screen.getAllByRole('combobox')
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('InviteOrganizationMembersModal', () => {
  it('invites two people to two teams in one submission', async () => {
    create.mockResolvedValue({
      invitations: [
        invitation({ id: 'inv-1', invitee_email: 'ada@example.com' }),
        invitation({ id: 'inv-2', invitee_email: 'grace@example.com' }),
      ],
      already_invited: [],
    })
    const { user, onClose, onInvited } = renderModal()

    await user.type(
      screen.getByLabelText('Email addresses'),
      'ada@example.com, grace@example.com'
    )
    await user.selectOptions(selects()[0], 'admin')
    await user.click(screen.getByTestId('invite-add-team'))
    await user.click(screen.getByTestId('invite-add-team'))
    const [, firstTeam, firstRole, secondTeam] = selects()
    await user.selectOptions(firstTeam, 'team-1')
    await user.selectOptions(firstRole, 'admin')
    await user.selectOptions(secondTeam, 'team-2')
    await user.click(screen.getByTestId('org-invite-submit'))

    await waitFor(() => {
      expect(create).toHaveBeenCalledWith(ORG_ID, {
        emails: ['ada@example.com', 'grace@example.com'],
        role: 'admin',
        team_assignments: [
          { team_id: 'team-1', role: 'admin' },
          { team_id: 'team-2', role: 'member' },
        ],
      })
    })
    expect(toast.success).toHaveBeenCalledWith('2 invitations sent')
    expect(onInvited).toHaveBeenCalled()
    expect(onClose).toHaveBeenCalled()
  })

  it('does not offer a team already picked in another row, nor more rows than teams', async () => {
    const { user } = renderModal()

    await user.click(screen.getByTestId('invite-add-team'))
    await user.selectOptions(selects()[1], 'team-1')
    await user.click(screen.getByTestId('invite-add-team'))

    const second = selects()[3]
    expect(
      within(second).queryByRole('option', { name: 'Platform' })
    ).toBeNull()
    expect(
      within(second).getByRole('option', { name: 'Design' })
    ).toBeInTheDocument()
    expect(screen.getByTestId('invite-add-team')).toBeDisabled()
  })

  it('removes a team row', async () => {
    const { user } = renderModal()

    await user.click(screen.getByTestId('invite-add-team'))
    expect(screen.getAllByTestId('invite-team-row')).toHaveLength(1)
    await user.click(screen.getByRole('button', { name: 'Remove team 1' }))
    expect(screen.queryByTestId('invite-team-row')).toBeNull()
  })

  it('refuses a team row with no team, before any request', async () => {
    const { user } = renderModal()

    await user.type(screen.getByLabelText('Email addresses'), 'a@example.com')
    await user.click(screen.getByTestId('invite-add-team'))
    await user.click(screen.getByTestId('org-invite-submit'))

    expect(
      await screen.findByText('Pick a team for every team row, or remove it')
    ).toBeInTheDocument()
    expect(create).not.toHaveBeenCalled()
  })

  it('reports already-invited addresses as a notice, not an error, and stays open', async () => {
    create.mockResolvedValue({
      invitations: [invitation({ invitee_email: 'ada@example.com' })],
      already_invited: ['grace@example.com'],
    })
    const { user, onClose, onInvited } = renderModal()

    await user.type(
      screen.getByLabelText('Email addresses'),
      'ada@example.com\ngrace@example.com'
    )
    await user.click(screen.getByTestId('org-invite-submit'))

    expect(
      await screen.findByTestId('org-invite-already-invited')
    ).toHaveTextContent(
      'grace@example.com already has a pending invitation. Resend or revoke it instead.'
    )
    expect(screen.getByLabelText('Email addresses')).toHaveValue(
      'grace@example.com'
    )
    expect(toast.success).toHaveBeenCalledWith('Invitation sent')
    expect(onInvited).toHaveBeenCalled()
    expect(onClose).not.toHaveBeenCalled()
    expect(screen.queryByRole('alert', { name: /error/i })).toBeNull()
  })

  it('shows the server refusal, e.g. an address the allowlist does not admit', async () => {
    create.mockRejectedValue(
      new Error(
        'No invitations were sent. Not permitted by the access allowlist: x@evil.test'
      )
    )
    const { user, onInvited } = renderModal()

    await user.type(screen.getByLabelText('Email addresses'), 'x@evil.test')
    await user.click(screen.getByTestId('org-invite-submit'))

    expect(
      await screen.findByText(/Not permitted by the access allowlist/)
    ).toBeInTheDocument()
    expect(onInvited).not.toHaveBeenCalled()
  })

  it('has no team section when no team can be assigned', () => {
    renderModal([])
    expect(screen.queryByTestId('invite-team-assignments')).toBeNull()
    expect(selects()).toHaveLength(1)
  })
})
