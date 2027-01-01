import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import type {
  FreshnessRule,
  FreshnessRuleList,
  TeamFreshnessSettings,
} from '@/services/freshnessService'
import type { Team } from '@/services/teamService'

const mockUseTeam = vi.hoisted(() => vi.fn())
const mockUseAuth = vi.hoisted(() => vi.fn())

vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => mockUseAuth(),
}))

vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => mockUseTeam(),
}))

vi.mock('@/services/freshnessService', () => ({
  freshnessService: {
    getRules: vi.fn(),
    createRule: vi.fn(),
    updateRule: vi.fn(),
    deleteRule: vi.fn(),
    getSettings: vi.fn(),
    updateSettings: vi.fn(),
    resetSettings: vi.fn(),
  },
}))

vi.mock('@/services/projectService', () => ({
  projectService: { getProjects: vi.fn() },
}))

vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

import { freshnessService } from '@/services/freshnessService'
import { projectService } from '@/services/projectService'

import { FreshnessRulesTab } from '../FreshnessRulesTab'

const mockedFreshness = vi.mocked(freshnessService)
const mockedProjects = vi.mocked(projectService)

const settings = (
  overrides: Partial<TeamFreshnessSettings> = {}
): TeamFreshnessSettings => ({
  source: 'instance',
  interval_seconds: 86400,
  reversibility_enabled: true,
  defaults: { interval_seconds: 86400, reversibility_enabled: true },
  organization_defaults: null,
  team_override_allowed: true,
  ...overrides,
})

const rule = (overrides: Partial<FreshnessRule> = {}): FreshnessRule => ({
  id: 'rule-1',
  team_id: 'team-1',
  project_id: null,
  resource_types: ['artifact'],
  mediums: [],
  threshold_days: 90,
  enabled: true,
  created_at: '2026-08-01T00:00:00Z',
  updated_at: '2026-08-01T00:00:00Z',
  ...overrides,
})

const ruleList = (
  rules: FreshnessRule[],
  overrides: Partial<FreshnessRuleList> = {}
): FreshnessRuleList => ({
  rules,
  organization_rules: [],
  source: rules.length > 0 ? 'team' : 'instance',
  team_override_allowed: true,
  ...overrides,
})

const adminTeam = {
  currentTeam: {
    id: 'team-1',
    name: 'Test Team',
    access: 'member',
    permissions: ['team.settings.update', 'resource.create'],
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
    access: 'member',
    permissions: ['resource.create'],
  },
}

const asTeam = (ctx: typeof adminTeam) => ctx.currentTeam as unknown as Team

const renderPage = (team: Team = asTeam(adminTeam)) =>
  render(
    <MemoryRouter>
      <FreshnessRulesTab team={team} />
    </MemoryRouter>
  )

