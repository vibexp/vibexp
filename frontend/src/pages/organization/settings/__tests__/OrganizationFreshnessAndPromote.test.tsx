import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { organization } from '@/pages/organization/__tests__/fixtures'
import { OrganizationFreshness } from '@/pages/organization/settings/OrganizationFreshness'
import type { FreshnessRuleView } from '@/services/freshnessSettingsApi'

import { OrganizationLegacyDefinitionsCard } from '../definitions/OrganizationLegacyDefinitionsCard'

const freshnessApi = vi.hoisted(() => ({
  getSettings: vi.fn(),
  updateSettings: vi.fn(),
  resetSettings: vi.fn(),
  getRules: vi.fn(),
  createRule: vi.fn(),
  updateRule: vi.fn(),
  deleteRule: vi.fn(),
}))

const teamFreshnessApi = vi.hoisted(() => ({
  getRules: vi.fn(),
}))

const orgTeamsService = vi.hoisted(() => ({
  list: vi.fn(),
}))

const orgProjectsService = vi.hoisted(() => ({
  list: vi.fn(),
}))

const migrationService = vi.hoisted(() => ({
  getTeamUsage: vi.fn(),
  copyFreshnessRulesFromTeam: vi.fn(),
  previewPromoteStatus: vi.fn(),
  promoteStatus: vi.fn(),
  previewPromoteType: vi.fn(),
  promoteType: vi.fn(),
}))

vi.mock('@/services/freshnessSettingsApi', () => ({
  organizationFreshnessSettingsApi: () => freshnessApi,
  teamFreshnessSettingsApi: () => teamFreshnessApi,
}))

vi.mock('@/pages/organization/organizationTeamsService', () => ({
  organizationTeamsService: orgTeamsService,
}))

vi.mock('@/pages/organization/projects/organizationProjectsService', () => ({
  organizationProjectsService: orgProjectsService,
}))

vi.mock('@/services/organizationDefinitionsAndFreshnessService', () => ({
  organizationDefinitionsAndFreshnessService: migrationService,
}))

vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const org = organization({
  id: 'org-1',
  permissions: ['org.settings.update'],
})

const defaultSettings = {
  source: 'instance' as const,
  interval_seconds: 86400,
  reversibility_enabled: true,
  defaults: { interval_seconds: 86400, reversibility_enabled: true },
}

const sampleRules: FreshnessRuleView[] = [
  {
    id: 'rule-all',
    team_id: null,
    team_name: null,
    project_id: null,
    project_name: null,
    resource_types: ['artifact'],
    mediums: [],
    threshold_days: 90,
    enabled: true,
  },
  {
    id: 'rule-team',
    team_id: 'team-1',
    team_name: 'Platform',
    project_id: null,
    project_name: null,
    resource_types: ['prompt'],
    mediums: ['mcp'],
    threshold_days: 30,
    enabled: true,
  },
  {
    id: 'rule-proj',
    team_id: 'team-1',
    team_name: 'Platform',
    project_id: 'proj-1',
    project_name: 'Core API',
    resource_types: ['blueprint'],
    mediums: ['web'],
    threshold_days: 60,
    enabled: true,
  },
]

beforeEach(() => {
  vi.clearAllMocks()
  freshnessApi.getSettings.mockResolvedValue(defaultSettings)
  freshnessApi.getRules.mockResolvedValue({
    rules: sampleRules,
    organization_rules: [],
  })
  orgTeamsService.list.mockResolvedValue({
    teams: [
      { id: 'team-1', name: 'Platform' },
      { id: 'team-2', name: 'Design' },
    ],
  })
  orgProjectsService.list.mockResolvedValue({
    projects: [
      {
        id: 'proj-1',
        team: { id: 'team-1', name: 'Platform' },
        name: 'Core API',
      },
      {
        id: 'proj-2',
        team: { id: 'team-2', name: 'Design' },
        name: 'Brand Kit',
      },
    ],
  })
  migrationService.getTeamUsage.mockResolvedValue({
    nothing_left_to_move: false,
    freshness: {
      organization_has_value: false,
      switched: false,
      nothing_left_to_move: false,
      teams: [
        {
          team_id: 'team-1',
          team_name: 'Platform',
          in_use: true,
          item_count: 1,
        },
      ],
      private_workspaces_count: 0,
    },
    statuses: {
      organization_has_value: false,
      nothing_left_to_move: false,
      teams: [],
      private_workspaces_count: 0,
    },
    artifact_types: {
      organization_has_value: false,
      nothing_left_to_move: false,
      teams: [],
      private_workspaces_count: 0,
    },
  })
})

