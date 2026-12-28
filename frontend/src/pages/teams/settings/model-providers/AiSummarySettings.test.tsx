import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import type { Mocked } from 'vitest'

import {
  aiSummarySettingsService,
  type TeamAISummarySettings,
} from '@/services/aiSummarySettingsService'
import type { ModelProviderResponse } from '@/services/modelProviderService'
import type { Team } from '@/services/teamService'

import { AiSummarySettings } from './AiSummarySettings'

const mockHandleError = vi.hoisted(() => vi.fn())
vi.mock('@/hooks/useErrorHandler', () => ({
  useErrorHandler: () => ({ handleError: mockHandleError }),
}))

vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => ({ currentTeam: null, teams: [] }),
}))

const mockUseAuth = vi.hoisted(() => vi.fn())
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => mockUseAuth(),
}))

vi.mock('@/services/aiSummarySettingsService', () => ({
  aiSummarySettingsService: {
    getAISummarySettings: vi.fn(),
    updateAISummarySettings: vi.fn(),
    resetAISummarySettings: vi.fn(),
  },
}))

const service = aiSummarySettingsService as Mocked<
  typeof aiSummarySettingsService
>

const admin = {
  id: 'team-1',
  name: 'Team',
  permissions: ['team.settings.update'],
} as unknown as Team
const member = { ...admin, permissions: [] } as unknown as Team

const provider: ModelProviderResponse = {
  id: 'provider-1',
  user_id: 'user-1',
  name: 'OpenAI',
  provider_type: 'openai_compatible',
  model: 'gpt-4o-mini',
  is_default: true,
  base_url: 'https://api.openai.com/v1',
  configuration: '{}',
  created_at: '2023-01-01T00:00:00Z',
  updated_at: '2023-01-01T00:00:00Z',
  version: 1,
  has_api_key: true,
  inherited: false,
}

const defaults = {
  enabled: false,
  model_provider_id: null,
  top_n: 5,
  style: 'balanced' as const,
  max_output_tokens: 800,
}

const instanceSettings: TeamAISummarySettings = {
  source: 'instance',
  values: defaults,
  instance_defaults: defaults,
  organization_defaults: null,
  team_override_allowed: true,
  max_top_n: 3,
  max_output_tokens_ceiling: 4096,
  available: true,
}

const teamSettings: TeamAISummarySettings = {
  ...instanceSettings,
  source: 'team',
  values: { ...defaults, enabled: true, model_provider_id: 'provider-1' },
}

const renderCard = (team: Team = admin, reloadKey = 0) =>
  render(
    <MemoryRouter>
      <AiSummarySettings
        team={team}
        providers={[provider]}
        reloadKey={reloadKey}
      />
    </MemoryRouter>
  )

beforeEach(() => {
  vi.clearAllMocks()
  mockUseAuth.mockReturnValue({ user: { id: 'user-1', organizations: [] } })
  service.getAISummarySettings.mockResolvedValue(instanceSettings)
})

