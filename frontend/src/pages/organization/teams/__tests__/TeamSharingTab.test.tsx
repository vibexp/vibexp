import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { ApiError } from '@/types/errors'

import { ORG_ID, team } from '../../__tests__/fixtures'
import type { OrganizationTeamSharing } from '../../organizationTeamSharingService'

const listTeams = vi.hoisted(() => vi.fn())
const getSharing = vi.hoisted(() => vi.fn())
const updateSharing = vi.hoisted(() => vi.fn())
const refreshTeams = vi.hoisted(() => vi.fn(() => Promise.resolve([])))
const toastSuccess = vi.hoisted(() => vi.fn())

vi.mock('../../organizationMembersService', () => ({
  organizationMembersService: { listTeams },
}))
vi.mock('../../organizationTeamSharingService', async () => {
  const actual = await vi.importActual<
    typeof import('../../organizationTeamSharingService')
  >('../../organizationTeamSharingService')
  return {
    ...actual,
    organizationTeamSharingService: {
      get: getSharing,
      update: updateSharing,
    },
  }
})
vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => ({ refreshTeams }),
}))
vi.mock('@/lib/toast', () => ({
  toast: { success: toastSuccess, error: vi.fn() },
}))

import { TeamSharingTab } from '../TeamSharingTab'

const SOURCE_TEAM = team({
  id: 'team-source',
  name: 'Organization Brain',
  slug: 'org-brain',
  description: 'Shared org knowledge',
})
const ALPHA_TEAM = team({
  id: 'team-alpha',
  name: 'Alpha Engineering',
  slug: 'alpha-engineering',
  description: 'Core platform services',
})
const BETA_TEAM = team({
  id: 'team-beta',
  name: 'Beta Product',
  slug: 'beta-product',
  description: 'Product strategy',
})

function sharing(
  overrides: Partial<OrganizationTeamSharing> = {}
): OrganizationTeamSharing {
  return {
    team_id: SOURCE_TEAM.id,
    mode: 'off',
    target_team_ids: [],
    ...overrides,
  }
}

function badRequest(detail: string): ApiError {
  return new ApiError({
    type: 'https://api.vibexp.io/errors/BAD_REQUEST',
    title: 'Bad Request',
    status: 400,
    detail,
    code: 'BAD_REQUEST',
    request_id: 'req-1',
    timestamp: '2027-01-01T00:00:00Z',
  })
}

function renderTab() {
  return render(
    <TeamSharingTab
      organizationId={ORG_ID}
      teamId={SOURCE_TEAM.id}
      teamName={SOURCE_TEAM.name}
    />
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  listTeams.mockResolvedValue([SOURCE_TEAM, ALPHA_TEAM, BETA_TEAM])
  getSharing.mockResolvedValue(sharing())
})