describe('OrganizationFreshness targets & copy rules (#2002)', () => {
  it('lists each rule target and creates/edits rules for all teams, one team, and one project', async () => {
    freshnessApi.createRule.mockResolvedValue({})
    freshnessApi.updateRule.mockResolvedValue({})

    const user = userEvent.setup()
    render(<OrganizationFreshness organization={org} />)

    const targets = await screen.findAllByTestId('freshness-rule-target')
    expect(targets.map(el => el.textContent)).toEqual([
      'All teams',
      'Team: Platform',
      'Platform / Core API',
    ])

    // Create a project-targeted rule
    await user.click(screen.getByTestId('create-rule-button'))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByLabelText('Artifacts'))
    await user.selectOptions(
      within(dialog).getByTestId('rule-target-scope-select'),
      'project'
    )
    await user.selectOptions(
      within(dialog).getByTestId('rule-target-team-select'),
      'team-2'
    )
    await user.selectOptions(
      within(dialog).getByTestId('rule-target-project-select'),
      'proj-2'
    )
    await user.click(within(dialog).getByTestId('submit-rule-button'))

    await waitFor(() => {
      expect(freshnessApi.createRule).toHaveBeenCalledWith(
        expect.objectContaining({
          team_id: 'team-2',
          project_id: 'proj-2',
          resource_types: ['artifact'],
        })
      )
    })

    // Edit the team-targeted rule into an all-teams rule
    const editButtons = screen.getAllByRole('button', { name: 'Edit rule' })
    await user.click(editButtons[1])
    const editDialog = await screen.findByRole('dialog')
    expect(
      within(editDialog).getByTestId('rule-target-scope-select')
    ).toHaveValue('team')
    await user.selectOptions(
      within(editDialog).getByTestId('rule-target-scope-select'),
      'all_teams'
    )
    await user.click(within(editDialog).getByTestId('submit-rule-button'))

    await waitFor(() => {
      expect(freshnessApi.updateRule).toHaveBeenCalledWith(
        'rule-team',
        expect.objectContaining({
          team_id: null,
          project_id: null,
        })
      )
    })
  })

  it('copies a team rules with "this team only" preselected', async () => {
    teamFreshnessApi.getRules.mockResolvedValue({
      rules: [
        {
          id: 'team-r-1',
          project_id: null,
          resource_types: ['artifact'],
          mediums: [],
          threshold_days: 45,
          enabled: true,
        },
      ],
      organization_rules: [],
    })
    migrationService.copyFreshnessRulesFromTeam.mockResolvedValue({
      rules: [{ id: 'org-r-1' }],
    })

    const user = userEvent.setup()
    render(<OrganizationFreshness organization={org} />)

    await user.click(await screen.findByTestId('copy-freshness-rules-button'))
    const dialog = await screen.findByTestId('copy-freshness-rules-dialog')

    // "This team only" (source_team) is preselected by default.
    expect(
      within(dialog).getByRole('radio', { name: /This team only/i })
    ).toBeChecked()
    expect(
      await within(dialog).findByText(/scoped to this team/i)
    ).toBeInTheDocument()

    await user.click(within(dialog).getByRole('button', { name: 'Copy rules' }))

    await waitFor(() => {
      expect(migrationService.copyFreshnessRulesFromTeam).toHaveBeenCalledWith(
        'org-1',
        {
          source_team_id: 'team-1',
          whole_team_target: 'source_team',
        }
      )
    })
  })
})

