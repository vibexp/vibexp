import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { Mocked } from 'vitest'

import { toast } from '@/lib/toast'
import { aiSummarySettingsService } from '@/services/aiSummarySettingsService'
import type { ModelProviderResponse } from '@/services/modelProviderService'
import { modelProviderService } from '@/services/modelProviderService'
import { teamOverridePolicyService } from '@/services/teamOverridePolicyService'
import type { Team } from '@/services/teamService'

import { ModelProviders } from './ModelProviders'

const mockUseTeam = vi.hoisted(() => vi.fn())
vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => mockUseTeam(),
}))

// Stable handleError reference (like the real useCallback-backed hook) so
// loadProviders isn't recreated every render — an unstable one loops the mount
// effect and remounts the section under test.
vi.mock('@/hooks/useErrorHandler', () => {
  const handleError = vi.fn()
  return { useErrorHandler: () => ({ handleError }) }
})

vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: 'user-1' } }),
}))

vi.mock('@/services/modelProviderService', async () => ({
  ...(await vi.importActual('@/services/modelProviderService')),
  modelProviderService: {
    getModelProviders: vi.fn(),
    deleteModelProvider: vi.fn(),
  },
}))

vi.mock('@/services/teamOverridePolicyService', () => ({
  teamOverridePolicyService: {
    get: vi.fn().mockResolvedValue({ model_providers: true }),
  },
}))

vi.mock('@/services/aiSummarySettingsService', () => ({
  aiSummarySettingsService: {
    getAISummarySettings: vi.fn(),
    updateAISummarySettings: vi.fn(),
    resetAISummarySettings: vi.fn(),
  },
}))

const service = modelProviderService as Mocked<typeof modelProviderService>
const aiSummaryService = aiSummarySettingsService as Mocked<
  typeof aiSummarySettingsService
>
const mockedToast = toast as Mocked<typeof toast>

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

// The team TeamScopeLayout resolved from the URL. Module-stable so a fresh
// identity per render cannot loop an effect keyed on it.
const urlTeam = {
  id: 'team-1',
  name: 'Team',
  permissions: ['team.update'],
} as unknown as Team

const renderPage = (team: Team = urlTeam) =>
  render(<ModelProviders team={team} />)

beforeEach(() => {
  vi.clearAllMocks()
  mockUseTeam.mockReturnValue({
    currentTeam: urlTeam,
    teams: [urlTeam],
  })
  service.getModelProviders.mockResolvedValue([provider])
  const aiSummaryDefaults = {
    enabled: false,
    model_provider_id: null,
    top_n: 5,
    style: 'balanced' as const,
    max_output_tokens: 800,
  }
  aiSummaryService.getAISummarySettings.mockResolvedValue({
    source: 'instance',
    values: aiSummaryDefaults,
    instance_defaults: aiSummaryDefaults,
    organization_defaults: null,
    team_override_allowed: true,
    max_top_n: 10,
    max_output_tokens_ceiling: 4096,
    available: true,
  })
  service.deleteModelProvider.mockResolvedValue(undefined)
})

describe('ModelProviders', () => {
  it('lists a team’s providers with name, model, and the API-key badge', async () => {
    renderPage()

    expect(await screen.findByText('OpenAI')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o-mini')).toBeInTheDocument()
    expect(screen.getByText('Default')).toBeInTheDocument()
    expect(screen.getByText('Set')).toBeInTheDocument()
    expect(service.getModelProviders).toHaveBeenCalledWith('team-1')
  })

  it('offers no change to a provider the team inherits', async () => {
    service.getModelProviders.mockResolvedValue([
      { ...provider, inherited: true, organization_id: 'org-1' },
    ])
    renderPage()

    expect(await screen.findByText('From organization')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull()
  })

  it('renders the empty state when there are no providers', async () => {
    service.getModelProviders.mockResolvedValue([])

    renderPage()

    expect(
      await screen.findByText('No model providers yet')
    ).toBeInTheDocument()
  })

  it('deletes a provider after confirmation and refetches', async () => {
    const user = userEvent.setup()
    renderPage()

    await screen.findByText('OpenAI')
    // The row action is the only "Delete" button until the confirm dialog opens.
    await user.click(screen.getByRole('button', { name: 'Delete' }))

    // Confirm dialog appears; confirm the delete from within it (the row button
    // and the confirm button share the "Delete" name).
    const dialog = await screen.findByRole('alertdialog')
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))

    await waitFor(() => {
      expect(service.deleteModelProvider).toHaveBeenCalledWith(
        'team-1',
        'provider-1'
      )
    })
    expect(mockedToast.success).toHaveBeenCalledWith('Provider deleted')
    // Mount fetch + post-delete refetch.
    await waitFor(() => {
      expect(service.getModelProviders).toHaveBeenCalledTimes(2)
    })
    // The AI Summary card re-reads `available` after the provider change.
    await waitFor(() => {
      expect(aiSummaryService.getAISummarySettings).toHaveBeenCalledTimes(2)
    })
  })

  it('offers no copy from another team', async () => {
    renderPage()

    await screen.findByText('OpenAI')
    expect(screen.queryByRole('button', { name: /copy/i })).toBeNull()
  })

  it('announces an unreadable override policy in a native <output> status region', async () => {
    vi.mocked(teamOverridePolicyService.get).mockRejectedValueOnce(
      new Error('boom')
    )
    renderPage()

    const status = await screen.findByRole('status')
    expect(status).toHaveTextContent(
      'Could not check whether your organization lets this team use its own providers'
    )
    // #2024 (Sonar S6819): the native element carries the role, not an attribute.
    expect(status.tagName).toBe('OUTPUT')
    expect(status).not.toHaveAttribute('role')
    expect(status).toHaveClass('block', 'text-muted-foreground', 'text-sm')
  })

  it('mounts the AI Summary card for the URL team', async () => {
    renderPage()

    expect(await screen.findByTestId('ai-summary-settings')).toBeInTheDocument()
    expect(aiSummaryService.getAISummarySettings).toHaveBeenCalledWith('team-1')
  })
})

// ---------------------------------------------------------------------------
// #584 — cold deep-link: act on the URL's team, never the ambient one
// ---------------------------------------------------------------------------
// React fires child effects before parent effects, so on a cold deep-link to
// /teams/B/... this page's load effect runs BEFORE TeamScopeLayout's
// setCurrentTeam sync and the ambient team is still A. These tests pin that the
// page reads the team from its prop by driving the two apart.

describe('cold deep-link (#584)', () => {
  const urlTeamB = {
    id: 'team-b',
    name: 'Team B',
    permissions: ['team.update'],
  } as unknown as Team

  it('fetches the URL team, never the ambient one', async () => {
    mockUseTeam.mockReturnValue({
      currentTeam: { id: 'team-a', name: 'Team A' },
      teams: [urlTeamB],
    })

    renderPage(urlTeamB)

    await waitFor(() => {
      expect(service.getModelProviders).toHaveBeenCalledWith('team-b')
    })
    expect(service.getModelProviders).not.toHaveBeenCalledWith('team-a')
  })

  it('deletes against the URL team', async () => {
    mockUseTeam.mockReturnValue({
      currentTeam: { id: 'team-a', name: 'Team A' },
      teams: [urlTeamB],
    })
    const user = userEvent.setup()

    renderPage(urlTeamB)
    await screen.findByText('OpenAI')

    // Same two-step selection as the existing delete test: the row action is
    // the only "Delete" button until the confirm dialog opens.
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog')
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))

    await waitFor(() => {
      expect(service.deleteModelProvider).toHaveBeenCalledWith(
        'team-b',
        'provider-1'
      )
    })
  })
})