describe('TeamSharingTab', () => {
  it('loads the current sharing mode and shows Not shared when off', async () => {
    renderTab()

    expect(
      await screen.findByTestId('team-sharing-status-badge')
    ).toHaveTextContent('Not shared')
    expect(screen.getByRole('radio', { name: /Off/i })).toBeChecked()
    expect(screen.getByTestId('save-team-sharing-button')).toBeDisabled()
    expect(getSharing).toHaveBeenCalledWith(ORG_ID, SOURCE_TEAM.id)
    expect(listTeams).toHaveBeenCalledWith(ORG_ID)
  })

  it('shows a load error when fetching sharing settings fails', async () => {
    getSharing.mockRejectedValue(new Error('network down'))
    renderTab()

    expect(
      await screen.findByText('Failed to load team sharing settings')
    ).toBeInTheDocument()
    expect(screen.getByText('network down')).toBeInTheDocument()
  })

  it('switches to selected teams, excludes the source team, filters and persists', async () => {
    const user = userEvent.setup()
    updateSharing.mockResolvedValue(
      sharing({ mode: 'selected', target_team_ids: [ALPHA_TEAM.id] })
    )
    renderTab()

    await screen.findByTestId('team-sharing-status-badge')
    await user.click(screen.getByRole('radio', { name: /Selected teams/i }))

    const picker = screen.getByTestId('sharing-team-picker')
    expect(picker).toHaveTextContent('Alpha Engineering')
    expect(picker).toHaveTextContent('Beta Product')
    // Source team itself is excluded from the target picker.
    expect(picker).not.toHaveTextContent('Organization Brain')

    // Filtering narrows the list cleanly.
    await user.type(screen.getByLabelText('Filter organization teams'), 'alpha')
    expect(picker).toHaveTextContent('Alpha Engineering')
    expect(picker).not.toHaveTextContent('Beta Product')

    await user.click(
      screen.getByRole('checkbox', { name: /Alpha Engineering/ })
    )
    await user.click(screen.getByTestId('save-team-sharing-button'))

    await waitFor(() => {
      expect(updateSharing).toHaveBeenCalledWith(ORG_ID, SOURCE_TEAM.id, {
        mode: 'selected',
        target_team_ids: [ALPHA_TEAM.id],
      })
    })
    expect(screen.getByTestId('team-sharing-status-badge')).toHaveTextContent(
      'Shared · 1 team'
    )
    expect(refreshTeams).toHaveBeenCalled()
    expect(toastSuccess).toHaveBeenCalled()
  })

  it('requires at least one receiving team when saving selected mode', async () => {
    const user = userEvent.setup()
    renderTab()

    await screen.findByTestId('team-sharing-status-badge')
    await user.click(screen.getByRole('radio', { name: /Selected teams/i }))
    await user.click(screen.getByTestId('save-team-sharing-button'))

    expect(screen.getByTestId('team-sharing-error')).toHaveTextContent(
      'Select at least one team to share with.'
    )
    expect(updateSharing).not.toHaveBeenCalled()
  })

  it('asks for confirmation before enabling All teams and cancels cleanly', async () => {
    const user = userEvent.setup()
    renderTab()

    await screen.findByTestId('team-sharing-status-badge')
    await user.click(
      screen.getByRole('radio', { name: /All teams in this organization/i })
    )
    await user.click(screen.getByTestId('save-team-sharing-button'))

    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent(
      /every member of this organization \(including in their private workspace\) will be able to read this team/i
    )
    expect(updateSharing).not.toHaveBeenCalled()

    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => {
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    })
    expect(updateSharing).not.toHaveBeenCalled()
  })

  it('does not dismiss the confirmation dialog while saving All teams', async () => {
    const user = userEvent.setup()
    let resolveUpdate: ((value: OrganizationTeamSharing) => void) | undefined
    updateSharing.mockReturnValue(
      new Promise<OrganizationTeamSharing>(resolve => {
        resolveUpdate = resolve
      })
    )
    renderTab()

    await screen.findByTestId('team-sharing-status-badge')
    await user.click(
      screen.getByRole('radio', { name: /All teams in this organization/i })
    )
    await user.click(screen.getByTestId('save-team-sharing-button'))
    await user.click(
      await screen.findByRole('button', { name: 'Share with all teams' })
    )

    expect(screen.getByRole('button', { name: 'Cancel' })).toBeDisabled()
    await user.keyboard('{Escape}')
    expect(screen.getByRole('alertdialog')).toBeInTheDocument()

    resolveUpdate?.(sharing({ mode: 'all' }))
    await waitFor(() => {
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    })
    expect(screen.getByTestId('team-sharing-status-badge')).toHaveTextContent(
      'Shared · All teams'
    )
  })

  it('persists All teams after confirming the dialog', async () => {
    const user = userEvent.setup()
    updateSharing.mockResolvedValue(sharing({ mode: 'all' }))
    renderTab()

    await screen.findByTestId('team-sharing-status-badge')
    await user.click(
      screen.getByRole('radio', { name: /All teams in this organization/i })
    )
    await user.click(screen.getByTestId('save-team-sharing-button'))
    await user.click(
      await screen.findByRole('button', { name: 'Share with all teams' })
    )

    await waitFor(() => {
      expect(updateSharing).toHaveBeenCalledWith(ORG_ID, SOURCE_TEAM.id, {
        mode: 'all',
      })
    })
    expect(screen.getByTestId('team-sharing-status-badge')).toHaveTextContent(
      'Shared · All teams'
    )
    expect(refreshTeams).toHaveBeenCalled()
  })

  it('turns sharing off directly without a confirmation dialog', async () => {
    const user = userEvent.setup()
    getSharing.mockResolvedValue(sharing({ mode: 'all' }))
    updateSharing.mockResolvedValue(sharing({ mode: 'off' }))
    renderTab()

    expect(
      await screen.findByTestId('team-sharing-status-badge')
    ).toHaveTextContent('Shared · All teams')
    await user.click(screen.getByRole('radio', { name: /Off/i }))
    await user.click(screen.getByTestId('save-team-sharing-button'))

    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    await waitFor(() => {
      expect(updateSharing).toHaveBeenCalledWith(ORG_ID, SOURCE_TEAM.id, {
        mode: 'off',
      })
    })
    expect(screen.getByTestId('team-sharing-status-badge')).toHaveTextContent(
      'Not shared'
    )
  })

  it('surfaces legacy embedding provider validation errors next to the control', async () => {
    const user = userEvent.setup()
    const detail =
      'Cannot enable sharing while the source team or a receiving team still uses a legacy team-level embedding provider. Switch those teams to the organization embedding provider first.'
    updateSharing.mockRejectedValue(badRequest(detail))
    renderTab()

    await screen.findByTestId('team-sharing-status-badge')
    await user.click(
      screen.getByRole('radio', { name: /All teams in this organization/i })
    )
    await user.click(screen.getByTestId('save-team-sharing-button'))
    await user.click(
      await screen.findByRole('button', { name: 'Share with all teams' })
    )

    const alert = await screen.findByTestId('team-sharing-error')
    expect(alert).toHaveTextContent(detail)
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(screen.getByTestId('team-sharing-status-badge')).toHaveTextContent(
      'Not shared'
    )

    // Changing selection clears the stale server error.
    await user.click(screen.getByRole('radio', { name: /Off/i }))
    expect(screen.queryByTestId('team-sharing-error')).not.toBeInTheDocument()
  })

  it('resets unsaved edits back to the persisted state', async () => {
    const user = userEvent.setup()
    getSharing.mockResolvedValue(
      sharing({ mode: 'selected', target_team_ids: [ALPHA_TEAM.id] })
    )
    renderTab()

    await screen.findByTestId('team-sharing-status-badge')
    await user.click(screen.getByRole('radio', { name: /Off/i }))
    await user.click(screen.getByRole('button', { name: 'Reset' }))

    expect(screen.getByRole('radio', { name: /Selected teams/i })).toBeChecked()
    expect(screen.getByTestId('save-team-sharing-button')).toBeDisabled()
  })
})
