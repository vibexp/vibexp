import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { organizationInvitationService } from '@/services/organizationInvitationService'

import { OrganizationInvitationsList } from '../OrganizationInvitationsList'
import { invitation, invitationList, ORG_ID, team } from './fixtures'

vi.mock('@/services/organizationInvitationService', () => ({
  organizationInvitationService: {
    list: vi.fn(),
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

const service = vi.mocked(organizationInvitationService)

const PENDING = invitation({
  id: 'inv-1',
  invitee_email: 'ada@example.com',
  role: 'admin',
  team_assignments: [
    { team_id: 'team-1', role: 'admin' },
    { team_id: 'team-2', role: 'member' },
  ],
})
const EXPIRED = invitation({
  id: 'inv-2',
  invitee_email: 'old@example.com',
  token: 'tok+2',
  expires_at: '2020-01-01T10:00:00Z',
})

function renderList() {
  render(
    <OrganizationInvitationsList
      organizationId={ORG_ID}
      teams={[
        team({ id: 'team-1', name: 'Platform' }),
        team({ id: 'team-2', name: 'Design' }),
      ]}
      reloadKey={0}
    />
  )
  return userEvent.setup()
}

function rowOf(email: string) {
  const row = screen.getByText(email).closest('tr')
  if (!row) throw new Error(`no row for ${email}`)
  return row
}

beforeEach(() => {
  vi.clearAllMocks()
  service.list.mockResolvedValue(invitationList([PENDING, EXPIRED]))
  service.resend.mockResolvedValue(PENDING)
  service.revoke.mockResolvedValue(undefined)
})

describe('OrganizationInvitationsList', () => {
  it('lists email, role and assigned teams, and marks the expired one', async () => {
    renderList()

    expect(await screen.findByText('ada@example.com')).toBeInTheDocument()
    const pending = rowOf('ada@example.com')
    expect(within(pending).getByText('Admin')).toBeInTheDocument()
    expect(pending).toHaveTextContent('Platform (Admin)')
    expect(pending).toHaveTextContent('Design (Member)')
    expect(within(pending).queryByTestId('org-invitation-expired')).toBeNull()
    expect(
      within(rowOf('old@example.com')).getByTestId('org-invitation-expired')
    ).toHaveTextContent('Expired')
    expect(service.list).toHaveBeenCalledWith(ORG_ID, 1, 20)
  })

  it('resends and reloads', async () => {
    const user = renderList()
    await screen.findByText('ada@example.com')

    await user.click(
      within(rowOf('old@example.com')).getByTestId('org-invitation-resend')
    )

    await waitFor(() => {
      expect(service.resend).toHaveBeenCalledWith(ORG_ID, 'inv-2')
    })
    await waitFor(() => {
      expect(service.list).toHaveBeenCalledTimes(2)
    })
  })

  it('revokes after confirmation and reloads', async () => {
    const user = renderList()
    await screen.findByText('ada@example.com')

    await user.click(
      within(rowOf('ada@example.com')).getByTestId('org-invitation-revoke')
    )
    expect(service.revoke).not.toHaveBeenCalled()
    await user.click(await screen.findByRole('button', { name: 'Revoke' }))

    await waitFor(() => {
      expect(service.revoke).toHaveBeenCalledWith(ORG_ID, 'inv-1')
    })
    await waitFor(() => {
      expect(service.list).toHaveBeenCalledTimes(2)
    })
  })

  it('reports a failed resend', async () => {
    const failure = new Error('nope')
    service.resend.mockRejectedValue(failure)
    const user = renderList()
    await screen.findByText('ada@example.com')

    await user.click(
      within(rowOf('ada@example.com')).getByTestId('org-invitation-resend')
    )

    await waitFor(() => {
      expect(handleError).toHaveBeenCalledWith(
        failure,
        'Failed to resend the invitation'
      )
    })
  })

  it('copies the accept link of the invitation', async () => {
    const user = renderList()
    const writeText = vi.fn(() => Promise.resolve())
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })
    await screen.findByText('ada@example.com')

    await user.click(screen.getByTestId('org-invitation-copy-inv-2'))

    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith(
        `${window.location.origin}/invitations/accept/tok%2B2`
      )
    })
  })

  it('says when nothing is pending', async () => {
    service.list.mockResolvedValue(invitationList([]))
    renderList()
    expect(
      await screen.findByText('No pending invitations')
    ).toBeInTheDocument()
  })
})
