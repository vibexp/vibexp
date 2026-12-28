import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { organization } from '@/pages/organization/__tests__/fixtures'
import type {
  OrganizationSettingGroupUsage,
  OrganizationSettingsTeamUsage,
} from '@/services/organizationSettingsMigrationService'

import { OrganizationMigrationOverviewNotice } from '../OrganizationMigrationOverviewNotice'
import { OrganizationSettingMigrationBanner } from '../OrganizationSettingMigrationBanner'

const migrationService = vi.hoisted(() => ({
  getTeamUsage: vi.fn(),
  copySearchFromTeam: vi.fn(),
  copyAiSummaryFromTeam: vi.fn(),
  copyFreshnessDefaultsFromTeam: vi.fn(),
  copyModelProvidersFromTeam: vi.fn(),
  copyEmailProviderFromTeam: vi.fn(),
  getGitHubMigrationPreview: vi.fn(),
  moveGitHubAppFromTeam: vi.fn(),
}))

const overrideService = vi.hoisted(() => ({
  get: vi.fn(),
  setGroup: vi.fn(),
}))

const teamSearchGet = vi.hoisted(() => vi.fn())
const teamAiSummaryGet = vi.hoisted(() => vi.fn())
const teamFreshnessGet = vi.hoisted(() => vi.fn())
const teamEmailGet = vi.hoisted(() => vi.fn())
const teamModelProvidersList = vi.hoisted(() => vi.fn())
const orgModelProvidersList = vi.hoisted(() => vi.fn())

vi.mock('@/services/organizationSettingsMigrationService', () => ({
  organizationSettingsMigrationService: migrationService,
}))

vi.mock('@/services/organizationOverridePolicyService', () => ({
  organizationOverridePolicyService: overrideService,
}))

vi.mock('@/services/searchSettingsApi', () => ({
  teamSearchSettingsApi: () => ({ get: teamSearchGet }),
}))

vi.mock('@/services/aiSummarySettingsApi', () => ({
  teamAISummarySettingsApi: () => ({ get: teamAiSummaryGet }),
}))

vi.mock('@/services/freshnessSettingsApi', () => ({
  teamFreshnessSettingsApi: () => ({ getSettings: teamFreshnessGet }),
}))

vi.mock('@/services/emailProviderApi', () => ({
  teamEmailProviderApi: () => ({ get: teamEmailGet }),
}))

vi.mock('@/services/modelProviderApi', () => ({
  teamModelProviderApi: () => ({ list: teamModelProvidersList }),
  organizationModelProviderApi: () => ({ list: orgModelProvidersList }),
}))

vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

function emptyGroup(
  overrides: Partial<OrganizationSettingGroupUsage> = {}
): OrganizationSettingGroupUsage {
  return {
    organization_has_value: false,
    switched: false,
    nothing_left_to_move: true,
    teams: [],
    private_workspaces_count: 0,
    ...overrides,
  }
}

function makeUsage(
  overrides: Partial<OrganizationSettingsTeamUsage> = {}
): OrganizationSettingsTeamUsage {
  return {
    nothing_left_to_move: false,
    model_providers: emptyGroup(),
    search: emptyGroup(),
    ai_summary: emptyGroup(),
    email: emptyGroup(),
    github: emptyGroup(),
    freshness: emptyGroup(),
    statuses: {
      organization_has_value: false,
      nothing_left_to_move: true,
      teams: [],
      private_workspaces_count: 0,
    },
    artifact_types: {
      organization_has_value: false,
      nothing_left_to_move: true,
      teams: [],
      private_workspaces_count: 0,
    },
    ...overrides,
  }
}

const adminOrg = organization({
  id: 'org-1',
  role: 'member',
  permissions: ['org.settings.update'],
})

const noPermOwnerOrg = organization({
  id: 'org-1',
  role: 'owner',
  permissions: ['org.team.manage'],
})

beforeEach(() => {
  vi.clearAllMocks()
})

