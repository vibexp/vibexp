import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import type { TeamSearchSettings } from '@/services/searchSettingsService'
import type { Team } from '@/services/teamService'

const mockUseTeam = vi.hoisted(() => vi.fn())
const mockUseAuth = vi.hoisted(() => vi.fn())

vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => mockUseAuth(),
}))

vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => mockUseTeam(),
}))

vi.mock('@/services/searchSettingsService', () => ({
  searchSettingsService: {
    getSearchSettings: vi.fn(),
    updateSearchSettings: vi.fn(),
    resetSearchSettings: vi.fn(),
  },
}))

import { searchSettingsService } from '@/services/searchSettingsService'

import { detectPreset } from '../searchRankingPresets'
import { SearchSettings } from '../SearchSettings'

const mockedService = vi.mocked(searchSettingsService)

const BALANCED = {
  recency_ranking_enabled: true,
  rank_weight_relevance: 0.5,
  rank_weight_created: 0.3,
  rank_weight_updated: 0.2,
  rank_half_life_days: 90,
}

const FAVOR_RECENT = {
  recency_ranking_enabled: true,
  rank_weight_relevance: 0.3,
  rank_weight_created: 0.4,
  rank_weight_updated: 0.3,
  rank_half_life_days: 30,
}

const settings = (
  overrides: Partial<TeamSearchSettings> = {}
): TeamSearchSettings => ({
  source: 'instance',
  ...BALANCED,
  instance_defaults: BALANCED,
  organization_defaults: null,
  team_override_allowed: true,
  rank_candidate_cap: 200,
  ...overrides,
})

const adminTeam = {
  currentTeam: {
    id: 'team-1',
    name: 'Test Team',
    permissions: ['team.settings.update'],
  },
  teams: [{ id: 'team-1', name: 'Test Team' }],
  isLoading: false,
  setCurrentTeam: vi.fn(),
  refreshTeams: vi.fn() as () => Promise<void>,
}

const memberTeam = {
  ...adminTeam,
  currentTeam: {
    id: 'team-1',
    name: 'Test Team',
    permissions: ['resource.create'],
  },
}

const asTeam = (ctx: typeof adminTeam) => ctx.currentTeam as unknown as Team

const renderPage = (team: Team = asTeam(adminTeam)) =>
  render(
    <MemoryRouter>
      <SearchSettings team={team} />
    </MemoryRouter>
  )

const openAdvanced = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(screen.getByRole('button', { name: /advanced/i }))
}

beforeEach(() => {
  vi.clearAllMocks()
  mockUseTeam.mockReturnValue(adminTeam)
  mockUseAuth.mockReturnValue({ user: { id: 'user-1', organizations: [] } })
  mockedService.getSearchSettings.mockResolvedValue(settings())
})

describe('detectPreset', () => {
  it('maps each preset back from its exact values', () => {
    expect(detectPreset(BALANCED)).toBe('balanced')
    expect(detectPreset(FAVOR_RECENT)).toBe('favor-recent')
  })

  it('reads recency-off as Relevance only whatever the weights are', () => {
    expect(
      detectPreset({ ...FAVOR_RECENT, recency_ranking_enabled: false })
    ).toBe('relevance-only')
  })

  it('falls back to Custom for off-preset values and tolerates float drift', () => {
    expect(detectPreset({ ...BALANCED, rank_half_life_days: 45 })).toBe(
      'custom'
    )
    expect(detectPreset({ ...BALANCED, rank_weight_created: 0.1 + 0.2 })).toBe(
      'balanced'
    )
  })
})

