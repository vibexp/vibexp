import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { organizationMembersService } from '../organizationMembersService'
import { RemoveOrganizationMemberDialog } from '../RemoveOrganizationMemberDialog'
import { ME, member, memberList, ORG_ID, team } from './fixtures'

vi.mock(
  '@/components/ui/select',
  async () => (await import('./selectMock')).selectMock
)

vi.mock('../organizationMembersService', async importActual => ({
  ...(await importActual<typeof import('../organizationMembersService')>()),
  organizationMembersService: {
    listMembers: vi.fn(),
    removeMember: vi.fn(),
    listOwnedTeams: vi.fn(),
  },
}))

const handleError = vi.hoisted(() => vi.fn())
vi.mock('@/hooks/useErrorHandler', () => ({
  useErrorHandler: () => ({ handleError }),
}))

const service = vi.mocked(organizationMembersService)
const ADA = member()
const GRACE = member({
  user_id: 'user-grace',
  name: 'Grace',
  email: 'grace@example.com',
})

function renderDialog(canListTeams = true) {
  const onClose = vi.fn()
  const onRemoved = vi.fn()
  render(
    <RemoveOrganizationMemberDialog
      organizationId={ORG_ID}
      member={ADA}
      currentUserId={ME}
      canListTeams={canListTeams}
      onClose={onClose}
      onRemoved={onRemoved}
    />
  )
  return { onClose, onRemoved }
}

beforeEach(() => {
  vi.clearAllMocks()
  service.listMembers.mockResolvedValue(
    memberList([ADA, GRACE, member({ user_id: ME, name: 'Me' })])
  )
  service.removeMember.mockResolvedValue()
})

describe('RemoveOrganizationMemberDialog', () => {
  it('lists by name every team the member owns, and the 30-day hold', async () => {
    service.listOwnedTeams.mockResolvedValue([
      team(),
      team({ id: 'team-2', name: 'Research' }),
    ])
    renderDialog()

    const list = await screen.findByTestId('owned-teams-list')
    expect(within(list).getByText('Platform')).toBeInTheDocument()
    expect(within(list).getByText('Research')).toBeInTheDocument()
    expect(service.listOwnedTeams).toHaveBeenCalledWith(ORG_ID, 'user-ada')
    expect(screen.getByTestId('workspace-hold-notice')).toHaveTextContent(
      'purged after 30 days'
    )
    expect(screen.getByText(/loses access to every team/)).toBeInTheDocument()
  })

  it('sends the chosen new owner as new_team_owner_id', async () => {
    service.listOwnedTeams.mockResolvedValue([team()])
    const user = userEvent.setup()
    const { onRemoved, onClose } = renderDialog()
    await screen.findByTestId('owned-teams-list')

    const picker = screen.getByRole('combobox')
    // The caller is offered as "You", never twice, and the target never.
    await waitFor(() => {
      expect(
        within(picker).getByRole('option', { name: /Grace/ })
      ).toBeInTheDocument()
    })
    expect(within(picker).queryByRole('option', { name: /^Me/ })).toBeNull()
    expect(within(picker).queryByRole('option', { name: /Ada/ })).toBeNull()

    await user.selectOptions(picker, 'user-grace')
    await user.click(screen.getByTestId('confirm-remove-member'))

    expect(service.removeMember).toHaveBeenCalledWith(
      ORG_ID,
      'user-ada',
      'user-grace'
    )
    await waitFor(() => {
      expect(onRemoved).toHaveBeenCalled()
    })
    expect(onClose).toHaveBeenCalled()
  })

  it('leaves the owner to the server (the caller) by default', async () => {
    service.listOwnedTeams.mockResolvedValue([team()])
    const user = userEvent.setup()
    renderDialog()
    await screen.findByTestId('owned-teams-list')
    await user.click(screen.getByTestId('confirm-remove-member'))
    expect(service.removeMember).toHaveBeenCalledWith(
      ORG_ID,
      'user-ada',
      undefined
    )
  })

  it('says so when the member owns no team, and offers no owner picker', async () => {
    service.listOwnedTeams.mockResolvedValue([])
    renderDialog()
    expect(await screen.findByTestId('owned-teams-none')).toHaveTextContent(
      'Ada owns no teams.'
    )
    expect(screen.queryByRole('combobox')).toBeNull()
  })

  it('does not list teams without org.team.manage', async () => {
    renderDialog(false)
    expect(
      await screen.findByText('Any team Ada owns passes to its new owner.')
    ).toBeInTheDocument()
    expect(service.listOwnedTeams).not.toHaveBeenCalled()
    expect(screen.getByRole('combobox')).toBeInTheDocument()
  })

  it('falls back to the unnamed wording when the team lookup fails', async () => {
    service.listOwnedTeams.mockRejectedValue(new Error('boom'))
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
    renderDialog()
    expect(
      await screen.findByText('Any team Ada owns passes to its new owner.')
    ).toBeInTheDocument()
  })

  it('reports a refused removal and stays open', async () => {
    const refused = new Error('Only an owner may remove another owner')
    service.listOwnedTeams.mockResolvedValue([])
    service.removeMember.mockRejectedValue(refused)
    const user = userEvent.setup()
    const { onRemoved, onClose } = renderDialog()
    await screen.findByTestId('owned-teams-none')

    await user.click(screen.getByTestId('confirm-remove-member'))

    await waitFor(() => {
      expect(handleError).toHaveBeenCalledWith(
        refused,
        'Failed to remove the member'
      )
    })
    expect(onRemoved).not.toHaveBeenCalled()
    expect(onClose).not.toHaveBeenCalled()
  })
})
