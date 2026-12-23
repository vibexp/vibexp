import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

import { toast } from '@/lib/toast'

import { CreateOrganizationTeamDialog } from '../CreateOrganizationTeamDialog'
import type { Team } from '../organizationTeamsService'
import { organizationTeamsService } from '../organizationTeamsService'
import { ME, member, ORG_ID } from './fixtures'

vi.mock('../organizationTeamsService', () => ({
  organizationTeamsService: { create: vi.fn(), searchMembers: vi.fn() },
}))
const refreshTeams = vi.hoisted(() => vi.fn(() => Promise.resolve([])))
vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => ({ refreshTeams }),
}))
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: ME, organizations: [] } }),
}))
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const service = vi.mocked(organizationTeamsService)

beforeAll(() => {
  // Radix Popover and cmdk rely on layout APIs jsdom does not implement.
  Element.prototype.scrollIntoView = vi.fn()
  Element.prototype.hasPointerCapture = vi.fn()
  Element.prototype.releasePointerCapture = vi.fn()
})

const ADA = member()
const SELF = member({ user_id: ME, name: 'Me', email: 'me@example.com' })
const CREATED = { id: 'team-new', name: 'Platform' } as Team

function renderDialog() {
  const onClose = vi.fn()
  const onCreated = vi.fn()
  render(
    <CreateOrganizationTeamDialog
      open
      organizationId={ORG_ID}
      onClose={onClose}
      onCreated={onCreated}
    />
  )
  return { onClose, onCreated }
}

beforeEach(() => {
  vi.clearAllMocks()
  service.searchMembers.mockResolvedValue([SELF, ADA])
  service.create.mockResolvedValue(CREATED)
})

describe('CreateOrganizationTeamDialog', () => {
  it('creates a team owned by the caller by default, leaving the owner out', async () => {
    const { onCreated, onClose } = renderDialog()

    expect(screen.getByTestId('team-owner-picker')).toHaveTextContent('You')
    await userEvent.type(screen.getByTestId('team-name-input'), ' Platform ')
    await userEvent.type(
      screen.getByPlaceholderText('Enter team description'),
      'Core'
    )
    await userEvent.click(screen.getByTestId('submit-create-team-button'))

    await waitFor(() => {
      expect(onCreated).toHaveBeenCalledWith(CREATED)
    })
    expect(service.create).toHaveBeenCalledWith({
      organizationId: ORG_ID,
      name: 'Platform',
      description: 'Core',
      ownerId: undefined,
    })
    // The caller is in the new team, so their switcher learns of it.
    expect(refreshTeams).toHaveBeenCalled()
    expect(onClose).toHaveBeenCalled()
  })

  it('creates a team with another member as owner, found by a server search', async () => {
    const { onCreated } = renderDialog()
    await userEvent.type(screen.getByTestId('team-name-input'), 'Platform')

    await userEvent.click(screen.getByTestId('team-owner-picker'))
    await userEvent.type(
      screen.getByPlaceholderText('Search name or email…'),
      'ada'
    )
    await waitFor(() => {
      expect(service.searchMembers).toHaveBeenLastCalledWith(ORG_ID, 'ada')
    })
    // The caller is offered once, as "You", not again as a search result.
    expect(await screen.findByText('ada@example.com')).toBeInTheDocument()
    expect(screen.queryByText('me@example.com')).not.toBeInTheDocument()
    await userEvent.click(screen.getByText('Ada'))
    expect(screen.getByTestId('team-owner-picker')).toHaveTextContent(
      'Ada (ada@example.com)'
    )

    await userEvent.click(screen.getByTestId('submit-create-team-button'))

    await waitFor(() => {
      expect(onCreated).toHaveBeenCalled()
    })
    expect(service.create).toHaveBeenCalledWith(
      expect.objectContaining({ ownerId: 'user-ada' })
    )
    // Not a member of a team someone else owns: nothing to refresh.
    expect(refreshTeams).not.toHaveBeenCalled()
    expect(toast.success).toHaveBeenCalledWith('Team created with Ada as owner')
  })

  it('goes back to the caller through the "You" option', async () => {
    renderDialog()
    await userEvent.click(screen.getByTestId('team-owner-picker'))
    await userEvent.click(await screen.findByText('Ada'))
    await userEvent.click(screen.getByTestId('team-owner-picker'))
    await userEvent.click(screen.getByRole('option', { name: 'You' }))
    expect(screen.getByTestId('team-owner-picker')).toHaveTextContent(/^You$/)
  })

  it('says so when the member search fails', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
    service.searchMembers.mockRejectedValue(new Error('down'))
    renderDialog()
    await userEvent.click(screen.getByTestId('team-owner-picker'))
    expect(
      await screen.findByText('Failed to load the members')
    ).toBeInTheDocument()
  })

  it('says so when nobody else matches', async () => {
    service.searchMembers.mockResolvedValue([SELF])
    renderDialog()
    await userEvent.click(screen.getByTestId('team-owner-picker'))
    expect(
      await screen.findByText('No other members found.')
    ).toBeInTheDocument()
  })

  it('requires a name and sends nothing without one', async () => {
    renderDialog()
    await userEvent.click(screen.getByTestId('submit-create-team-button'))
    expect(screen.getByText('Team name is required')).toBeInTheDocument()
    expect(service.create).not.toHaveBeenCalled()
  })

  it('shows the server’s refusal and stays open', async () => {
    service.create.mockRejectedValue(new Error('Forbidden'))
    const { onClose, onCreated } = renderDialog()
    await userEvent.type(screen.getByTestId('team-name-input'), 'Platform')
    await userEvent.click(screen.getByTestId('submit-create-team-button'))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith('Forbidden')
    })
    expect(onCreated).not.toHaveBeenCalled()
    expect(onClose).not.toHaveBeenCalled()
  })

  it('gives the owner picker a real element as its popover anchor (#891)', () => {
    renderDialog()
    const trigger = screen.getByTestId('team-owner-picker')
    expect(trigger.tagName).toBe('BUTTON')
    expect(trigger).toHaveAttribute('data-state', 'closed')
    expect(trigger).toHaveAttribute('role', 'combobox')
  })
})