describe('OrganizationLegacyDefinitionsCard (#2002)', () => {
  it('lists legacy statuses with usage, previews name conflicts, promotes, and disappears when empty', async () => {
    const onPromoted = vi.fn()
    migrationService.getTeamUsage
      .mockResolvedValueOnce({
        statuses: {
          organization_has_value: false,
          nothing_left_to_move: false,
          teams: [
            {
              team_id: 'team-1',
              team_name: 'Platform',
              definition_count: 1,
              resource_count: 4,
              definitions: [
                {
                  id: 'st-1',
                  resource_type: 'prompt',
                  slug: 'needs-review',
                  name: 'Needs Review',
                  resource_count: 4,
                },
              ],
            },
            {
              team_id: 'team-2',
              team_name: 'Design',
              definition_count: 1,
              resource_count: 3,
              definitions: [
                {
                  id: 'st-2',
                  resource_type: 'prompt',
                  slug: 'needs-review',
                  name: 'In Review',
                  resource_count: 3,
                },
              ],
            },
          ],
          private_workspaces_count: 0,
        },
        artifact_types: {
          organization_has_value: false,
          nothing_left_to_move: true,
          teams: [],
          private_workspaces_count: 0,
        },
      })
      .mockResolvedValueOnce({
        statuses: {
          organization_has_value: true,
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
      })

    migrationService.previewPromoteStatus.mockResolvedValue({
      resource_type: 'prompt',
      slug: 'needs-review',
      suggested_name: 'Needs Review',
      has_name_conflict: true,
      distinct_names: ['Needs Review', 'In Review'],
      total_resource_count: 7,
      affected_teams: [
        {
          team_id: 'team-1',
          team_name: 'Platform',
          definition_id: 'st-1',
          current_name: 'Needs Review',
          resource_count: 4,
        },
        {
          team_id: 'team-2',
          team_name: 'Design',
          definition_id: 'st-2',
          current_name: 'In Review',
          resource_count: 3,
        },
      ],
    })
    migrationService.promoteStatus.mockResolvedValue({
      promoted_teams_count: 2,
      affected_resource_count: 7,
    })

    const user = userEvent.setup()
    render(
      <OrganizationLegacyDefinitionsCard
        organization={org}
        kind="status"
        onPromoted={onPromoted}
      />
    )

    const card = await screen.findByTestId('legacy-team-status-list')
    expect(card).toHaveTextContent('Needs Review / In Review')
    expect(card).toHaveTextContent('Teams: Platform, Design · 7 resource(s)')
    expect(card).toHaveTextContent('Names differ')

    await user.click(
      within(card).getByRole('button', { name: 'Promote to organization' })
    )

    const dialog = await screen.findByTestId('promote-definition-dialog')
    expect(
      await within(dialog).findByTestId('promote-name-conflict-warning')
    ).toHaveTextContent(/Needs Review, In Review/i)
    expect(dialog).toHaveTextContent('2 affected team(s) · 7 resource(s)')

    const confirmBtn = within(dialog).getByRole('button', {
      name: 'Promote to organization',
    })
    expect(confirmBtn).toBeDisabled()

    await user.click(
      within(dialog).getByRole('button', { name: /Use “Needs Review”/i })
    )
    expect(confirmBtn).toBeEnabled()
    await user.click(confirmBtn)

    await waitFor(() => {
      expect(migrationService.promoteStatus).toHaveBeenCalledWith('org-1', {
        resource_type: 'prompt',
        slug: 'needs-review',
        name: 'Needs Review',
      })
    })
    expect(onPromoted).toHaveBeenCalledTimes(1)

    // Legacy list disappears when empty.
    await waitFor(() => {
      expect(
        screen.queryByTestId('legacy-team-status-list')
      ).not.toBeInTheDocument()
    })
  })

  it('renders nothing when there are no legacy artifact types', async () => {
    migrationService.getTeamUsage.mockResolvedValue({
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
    })

    render(
      <OrganizationLegacyDefinitionsCard
        organization={org}
        kind="artifact_type"
        onPromoted={vi.fn()}
      />
    )

    await waitFor(() => {
      expect(migrationService.getTeamUsage).toHaveBeenCalledWith('org-1')
    })
    expect(
      screen.queryByTestId('legacy-team-artifact_type-list')
    ).not.toBeInTheDocument()
  })
})
