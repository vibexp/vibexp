import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { Mocked } from 'vitest'

import type { OrganizationMember } from '@/pages/organization/organizationMembersService'
import type { Team } from '@/services/teamService'
import { ApiError } from '@/types/errors'

vi.mock('@/pages/organization/organizationTeamsService', () => ({
  organizationTeamsService: { searchMembers: vi.fn() },
}))
vi.mock('@/services/teamService', () => ({
  teamService: { addMembers: vi.fn() },
}))

import { organizationTeamsService } from '@/pages/organization/organizationTeamsService'
import { teamService } from '@/services/teamService'

import {
  AddTeamMembersModal,
  MAX_MEMBERS_PER_REQUEST,
} from '../AddTeamMembersModal'

const search = organizationTeamsService as Mocked<
  typeof organizationTeamsService
>
const teams = teamService as Mocked<typeof teamService>

const member = (id: string, name: string): OrganizationMember => ({
  user_id: id,
  email: `${name.toLowerCase()}@example.com`,
  name,
  avatar_url: null,
  role: 'member',
  team_count: 1,
  joined_at: '2026-12-01T00:00:00Z',
})

const ada = member('u-ada', 'Ada')
const bob = member('u-bob', 'Bob')
const cyd = member('u-cyd', 'Cyd')

const team = {
  id: 'team-1',
  organization_id: 'org-1',
  name: 'Engineering',
} as Team

function renderModal(
  overrides: Partial<Parameters<typeof AddTeamMembersModal>[0]> = {}
) {
  const props = {
    isOpen: true,
    team,
    existingMemberIds: new Set(['u-cyd']),
    onClose: vi.fn(),
    onAdded: vi.fn(),
    ...overrides,
  }
  render(<AddTeamMembersModal {...props} />)
  return props
}

/** Lets the 300ms debounce fire and the search promise settle. */
async function flushSearch() {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(350)
  })
}

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  vi.clearAllMocks()
  search.searchMembers.mockResolvedValue([ada, bob, cyd])
})

afterEach(() => {
  vi.useRealTimers()
})