describe('AiSummarySettings (read-only legacy #2003)', () => {
  it('renders inherited instance defaults read-only with managed-by-org notice and no save/reset', async () => {
    renderCard()

    expect(
      await screen.findByText('Using instance defaults')
    ).toBeInTheDocument()
    expect(screen.getByTestId('team-managed-by-org-notice')).toBeInTheDocument()
    expect(screen.queryByTestId('team-legacy-warning')).not.toBeInTheDocument()

    const fieldset = screen.getByRole('group', { name: 'AI Summary settings' })
    expect(fieldset).toHaveAttribute('aria-disabled', 'true')
    expect(fieldset).toHaveAttribute(
      'aria-describedby',
      'ai-summary-legacy-notice'
    )

    const topN = screen.getByLabelText('Results to read')
    expect(topN).toHaveValue(5)
    expect(topN).toHaveAttribute('readonly')
    expect(topN).toHaveAttribute('aria-disabled', 'true')
    topN.focus()
    expect(topN).toHaveFocus()
    expect(screen.getByLabelText('Response length (tokens)')).toHaveValue(800)
    expect(screen.getByLabelText('Style')).toHaveValue('balanced')
    expect(screen.getByLabelText('Style')).toHaveAttribute(
      'aria-disabled',
      'true'
    )
    const toggle = screen.getByRole('switch')
    expect(toggle).toHaveAttribute('aria-disabled', 'true')
    expect(toggle).toHaveAttribute(
      'aria-describedby',
      'ai-summary-legacy-notice'
    )
    toggle.focus()
    expect(toggle).toHaveFocus()
    expect(
      screen.queryByRole('button', { name: 'Save changes' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /Reset to defaults/ })
    ).not.toBeInTheDocument()
  })

  it('shows legacy warning and reset (no save) when the team has its own settings', async () => {
    const user = userEvent.setup()
    mockUseAuth.mockReturnValue({
      user: {
        id: 'user-1',
        organizations: [
          { id: 'org-1', name: 'Acme', permissions: ['org.settings.update'] },
        ],
      },
    })
    service.getAISummarySettings
      .mockResolvedValueOnce(teamSettings)
      .mockResolvedValueOnce(instanceSettings)
    service.resetAISummarySettings.mockResolvedValue(undefined)
    renderCard()

    expect(await screen.findByText('Legacy (team)')).toBeInTheDocument()
    expect(screen.getByTestId('team-legacy-warning')).toBeInTheDocument()
    expect(
      screen.getByRole('link', {
        name: /Manage in organization AI summary settings/i,
      })
    ).toHaveAttribute('href', '/organization/settings/ai-summary')
    expect(
      screen.queryByRole('button', { name: 'Save changes' })
    ).not.toBeInTheDocument()
    expect(
      screen.getByText(/Reset would restore the instance defaults: off/)
    ).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: /Reset to defaults/ }))

    expect(
      await screen.findByText('Using instance defaults')
    ).toBeInTheDocument()
    expect(service.resetAISummarySettings).toHaveBeenCalledWith('team-1')
    expect(screen.queryByTestId('team-legacy-warning')).not.toBeInTheDocument()
    expect(screen.getByTestId('team-managed-by-org-notice')).toBeInTheDocument()
  })

  it('surfaces a failed reset', async () => {
    const user = userEvent.setup()
    service.getAISummarySettings.mockResolvedValue(teamSettings)
    service.resetAISummarySettings.mockRejectedValue(new Error('reset boom'))
    renderCard()

    await user.click(
      await screen.findByRole('button', { name: /Reset to defaults/ })
    )
    expect(await screen.findByText('reset boom')).toBeInTheDocument()
  })

  it('hides reset for members while keeping fields readable', async () => {
    service.getAISummarySettings.mockResolvedValue(teamSettings)
    renderCard(member)

    expect(await screen.findByText('Legacy (team)')).toBeInTheDocument()
    expect(screen.getByLabelText('Style')).toHaveAttribute(
      'aria-disabled',
      'true'
    )
    expect(screen.getByLabelText('Results to read')).toHaveAttribute('readonly')
    expect(screen.getByRole('switch')).toHaveAttribute('aria-disabled', 'true')
    expect(
      screen.queryByRole('button', { name: 'Save changes' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /Reset to defaults/ })
    ).not.toBeInTheDocument()
  })

  it('explains the provider prerequisite instead of rendering inputs', async () => {
    service.getAISummarySettings.mockResolvedValue({
      ...instanceSettings,
      available: false,
    })
    renderCard()

    expect(
      await screen.findByTestId('ai-summary-unavailable')
    ).toHaveTextContent('AI Summary needs a model provider')
    expect(screen.queryByLabelText('Results to read')).not.toBeInTheDocument()
  })

  it('re-fetches when reloadKey bumps and routes load failure to error handler', async () => {
    service.getAISummarySettings
      .mockResolvedValueOnce({ ...instanceSettings, available: false })
      .mockResolvedValueOnce(instanceSettings)
    const { rerender } = renderCard()

    await screen.findByTestId('ai-summary-unavailable')
    rerender(
      <MemoryRouter>
        <AiSummarySettings team={admin} providers={[provider]} reloadKey={1} />
      </MemoryRouter>
    )
    expect(await screen.findByLabelText('Results to read')).toBeInTheDocument()

    const failure = new Error('load boom')
    service.getAISummarySettings.mockRejectedValueOnce(failure)
    renderCard(admin, 2)
    await waitFor(() => {
      expect(mockHandleError).toHaveBeenCalledWith(
        failure,
        'Failed to load AI Summary settings'
      )
    })
  })
})