describe('OrganizationMigrationOverviewNotice (#2001)', () => {
  it('lists teams and private workspace count only, and links to affected pages', async () => {
    migrationService.getTeamUsage.mockResolvedValue(
      makeUsage({
        search: emptyGroup({
          nothing_left_to_move: false,
          teams: [
            {
              team_id: 'team-1',
              team_name: 'Platform',
              in_use: true,
              item_count: 1,
            },
          ],
          private_workspaces_count: 2,
        }),
        github: emptyGroup({
          nothing_left_to_move: false,
          teams: [
            {
              team_id: 'team-2',
              team_name: 'Core',
              in_use: true,
              item_count: 1,
            },
          ],
          private_workspaces_count: 1,
        }),
      })
    )

    render(
      <MemoryRouter>
        <OrganizationMigrationOverviewNotice organization={adminOrg} />
      </MemoryRouter>
    )

    const notice = await screen.findByTestId(
      'organization-migration-overview-notice'
    )
    expect(notice).toHaveTextContent(/stop being used in a later release/i)
    expect(notice).toHaveTextContent('Platform')
    expect(notice).toHaveTextContent('2 private workspaces')
    expect(notice).toHaveTextContent('Core')
    expect(notice).toHaveTextContent('1 private workspace')
    expect(
      within(notice).getByRole('link', { name: 'Search settings' })
    ).toHaveAttribute('href', '/organization/settings/search')
    expect(
      within(notice).getByRole('link', { name: 'GitHub App' })
    ).toHaveAttribute('href', '/organization/settings/github')
  })

  it('disappears once nothing is left to move', async () => {
    migrationService.getTeamUsage.mockResolvedValue(
      makeUsage({ nothing_left_to_move: true })
    )

    render(
      <MemoryRouter>
        <OrganizationMigrationOverviewNotice organization={adminOrg} />
      </MemoryRouter>
    )

    await waitFor(() => {
      expect(migrationService.getTeamUsage).toHaveBeenCalledWith('org-1')
    })
    expect(
      screen.queryByTestId('organization-migration-overview-notice')
    ).not.toBeInTheDocument()
  })

  it('never renders without org.settings.update even when role is owner', () => {
    migrationService.getTeamUsage.mockResolvedValue(
      makeUsage({
        search: emptyGroup({
          nothing_left_to_move: false,
          teams: [
            {
              team_id: 'team-1',
              team_name: 'Platform',
              in_use: true,
              item_count: 1,
            },
          ],
        }),
      })
    )

    render(
      <MemoryRouter>
        <OrganizationMigrationOverviewNotice organization={noPermOwnerOrg} />
      </MemoryRouter>
    )

    expect(migrationService.getTeamUsage).not.toHaveBeenCalled()
    expect(
      screen.queryByTestId('organization-migration-overview-notice')
    ).not.toBeInTheDocument()
  })
})