describe('AddTeamMembersModal (#1816)', () => {
  it('searches the team organization directory, debounced', async () => {
    renderModal()
    await flushSearch()
    expect(search.searchMembers).toHaveBeenCalledWith('org-1', '')
    expect(await screen.findByText('Ada')).toBeInTheDocument()

    search.searchMembers.mockClear()
    fireEvent.change(screen.getByLabelText('Search organization members'), {
      target: { value: 'b' },
    })
    fireEvent.change(screen.getByLabelText('Search organization members'), {
      target: { value: 'bo' },
    })
    await flushSearch()

    // One request for the paused value, not one per keystroke.
    expect(search.searchMembers).toHaveBeenCalledTimes(1)
    expect(search.searchMembers).toHaveBeenCalledWith('org-1', 'bo')
  })

  it('has no email field', async () => {
    renderModal()
    await flushSearch()
    expect(screen.queryByLabelText(/email/i)).not.toBeInTheDocument()
    expect(screen.queryByRole('textbox', { name: /email/i })).toBeNull()
  })

  it('shows people already in the team disabled and unselectable', async () => {
    renderModal()
    await flushSearch()

    const existing = await screen.findByRole('checkbox', { name: 'Select Cyd' })
    expect(existing).toBeDisabled()
    expect(screen.getByText('Already in team')).toBeInTheDocument()
    fireEvent.click(existing)
    expect(existing).not.toBeChecked()
    expect(screen.getByRole('button', { name: 'Add 0' })).toBeDisabled()
  })

  it('sends one request with every selected id and the chosen role', async () => {
    teams.addMembers.mockResolvedValue([
      { user_id: 'u-ada' },
      { user_id: 'u-bob' },
    ] as Awaited<ReturnType<typeof teamService.addMembers>>)
    const { onAdded } = renderModal()
    await flushSearch()

    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select Ada' }))
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select Bob' }))
    fireEvent.click(screen.getByRole('radio', { name: 'Admin' }))
    fireEvent.click(screen.getByRole('button', { name: 'Add 2' }))

    await waitFor(() => {
      expect(onAdded).toHaveBeenCalledWith(2)
    })
    expect(teams.addMembers).toHaveBeenCalledTimes(1)
    expect(teams.addMembers).toHaveBeenCalledWith(
      'team-1',
      ['u-ada', 'u-bob'],
      'admin'
    )
  })

  it('defaults the role to member', async () => {
    teams.addMembers.mockResolvedValue([])
    renderModal()
    await flushSearch()

    expect(screen.getByRole('radio', { name: 'Member' })).toBeChecked()
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select Ada' }))
    fireEvent.click(screen.getByRole('button', { name: 'Add 1' }))

    await waitFor(() => {
      expect(teams.addMembers).toHaveBeenCalledWith(
        'team-1',
        ['u-ada'],
        'member'
      )
    })
  })

  it('keeps the selection across searches and lets a chip remove it', async () => {
    renderModal()
    await flushSearch()

    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select Ada' }))
    search.searchMembers.mockResolvedValue([bob])
    fireEvent.change(screen.getByLabelText('Search organization members'), {
      target: { value: 'bob' },
    })
    await flushSearch()

    // Ada is no longer in the results but stays selected.
    expect(
      screen.queryByRole('checkbox', { name: 'Select Ada' })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Add 1' })).toBeEnabled()

    fireEvent.click(screen.getByRole('button', { name: 'Remove Ada' }))
    expect(screen.getByRole('button', { name: 'Add 0' })).toBeDisabled()
  })

  it.each([
    [400, 'VALIDATION_ERROR', 'Someone is not a member of the organization'],
    [403, 'FORBIDDEN', 'You cannot add members to this team'],
    [409, 'RESOURCE_EXISTS', 'Ada is already a member of this team'],
  ])(
    'shows the %i detail and stays open with the selection kept',
    async (status, code, detail) => {
      teams.addMembers.mockRejectedValue(
        new ApiError({
          type: 'about:blank',
          title: 'Error',
          status,
          code,
          detail,
          request_id: 'req-1',
          timestamp: '2026-12-23T00:00:00Z',
        })
      )
      const { onAdded, onClose } = renderModal()
      await flushSearch()

      fireEvent.click(
        await screen.findByRole('checkbox', { name: 'Select Ada' })
      )
      fireEvent.click(screen.getByRole('button', { name: 'Add 1' }))

      expect(await screen.findByText(detail)).toBeInTheDocument()
      expect(onAdded).not.toHaveBeenCalled()
      expect(onClose).not.toHaveBeenCalled()
      expect(screen.getByRole('checkbox', { name: 'Select Ada' })).toBeChecked()
      expect(screen.getByRole('button', { name: 'Add 1' })).toBeEnabled()
    }
  )

  it(`caps one request at ${String(MAX_MEMBERS_PER_REQUEST)} people`, async () => {
    const many = Array.from({ length: MAX_MEMBERS_PER_REQUEST + 1 }, (_, i) =>
      member(`u-${String(i)}`, `Person ${String(i)}`)
    )
    search.searchMembers.mockResolvedValue(many)
    renderModal({ existingMemberIds: new Set() })
    await flushSearch()

    // One lookup, and one act for all clicks: a query and a re-render of every
    // row per click is slow enough to time out in CI.
    const checkboxes = screen.getAllByRole('checkbox', { name: /^Select / })
    expect(checkboxes).toHaveLength(many.length)
    const [last] = checkboxes.slice(MAX_MEMBERS_PER_REQUEST)
    expect(last).toBeEnabled()
    act(() => {
      for (const checkbox of checkboxes.slice(0, MAX_MEMBERS_PER_REQUEST)) {
        fireEvent.click(checkbox)
      }
    })

    expect(
      screen.getByRole('button', {
        name: `Add ${String(MAX_MEMBERS_PER_REQUEST)}`,
      })
    ).toBeEnabled()
    expect(last).toHaveAccessibleName(
      `Select Person ${String(MAX_MEMBERS_PER_REQUEST)}`
    )
    expect(last).toBeDisabled()
    expect(screen.getByText(/at most 50 people at a time/)).toBeInTheDocument()
  })

  it('reports a failed search', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
    search.searchMembers.mockRejectedValue(new Error('boom'))
    renderModal()
    await flushSearch()

    expect(
      await screen.findByText('Failed to load the members')
    ).toBeInTheDocument()
  })

  it('closes on cancel', async () => {
    const { onClose } = renderModal()
    await flushSearch()

    fireEvent.click(await screen.findByRole('checkbox', { name: 'Select Ada' }))
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))

    expect(onClose).toHaveBeenCalledTimes(1)
  })
})