describe('SearchSettings (read-only legacy #2003)', () => {
  it('renders inherited settings disabled and focusable with managed-by-org notice and no save button', async () => {
    const user = userEvent.setup()
    renderPage()

    expect(
      await screen.findByText('Using instance defaults')
    ).toBeInTheDocument()
    expect(screen.getByTestId('team-managed-by-org-notice')).toBeInTheDocument()
    expect(screen.queryByTestId('team-legacy-warning')).not.toBeInTheDocument()

    const profile = screen.getByRole('group', { name: 'Ranking profile' })
    expect(profile).toHaveAttribute('aria-disabled', 'true')
    expect(profile).toHaveAttribute('aria-describedby', 'search-legacy-notice')
    const balancedRadio = within(profile).getByRole('radio', {
      name: /balanced/i,
    })
    const relevanceRadio = within(profile).getByRole('radio', {
      name: /relevance only/i,
    })
    expect(balancedRadio).toBeChecked()
    expect(balancedRadio).toHaveAttribute('aria-disabled', 'true')
    // Keyboard users can focus read-only controls without mutating them.
    balancedRadio.focus()
    expect(balancedRadio).toHaveFocus()
    await user.click(relevanceRadio)
    expect(balancedRadio).toBeChecked()
    expect(
      screen.queryByRole('button', { name: /save changes/i })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /reset to defaults/i })
    ).not.toBeInTheDocument()

    await openAdvanced(user)
    const halfLife = screen.getByLabelText(/half-life \(days\)/i)
    expect(halfLife).toHaveAttribute('readonly')
    expect(halfLife).toHaveAttribute('aria-disabled', 'true')
    expect(halfLife).toHaveAttribute('aria-describedby', 'search-legacy-notice')
    halfLife.focus()
    expect(halfLife).toHaveFocus()
  })

  it('shows legacy warning with org link and allows resetting own profile (no save)', async () => {
    const user = userEvent.setup()
    mockUseAuth.mockReturnValue({
      user: {
        id: 'user-1',
        organizations: [
          { id: 'org-1', name: 'Acme', permissions: ['org.settings.update'] },
        ],
      },
    })
    mockedService.getSearchSettings
      .mockResolvedValueOnce(settings({ source: 'team', ...FAVOR_RECENT }))
      .mockResolvedValueOnce(settings())
    mockedService.resetSearchSettings.mockResolvedValue(undefined)

    renderPage()

    expect(await screen.findByText('Legacy (team)')).toBeInTheDocument()
    expect(screen.getByTestId('team-legacy-warning')).toBeInTheDocument()
    expect(
      screen.getByRole('link', {
        name: /Manage in organization search settings/i,
      })
    ).toHaveAttribute('href', '/organization/settings/search')
    expect(
      screen.queryByRole('button', { name: /save changes/i })
    ).not.toBeInTheDocument()
    expect(screen.getByText(/half-life 90d/)).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: /reset to defaults/i }))

    await waitFor(() => {
      expect(mockedService.resetSearchSettings).toHaveBeenCalledWith('team-1')
    })
    expect(
      await screen.findByText('Reset to the instance defaults.')
    ).toBeInTheDocument()
    expect(screen.getByText('Using instance defaults')).toBeInTheDocument()
    expect(screen.queryByTestId('team-legacy-warning')).not.toBeInTheDocument()
  })

  it('keeps the Advanced disclosure open across a reset', async () => {
    const user = userEvent.setup()
    mockedService.getSearchSettings
      .mockResolvedValueOnce(settings({ source: 'team', ...FAVOR_RECENT }))
      .mockImplementationOnce(
        () =>
          new Promise(resolve => {
            setTimeout(() => {
              resolve(settings())
            }, 20)
          })
      )
    mockedService.resetSearchSettings.mockResolvedValue(undefined)

    renderPage()
    await waitFor(() => {
      expect(screen.getByRole('radio', { name: /favor recent/i })).toBeChecked()
    })
    await openAdvanced(user)
    expect(screen.getByLabelText(/half-life \(days\)/i)).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: /reset to defaults/i }))
    expect(
      await screen.findByText('Reset to the instance defaults.')
    ).toBeInTheDocument()
    expect(screen.getByLabelText(/half-life \(days\)/i)).toHaveValue(90)
  })

  it('does not claim a successful reset when the refetch fails', async () => {
    const user = userEvent.setup()
    mockedService.getSearchSettings
      .mockResolvedValueOnce(settings({ source: 'team', ...FAVOR_RECENT }))
      .mockRejectedValueOnce(new Error('Failed to load search settings'))
    mockedService.resetSearchSettings.mockResolvedValue(undefined)

    renderPage()
    await user.click(
      await screen.findByRole('button', { name: /reset to defaults/i })
    )

    expect(
      await screen.findByText('Failed to load search settings')
    ).toBeInTheDocument()
    expect(
      screen.queryByText('Reset to the instance defaults.')
    ).not.toBeInTheDocument()
  })

  it('shows Custom as selected for off-preset values and renders candidate cap note', async () => {
    const user = userEvent.setup()
    mockedService.getSearchSettings.mockResolvedValue(
      settings({
        source: 'team',
        rank_half_life_days: 45,
        rank_candidate_cap: 350,
      })
    )

    renderPage()
    expect(await screen.findByRole('radio', { name: /custom/i })).toBeChecked()
    await openAdvanced(user)
    expect(
      screen.getByText(/re-ranks the top 350 matches/i)
    ).toBeInTheDocument()
  })

  it('gates reset on URL team permissions and hides it for members', async () => {
    mockedService.getSearchSettings.mockResolvedValue(
      settings({ source: 'team', ...FAVOR_RECENT })
    )
    renderPage(asTeam(memberTeam))

    expect(await screen.findByText('Legacy (team)')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /reset to defaults/i })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /save changes/i })
    ).not.toBeInTheDocument()
    expect(
      screen.getByText(/Ask an organization owner or admin/i)
    ).toBeInTheDocument()
  })

  it('reports a failed load and loads for the URL team (#584)', async () => {
    const urlTeamB = {
      id: 'team-b',
      name: 'Team B',
      permissions: ['team.settings.update'],
    } as unknown as Team
    mockedService.getSearchSettings.mockRejectedValueOnce(
      new Error('Failed to load search settings')
    )

    renderPage(urlTeamB)
    expect(
      await screen.findByText('Failed to load search settings')
    ).toBeInTheDocument()
    expect(mockedService.getSearchSettings).toHaveBeenCalledWith('team-b')
  })
})