describe('OrganizationSettingMigrationBanner (#2001)', () => {
  it('previews and copies search settings, requiring explicit confirmation when replacing', async () => {
    const onMigrated = vi.fn()
    migrationService.getTeamUsage.mockResolvedValue(
      makeUsage({
        search: emptyGroup({
          organization_has_value: true,
          nothing_left_to_move: false,
          teams: [
            {
              team_id: 'team-1',
              team_name: 'Platform',
              in_use: true,
              item_count: 1,
            },
          ],
        }),
      })
    )
    teamSearchGet.mockResolvedValue({
      source: 'team',
      values: {
        recency_ranking_enabled: true,
        rank_weight_relevance: 0.7,
        rank_weight_created: 0.1,
        rank_weight_updated: 0.2,
        rank_half_life_days: 30,
      },
      instance_defaults: {
        recency_ranking_enabled: false,
        rank_weight_relevance: 1,
        rank_weight_created: 0,
        rank_weight_updated: 0,
        rank_half_life_days: 30,
      },
      rank_candidate_cap: 200,
    })
    migrationService.copySearchFromTeam.mockResolvedValue({})

    const user = userEvent.setup()
    render(
      <OrganizationSettingMigrationBanner
        organization={adminOrg}
        group="search"
        onMigrated={onMigrated}
      />
    )

    await user.click(
      await screen.findByRole('button', { name: 'Copy from a team' })
    )

    const dialog = await screen.findByTestId('copy-from-team-to-org-dialog')
    expect(
      await within(dialog).findByTestId('copy-preview-details')
    ).toHaveTextContent(/half-life 30 days/i)
    expect(dialog).toHaveTextContent(/Will replace existing organization/i)

    const confirmBtn = within(dialog).getByRole('button', {
      name: 'Confirm copy',
    })
    expect(confirmBtn).toBeDisabled()

    await user.click(
      within(dialog).getByLabelText(/Replace the organization's current value/i)
    )
    expect(confirmBtn).toBeEnabled()

    await user.click(confirmBtn)
    await waitFor(() => {
      expect(migrationService.copySearchFromTeam).toHaveBeenCalledWith(
        'org-1',
        'team-1',
        true
      )
    })
    expect(onMigrated).toHaveBeenCalledTimes(1)
  })

  it('warns that AI features stop when switching model providers without an organization default', async () => {
    const pendingModelProviders = makeUsage({
      model_providers: emptyGroup({
        organization_has_value: true,
        organization_has_default: false,
        switched: false,
        nothing_left_to_move: false,
        teams: [
          {
            team_id: 'team-1',
            team_name: 'Alpha',
            in_use: true,
            item_count: 2,
          },
        ],
        private_workspaces_count: 3,
      }),
    })
    migrationService.getTeamUsage
      .mockResolvedValueOnce(pendingModelProviders)
      .mockResolvedValueOnce(pendingModelProviders)
      .mockResolvedValueOnce(makeUsage({ nothing_left_to_move: true }))
    overrideService.setGroup.mockResolvedValue({})

    const user = userEvent.setup()
    render(
      <OrganizationSettingMigrationBanner
        organization={adminOrg}
        group="model_providers"
      />
    )

    const banner = await screen.findByTestId(
      'organization-migration-banner-model_providers'
    )
    expect(banner).toHaveTextContent('Alpha')
    expect(banner).toHaveTextContent('3 private workspaces')

    await user.click(
      within(banner).getByRole('button', {
        name: 'Use organization settings for all teams',
      })
    )

    const dialog = await screen.findByTestId('switch-to-organization-dialog')
    expect(
      within(dialog).getByTestId('switch-missing-value-warning')
    ).toHaveTextContent(/AI features.*will stop working/i)
    expect(dialog).toHaveTextContent('Alpha')
    expect(dialog).toHaveTextContent('3 private workspaces')

    await user.click(
      within(dialog).getByRole('button', {
        name: 'Use organization settings for all teams',
      })
    )
    await waitFor(() => {
      expect(overrideService.setGroup).toHaveBeenCalledWith(
        'org-1',
        'model_providers',
        false
      )
    })
    // Disappears once nothing is left to move.
    await waitFor(() => {
      expect(
        screen.queryByTestId('organization-migration-banner-model_providers')
      ).not.toBeInTheDocument()
    })
  })

  it('shows that every shared team gets access to the GitHub App repositories on switch', async () => {
    migrationService.getTeamUsage.mockResolvedValue(
      makeUsage({
        github: emptyGroup({
          organization_has_value: true,
          switched: false,
          nothing_left_to_move: false,
          teams: [
            {
              team_id: 'team-1',
              team_name: 'Alpha',
              in_use: true,
              item_count: 1,
            },
          ],
          private_workspaces_count: 1,
        }),
      })
    )
    migrationService.getGitHubMigrationPreview.mockResolvedValue({
      organization_has_app: true,
      app_slug: 'acme-org-app',
      installed: true,
      account_login: 'acme-gh',
      shared_teams_count: 4,
      repositories: [
        {
          id: 1,
          name: 'secret-repo',
          full_name: 'acme-gh/secret-repo',
          html_url: 'https://github.com/acme-gh/secret-repo',
          private: true,
        },
      ],
      repositories_unavailable: false,
      affected_projects: [],
    })

    const user = userEvent.setup()
    render(
      <OrganizationSettingMigrationBanner
        organization={adminOrg}
        group="github"
      />
    )

    await user.click(
      await screen.findByRole('button', {
        name: 'Use organization settings for all teams',
      })
    )

    const dialog = await screen.findByTestId('switch-to-organization-dialog')
    expect(
      await within(dialog).findByText(
        /Every shared team \(4\) gets access to the organization GitHub App's repositories/i
      )
    ).toBeInTheDocument()
    expect(dialog).toHaveTextContent('acme-gh/secret-repo')
    expect(dialog).toHaveTextContent('1 private workspace')
  })

  it('previews moving a team GitHub App and states every shared team gets repository access', async () => {
    const onMigrated = vi.fn()
    migrationService.getTeamUsage.mockResolvedValue(
      makeUsage({
        github: emptyGroup({
          organization_has_value: false,
          switched: false,
          nothing_left_to_move: false,
          teams: [
            {
              team_id: 'team-1',
              team_name: 'Alpha',
              in_use: true,
              item_count: 1,
            },
          ],
        }),
      })
    )
    migrationService.getGitHubMigrationPreview.mockResolvedValue({
      organization_has_app: false,
      app_slug: 'alpha-app',
      installed: true,
      account_login: 'alpha-gh',
      shared_teams_count: 3,
      repositories: [
        {
          id: 9,
          name: 'docs',
          full_name: 'alpha-gh/docs',
          html_url: 'https://github.com/alpha-gh/docs',
          private: false,
        },
      ],
      repositories_unavailable: false,
      affected_projects: [],
    })
    migrationService.moveGitHubAppFromTeam.mockResolvedValue({})

    const user = userEvent.setup()
    render(
      <OrganizationSettingMigrationBanner
        organization={adminOrg}
        group="github"
        onMigrated={onMigrated}
      />
    )

    await user.click(
      await screen.findByRole('button', { name: 'Move from a team' })
    )

    const dialog = await screen.findByTestId('copy-from-team-to-org-dialog')
    expect(
      await within(dialog).findByText(
        /Every shared team \(3\) gets access to this App's repositories/i
      )
    ).toBeInTheDocument()
    expect(dialog).toHaveTextContent('alpha-gh/docs')

    await user.click(
      within(dialog).getByRole('button', { name: 'Move GitHub App' })
    )
    await waitFor(() => {
      expect(migrationService.moveGitHubAppFromTeam).toHaveBeenCalledWith(
        'org-1',
        'team-1'
      )
    })
    expect(onMigrated).toHaveBeenCalledTimes(1)
  })

  it('blocks moving a team GitHub App when the organization already has one', async () => {
    migrationService.getTeamUsage.mockResolvedValue(
      makeUsage({
        github: emptyGroup({
          organization_has_value: true,
          switched: false,
          nothing_left_to_move: false,
          teams: [
            {
              team_id: 'team-1',
              team_name: 'Alpha',
              in_use: true,
              item_count: 1,
            },
          ],
        }),
      })
    )
    migrationService.getGitHubMigrationPreview.mockResolvedValue({
      organization_has_app: true,
      app_slug: 'alpha-app',
      installed: true,
      account_login: 'alpha-gh',
      shared_teams_count: 3,
      repositories: [],
      repositories_unavailable: false,
      affected_projects: [],
    })

    const user = userEvent.setup()
    render(
      <OrganizationSettingMigrationBanner
        organization={adminOrg}
        group="github"
      />
    )

    await user.click(
      await screen.findByRole('button', { name: 'Move from a team' })
    )

    const dialog = await screen.findByTestId('copy-from-team-to-org-dialog')
    expect(
      await within(dialog).findByTestId('github-move-remove-existing-warning')
    ).toHaveTextContent(/Remove the existing organization GitHub App/i)
    expect(
      within(dialog).getByRole('button', { name: 'Move GitHub App' })
    ).toBeDisabled()
  })

  it('keeps the shared-team repository-access statement on GitHub switch even if preview fails', async () => {
    migrationService.getTeamUsage.mockResolvedValue(
      makeUsage({
        github: emptyGroup({
          organization_has_value: true,
          switched: false,
          nothing_left_to_move: false,
          teams: [
            {
              team_id: 'team-1',
              team_name: 'Alpha',
              in_use: true,
              item_count: 1,
            },
          ],
        }),
      })
    )
    migrationService.getGitHubMigrationPreview.mockRejectedValue(
      new Error('GitHub unreachable')
    )

    const user = userEvent.setup()
    render(
      <OrganizationSettingMigrationBanner
        organization={adminOrg}
        group="github"
      />
    )

    await user.click(
      await screen.findByRole('button', {
        name: 'Use organization settings for all teams',
      })
    )

    const dialog = await screen.findByTestId('switch-to-organization-dialog')
    expect(
      await within(dialog).findByText(
        /Every shared team gets access to the organization GitHub App's repositories/i
      )
    ).toBeInTheDocument()
    expect(dialog).toHaveTextContent(/GitHub unreachable/i)
  })

  it('filters out inherited org providers and requires replace only for conflicting endpoints', async () => {
    migrationService.getTeamUsage.mockResolvedValue(
      makeUsage({
        model_providers: emptyGroup({
          organization_has_value: true,
          organization_has_default: true,
          switched: false,
          nothing_left_to_move: false,
          teams: [
            {
              team_id: 'team-1',
              team_name: 'Alpha',
              in_use: true,
              item_count: 1,
            },
          ],
        }),
      })
    )
    teamModelProvidersList.mockResolvedValue([
      {
        id: 'org-inherited-1',
        name: 'Shared Org Provider',
        provider_type: 'openai',
        base_url: 'https://api.openai.com/v1',
        model: 'gpt-4o',
        is_default: false,
        has_api_key: true,
        inherited: true,
      },
      {
        id: 'mp-1',
        name: 'Primary OpenAI',
        provider_type: 'openai',
        base_url: 'https://custom.example/v1',
        model: 'gpt-4o',
        is_default: true,
        has_api_key: true,
        inherited: false,
      },
    ])
    orgModelProvidersList.mockResolvedValue([
      {
        id: 'org-mp-1',
        name: 'Primary OpenAI',
        provider_type: 'openai',
        base_url: 'https://api.openai.com/v1',
        model: 'gpt-4o-mini',
        is_default: true,
        has_api_key: true,
      },
    ])
    migrationService.copyModelProvidersFromTeam.mockResolvedValue({
      copied: [],
      replaced: [{ id: 'org-mp-1' }],
      skipped: [],
    })

    const user = userEvent.setup()
    render(
      <OrganizationSettingMigrationBanner
        organization={adminOrg}
        group="model_providers"
      />
    )

    await user.click(
      await screen.findByRole('button', { name: 'Copy from a team' })
    )

    const dialog = await screen.findByTestId('copy-from-team-to-org-dialog')
    expect(
      await within(dialog).findByText('Primary OpenAI')
    ).toBeInTheDocument()
    expect(dialog).not.toHaveTextContent('Shared Org Provider')
    expect(dialog).toHaveTextContent(/Stored API key copied on server/i)
    expect(dialog).toHaveTextContent(
      /different endpoint settings \(Primary OpenAI\)/i
    )
    const confirmBtn = within(dialog).getByRole('button', {
      name: 'Confirm copy',
    })
    expect(confirmBtn).toBeDisabled()

    await user.click(
      within(dialog).getByLabelText(/Replace the organization's current value/i)
    )
    expect(confirmBtn).toBeEnabled()
    await user.click(confirmBtn)
    await waitFor(() => {
      expect(migrationService.copyModelProvidersFromTeam).toHaveBeenCalledWith(
        'org-1',
        'team-1',
        { replace: true }
      )
    })
  })

  it('previews and copies AI summary, freshness defaults, and email provider', async () => {
    const teamRow = {
      team_id: 'team-1',
      team_name: 'Alpha',
      in_use: true,
      item_count: 1,
    }
    teamAiSummaryGet.mockResolvedValue({
      source: 'team',
      values: {
        enabled: true,
        model_provider_id: null,
        style: 'concise',
        top_n: 4,
        max_output_tokens: 600,
      },
      instance_defaults: {
        enabled: false,
        model_provider_id: null,
        style: 'balanced',
        top_n: 5,
        max_output_tokens: 800,
      },
      available: true,
    })
    teamFreshnessGet.mockResolvedValue({
      source: 'team',
      interval_seconds: 86400,
      reversibility_enabled: true,
      defaults: { interval_seconds: 86400, reversibility_enabled: true },
    })
    teamEmailGet.mockResolvedValue({
      configured: true,
      source: 'team',
      provider_type: 'smtp',
      from_address: 'mail@alpha.test',
      effective_from_address: 'mail@alpha.test',
      has_credential: true,
    })
    migrationService.copyAiSummaryFromTeam.mockResolvedValue({
      provider_mapping: 'fell_back_to_default',
    })
    migrationService.copyFreshnessDefaultsFromTeam.mockResolvedValue({})
    migrationService.copyEmailProviderFromTeam.mockResolvedValue({})

    const user = userEvent.setup()

    // AI Summary
    migrationService.getTeamUsage.mockResolvedValue(
      makeUsage({
        ai_summary: emptyGroup({
          nothing_left_to_move: false,
          teams: [teamRow],
        }),
      })
    )
    const { unmount } = render(
      <OrganizationSettingMigrationBanner
        organization={adminOrg}
        group="ai_summary"
      />
    )
    await user.click(
      await screen.findByRole('button', { name: 'Copy from a team' })
    )
    let dialog = await screen.findByTestId('copy-from-team-to-org-dialog')
    expect(
      await within(dialog).findByTestId('copy-preview-details')
    ).toHaveTextContent(/concise/i)
    await user.click(
      within(dialog).getByRole('button', { name: 'Confirm copy' })
    )
    await waitFor(() => {
      expect(migrationService.copyAiSummaryFromTeam).toHaveBeenCalledWith(
        'org-1',
        'team-1',
        false
      )
    })
    unmount()

    // Freshness defaults
    migrationService.getTeamUsage.mockResolvedValue(
      makeUsage({
        freshness: emptyGroup({
          nothing_left_to_move: false,
          teams: [{ ...teamRow, has_settings: true }],
        }),
      })
    )
    const freshRender = render(
      <OrganizationSettingMigrationBanner
        organization={adminOrg}
        group="freshness"
      />
    )
    await user.click(
      await screen.findByRole('button', { name: 'Copy defaults from a team' })
    )
    dialog = await screen.findByTestId('copy-from-team-to-org-dialog')
    expect(
      await within(dialog).findByTestId('copy-preview-details')
    ).toHaveTextContent(/Daily/i)
    await user.click(
      within(dialog).getByRole('button', { name: 'Confirm copy' })
    )
    await waitFor(() => {
      expect(
        migrationService.copyFreshnessDefaultsFromTeam
      ).toHaveBeenCalledWith('org-1', 'team-1', false)
    })
    freshRender.unmount()

    // Email provider
    migrationService.getTeamUsage.mockResolvedValue(
      makeUsage({
        email: emptyGroup({
          nothing_left_to_move: false,
          teams: [teamRow],
        }),
      })
    )
    render(
      <OrganizationSettingMigrationBanner
        organization={adminOrg}
        group="email"
      />
    )
    await user.click(
      await screen.findByRole('button', { name: 'Copy from a team' })
    )
    dialog = await screen.findByTestId('copy-from-team-to-org-dialog')
    expect(
      await within(dialog).findByTestId('copy-preview-details')
    ).toHaveTextContent(/mail@alpha.test/i)
    await user.click(
      within(dialog).getByRole('button', { name: 'Confirm copy' })
    )
    await waitFor(() => {
      expect(migrationService.copyEmailProviderFromTeam).toHaveBeenCalledWith(
        'org-1',
        'team-1',
        false
      )
    })
  })

  it('never renders without org.settings.update even when role is owner', () => {
    render(
      <OrganizationSettingMigrationBanner
        organization={noPermOwnerOrg}
        group="search"
      />
    )
    expect(migrationService.getTeamUsage).not.toHaveBeenCalled()
    expect(
      screen.queryByTestId('organization-migration-banner-search')
    ).not.toBeInTheDocument()
  })
})