const waitForLoaded = async () => {
  await waitFor(() => {
    expect(screen.getByText('Evaluation')).toBeInTheDocument()
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  mockUseTeam.mockReturnValue(adminTeam)
  mockUseAuth.mockReturnValue({ user: { id: 'user-1', organizations: [] } })
  mockedFreshness.getSettings.mockResolvedValue(settings())
  mockedFreshness.getRules.mockResolvedValue(ruleList([]))
  mockedProjects.getProjects.mockResolvedValue({
    projects: [{ id: 'project-1', name: 'Marketing' }],
    total_count: 1,
    page: 1,
    per_page: 10,
    total_pages: 1,
  } as Awaited<ReturnType<typeof projectService.getProjects>>)
})

describe('FreshnessRulesTab (read-only legacy #2003)', () => {
  it('loads settings and rules read-only with managed-by-org notice when team has none', async () => {
    renderPage()
    await waitForLoaded()

    expect(mockedFreshness.getSettings).toHaveBeenCalledWith('team-1')
    expect(mockedFreshness.getRules).toHaveBeenCalledWith('team-1')
    expect(screen.getByText('Using instance defaults')).toBeInTheDocument()
    expect(screen.getByTestId('team-managed-by-org-notice')).toBeInTheDocument()
    expect(screen.queryByTestId('team-legacy-warning')).not.toBeInTheDocument()

    const fieldset = screen.getByRole('group', { name: 'Evaluation interval' })
    expect(fieldset).toHaveAttribute('aria-disabled', 'true')
    expect(fieldset).toHaveAttribute(
      'aria-describedby',
      'freshness-legacy-notice'
    )
    const toggle = screen.getByRole('switch')
    expect(toggle).toHaveAttribute('aria-disabled', 'true')
    expect(toggle).toHaveAttribute(
      'aria-describedby',
      'freshness-legacy-notice'
    )
    toggle.focus()
    expect(toggle).toHaveFocus()
    expect(
      screen.queryByRole('button', { name: /save evaluation settings/i })
    ).not.toBeInTheDocument()
    expect(screen.queryByTestId('create-rule-button')).not.toBeInTheDocument()
    expect(screen.getByText('No freshness rules')).toBeInTheDocument()
    expect(
      screen.getByText(/Nothing is flagged until your organization adds one/)
    ).toBeInTheDocument()
  })

  it('shows legacy warning, org link, delete rule (no create/edit), and reset evaluation', async () => {
    const user = userEvent.setup()
    mockUseAuth.mockReturnValue({
      user: {
        id: 'user-1',
        organizations: [
          { id: 'org-1', name: 'Acme', permissions: ['org.settings.update'] },
        ],
      },
    })
    mockedFreshness.getSettings
      .mockResolvedValueOnce(
        settings({ source: 'team', interval_seconds: 3600 })
      )
      .mockResolvedValueOnce(settings())
    mockedFreshness.getRules.mockResolvedValue(
      ruleList([rule({ project_id: 'project-1', threshold_days: 30 })])
    )
    mockedFreshness.resetSettings.mockResolvedValue(undefined)
    mockedFreshness.deleteRule.mockResolvedValue(undefined)

    renderPage()
    await waitForLoaded()

    expect(screen.getByText('Legacy (team)')).toBeInTheDocument()
    expect(screen.getByTestId('team-legacy-warning')).toBeInTheDocument()
    expect(
      screen.getByRole('link', {
        name: /Manage in organization freshness settings/i,
      })
    ).toHaveAttribute('href', '/organization/settings/freshness')
    expect(
      screen.getByText(
        'Artifacts in Marketing not accessed via any medium for 30 days'
      )
    ).toBeInTheDocument()

    expect(screen.queryByTestId('create-rule-button')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Edit rule' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /save evaluation settings/i })
    ).not.toBeInTheDocument()

    // Resetting team evaluation settings stays possible.
    await user.click(screen.getByRole('button', { name: /reset to defaults/i }))
    await waitFor(() => {
      expect(mockedFreshness.resetSettings).toHaveBeenCalledWith('team-1')
    })

    // Deleting a legacy team rule stays possible.
    await user.click(screen.getByRole('button', { name: 'Delete rule' }))
    const dialog = await screen.findByRole('alertdialog')
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    await waitFor(() => {
      expect(mockedFreshness.deleteRule).toHaveBeenCalledWith(
        'team-1',
        'rule-1'
      )
    })
  })

  it('marks disabled rules and degrades project names when project lookup fails', async () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => undefined)
    mockedProjects.getProjects.mockRejectedValueOnce(new Error('projects down'))
    mockedFreshness.getRules.mockResolvedValue(
      ruleList([rule({ project_id: 'project-1', enabled: false })])
    )
    renderPage()
    await waitForLoaded()

    expect(screen.getByText('Disabled')).toBeInTheDocument()
    expect(
      screen.getByText(
        'Artifacts in a project not accessed via any medium for 90 days'
      )
    ).toBeInTheDocument()
    spy.mockRestore()
  })

  it('hides delete and reset from members while keeping rules visible', async () => {
    mockedFreshness.getSettings.mockResolvedValue(
      settings({ source: 'team', interval_seconds: 3600 })
    )
    mockedFreshness.getRules.mockResolvedValue(ruleList([rule()]))
    renderPage(asTeam(memberTeam))
    await waitForLoaded()

    expect(screen.getByTestId('freshness-rule-row')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Delete rule' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /reset to defaults/i })
    ).not.toBeInTheDocument()
    expect(
      screen.getByText(/Ask an organization owner or admin/i)
    ).toBeInTheDocument()
  })

  it('skips reading projects for an organization admin without team content access (#1817)', async () => {
    const managerTeam = {
      id: 'team-1',
      name: 'Test Team',
      role: 'manager',
      access: 'manager',
      permissions: ['team.settings.update'],
    } as unknown as Team
    mockedFreshness.getRules.mockResolvedValue(ruleList([rule()]))
    renderPage(managerTeam)
    await waitForLoaded()

    expect(mockedProjects.getProjects).not.toHaveBeenCalled()
    expect(
      screen.getByRole('button', { name: 'Delete rule' })
    ).toBeInTheDocument()
  })
})
