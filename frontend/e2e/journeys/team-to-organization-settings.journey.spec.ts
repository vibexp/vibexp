import { type BrowserContext, expect, type Page, test } from '@playwright/test'

import { ADMIN_EMAIL, ADMIN_NAME } from '../features/admin/admin-emails'
import { devLogin } from '../fixtures/auth'
import {
  deleteTestOrganization,
  e2eStackAvailable,
  restoreOrganizationOverridePolicy,
  seedLegacyMigrationTeam,
} from '../helpers/e2eDatabase'

/**
 * End-to-end migration journey: from team settings to organization settings
 * (issue #2004, ship gate for epic #1993).
 *
 *   a shared team seeded in Postgres has its own model provider, search
 *   settings, freshness rule, and custom artifact status
 *     -> the team settings pages show them as legacy and read-only, and they
 *        still work (AI summary runs on the team provider, search uses the
 *        team half-life, and the legacy status is selectable on an artifact)
 *     -> a team admin without an organization role cannot copy or switch
 *     -> an organization admin sees the overview notice, copies the model
 *        provider and search settings, copies the freshness rule, and promotes
 *        the custom status
 *     -> the admin switches each setting over; the notice is gone at the end,
 *        and both the team and a second shared team use the organization's
 *        values
 *     -> a private workspace uses the organization's values too, without GitHub
 *
 * ## Isolation
 *
 * Creates its own temporary organization via the instance-admin API and removes
 * it in `afterAll` via `deleteTestOrganization`. Listed in `INSTANCE_JOURNEYS`
 * so the temporary second organization never overlaps with single-org specs.
 */

const HAS_E2E_STACK = e2eStackAvailable()
const PROVIDER_BASE_URL =
  process.env.E2E_LLM_PROVIDER_URL ?? 'http://llm-test-provider:9002/v1'
const MODEL = 'e2e-stub-model'
const SUMMARY_TEXT = 'E2E stub summary of the matching documents'
const UI_TIMEOUT = 20_000

const stamp = Date.now()
const worker = process.env.TEST_WORKER_INDEX ?? '0'

interface ProviderView {
  id: string
  name: string
  inherited?: boolean
}

interface SearchSettingsView {
  source: string
  rank_half_life_days: number
}

interface FreshnessRulesView {
  source: string
  rules: { id: string; threshold_days: number }[]
  organization_rules: { id: string; threshold_days: number }[]
}

interface StatusView {
  id: string
  slug: string
  name: string
  is_system: boolean
}

interface TeamUsageView {
  nothing_left_to_move: boolean
}

async function api<T>(
  page: Page,
  method: 'GET' | 'POST' | 'PUT' | 'DELETE',
  url: string,
  data?: unknown
): Promise<T> {
  const response = await page.request.fetch(url, { method, data })
  const body = await response.text()
  expect(
    response.ok(),
    `${method} ${url}: ${String(response.status())} ${body}`
  ).toBe(true)
  return (body ? JSON.parse(body) : undefined) as T
}

test.describe.serial('Team settings to organization settings journey', () => {
  test.describe.configure({ timeout: 180_000 })

  test.skip(
    !HAS_E2E_STACK && !process.env.CI,
    'needs the docker e2e stack (make e2e): legacy team settings are seeded in SQL'
  )

  let instanceAdminCtx: BrowserContext
  let orgAdminCtx: BrowserContext
  let teamAdminCtx: BrowserContext
  let instanceAdmin: Page
  let orgAdmin: Page
  let teamAdmin: Page

  let orgId = ''
  let orgSlug = ''
  let teamAId = ''
  let teamAName = ''
  let teamBId = ''
  let teamBName = ''
  let privateWorkspaceId = ''
  let projectAId = ''
  let artifactSlug = ''
  let providerName = ''
  let statusSlug = ''
  let statusName = ''
  const SEARCH_HALF_LIFE = 77
  const FRESHNESS_DAYS = 45

  test.beforeAll(async ({ browser }, testInfo) => {
    const run = `${worker}-${String(stamp)}-${String(testInfo.retry)}`
    orgSlug = `mig-e2e-${run}`.toLowerCase()
    teamAName = `Legacy Team ${run}`
    teamBName = `Second Team ${run}`
    providerName = `Legacy Provider ${run}`
    statusSlug = `legacy-qa-${run}`.toLowerCase().slice(0, 48)
    statusName = `Legacy QA ${run}`.slice(0, 48)

    const orgAdminEmail = `mig-org-admin-${run}@vibexp.test`
    const orgAdminName = `Org Admin ${run}`
    const teamAdminEmail = `mig-team-admin-${run}@vibexp.test`
    const teamAdminName = `Team Admin ${run}`

    // 1. Instance admin creates an isolated organization and invites its owner.
    instanceAdminCtx = await browser.newContext({
      viewport: { width: 1920, height: 1080 },
    })
    instanceAdmin = await instanceAdminCtx.newPage()
    await devLogin(instanceAdmin, ADMIN_EMAIL, ADMIN_NAME)

    const createdOrg = await api<{
      organization: { id: string }
      owner_invitation: { token: string }
    }>(instanceAdmin, 'POST', '/api/v1/admin/organizations', {
      name: `Migration Journey Org ${run}`,
      slug: orgSlug,
      owner_email: orgAdminEmail,
    })
    orgId = createdOrg.organization.id

    // 2. Org admin signs in, accepts the owner invitation, and enters the org.
    orgAdminCtx = await browser.newContext({
      viewport: { width: 1920, height: 1080 },
    })
    orgAdmin = await orgAdminCtx.newPage()
    await devLogin(orgAdmin, orgAdminEmail, orgAdminName)
    await api(
      orgAdmin,
      'POST',
      `/api/v1/invitations/${encodeURIComponent(createdOrg.owner_invitation.token)}/accept`
    )
    await devLogin(orgAdmin, orgAdminEmail, orgAdminName, {
      organizationId: orgId,
    })

    // Discover orgAdmin's private workspace in this organization.
    const { teams: initialTeams } = await api<{
      teams: { id: string; is_personal?: boolean }[]
    }>(orgAdmin, 'GET', `/api/v1/teams?organization_id=${orgId}`)
    const privateTeam = initialTeams.find(t => t.is_personal === true)
    expect(
      privateTeam,
      'expected org owner to have a private workspace in the new organization'
    ).toBeTruthy()
    privateWorkspaceId = (privateTeam as { id: string }).id

    // Create Team A (legacy source) and Team B (clean second team).
    const teamARes = await api<{ id?: string; team?: { id?: string } }>(
      orgAdmin,
      'POST',
      '/api/v1/teams',
      {
        name: teamAName,
        description: 'Team with seeded legacy settings',
        organization_id: orgId,
      }
    )
    teamAId = (teamARes.team?.id ?? teamARes.id) as string
    expect(teamAId).toBeTruthy()

    const teamBRes = await api<{ id?: string; team?: { id?: string } }>(
      orgAdmin,
      'POST',
      '/api/v1/teams',
      {
        name: teamBName,
        description: 'Second team without legacy settings',
        organization_id: orgId,
      }
    )
    teamBId = (teamBRes.team?.id ?? teamBRes.id) as string
    expect(teamBId).toBeTruthy()

    // Create a project and artifact in Team A so search, AI summary, and status
    // editing can be verified while legacy settings are active.
    const projectA = await api<{ id: string }>(
      orgAdmin,
      'POST',
      `/api/v1/${teamAId}/projects`,
      { name: `Legacy Project ${run}`, slug: `legacy-proj-${run}` }
    )
    projectAId = projectA.id

    const artifact = await api<{ slug: string }>(
      orgAdmin,
      'POST',
      `/api/v1/${teamAId}/artifacts`,
      {
        project_id: projectAId,
        slug: `legacy-guide-${run}`,
        title: `Legacy Guide ${run}`,
        content: 'Runbook covering car maintenance and inspection steps.',
      }
    )
    artifactSlug = artifact.slug

    // Invite a team admin who has NO organization admin/owner role (org member).
    await api(orgAdmin, 'POST', `/api/v1/organizations/${orgId}/invitations`, {
      emails: [teamAdminEmail],
      role: 'member',
      team_assignments: [{ team_id: teamAId, role: 'admin' }],
    })

    teamAdminCtx = await browser.newContext({
      viewport: { width: 1920, height: 1080 },
    })
    teamAdmin = await teamAdminCtx.newPage()
    await devLogin(teamAdmin, teamAdminEmail, teamAdminName)
    const { invitations: pending } = await api<{
      invitations: { token: string }[]
    }>(teamAdmin, 'GET', '/api/v1/invitations/pending')
    expect(pending.length).toBeGreaterThan(0)
    await api(
      teamAdmin,
      'POST',
      `/api/v1/invitations/${encodeURIComponent(pending[0].token)}/accept`
    )
    await devLogin(teamAdmin, teamAdminEmail, teamAdminName, {
      organizationId: orgId,
    })

    // Simulate a pre-upgrade organization (new orgs default to all overrides off
    // after #1994) and seed Team A's legacy settings directly in Postgres.
    restoreOrganizationOverridePolicy(orgId, {
      model_providers: true,
      search: true,
      ai_summary: true,
      email: true,
      github: true,
      freshness: true,
    })
    seedLegacyMigrationTeam(teamAId, {
      modelProviderName: providerName,
      providerBaseUrl: PROVIDER_BASE_URL,
      providerModel: MODEL,
      apiKey: 'e2e-legacy-team-key',
      searchHalfLifeDays: SEARCH_HALF_LIFE,
      freshnessThresholdDays: FRESHNESS_DAYS,
      statusSlug,
      statusName,
    })
  })

  test.afterAll(async () => {
    try {
      if (HAS_E2E_STACK && orgId) {
        deleteTestOrganization(orgId)
      }
    } finally {
      for (const ctx of [teamAdminCtx, orgAdminCtx, instanceAdminCtx]) {
        await ctx?.close()
      }
    }
  })

  test('1. team pages show legacy settings as read-only and they still work', async () => {
    // Model providers: legacy notice, provider visible, no Add provider button.
    await teamAdmin.goto(`/teams/${teamAId}/settings/model-providers`)
    await expect(
      teamAdmin.getByTestId('team-legacy-warning').first()
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(
      teamAdmin.getByText(providerName, { exact: true })
    ).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await expect(
      teamAdmin.getByRole('button', { name: 'Add provider' })
    ).toHaveCount(0)

    // Search settings: legacy notice, half-life = 77 read-only, no Save button.
    await teamAdmin.goto(`/teams/${teamAId}/settings/search`)
    await expect(teamAdmin.getByTestId('team-legacy-warning')).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await teamAdmin.getByRole('button', { name: /Advanced/ }).click()
    const halfLifeInput = teamAdmin.getByLabel('Half-life (days)', {
      exact: true,
    })
    await expect(halfLifeInput).toHaveValue(String(SEARCH_HALF_LIFE))
    await expect(halfLifeInput).toHaveAttribute('readonly', '')
    await expect(
      teamAdmin.getByRole('button', { name: 'Save changes' })
    ).toHaveCount(0)

    // Freshness: legacy notice, seeded 45-day rule visible, no New rule button.
    await teamAdmin.goto(`/teams/${teamAId}/settings/freshness`)
    await expect(teamAdmin.getByTestId('team-legacy-warning')).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await expect(
      teamAdmin.getByText(new RegExp(`${String(FRESHNESS_DAYS)} days`))
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(teamAdmin.getByTestId('create-rule-button')).toHaveCount(0)

    // Statuses: legacy notice, legacy custom status listed, no create button.
    await teamAdmin.goto(`/teams/${teamAId}/settings/statuses`)
    await teamAdmin.getByRole('tab', { name: 'Artifacts', exact: true }).click()
    await expect(teamAdmin.getByTestId('team-legacy-warning')).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await expect(
      teamAdmin.getByTestId('status-item').filter({ hasText: statusSlug })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(teamAdmin.getByTestId('create-status-button')).toHaveCount(0)

    // Verify legacy settings STILL WORK before migration:
    // (a) search resolves Team A's own 77-day half-life and freshness resolves team rules
    const teamSearch = await api<SearchSettingsView>(
      teamAdmin,
      'GET',
      `/api/v1/${teamAId}/settings/search`
    )
    expect(teamSearch.source).toBe('team')
    expect(teamSearch.rank_half_life_days).toBe(SEARCH_HALF_LIFE)

    const teamFreshness = await api<FreshnessRulesView>(
      teamAdmin,
      'GET',
      `/api/v1/${teamAId}/freshness/rules`
    )
    expect(teamFreshness.source).toBe('team')
    expect(
      teamFreshness.rules.some(r => r.threshold_days === FRESHNESS_DAYS)
    ).toBe(true)

    // (b) AI summary works using Team A's legacy model provider
    await teamAdmin.addInitScript(tid => {
      localStorage.setItem('vx_current_team_id', tid)
    }, teamAId)
    await teamAdmin.goto('/search?q=maintenance')
    await expect(
      teamAdmin.getByRole('button', { name: 'AI Summary', exact: true })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await teamAdmin
      .getByRole('button', { name: 'AI Summary', exact: true })
      .click()
    await expect(teamAdmin.getByText(SUMMARY_TEXT)).toBeVisible({
      timeout: UI_TIMEOUT,
    })

    // (c) legacy custom status is selectable on Team A's artifact
    await teamAdmin.goto(`/artifacts/${projectAId}/${artifactSlug}`)
    await teamAdmin.getByTestId('edit-artifact-button').click()
    await teamAdmin.getByTestId('artifact-status-select').click()
    await teamAdmin
      .getByRole('option', { name: statusName, exact: true })
      .click()
    await teamAdmin.getByRole('button', { name: 'Save changes' }).click()
    await expect(teamAdmin.getByTestId('resource-header-meta')).toContainText(
      statusName,
      { timeout: UI_TIMEOUT }
    )
  })

  test('2. team admin without an organization role cannot copy or switch', async () => {
    const base = `/api/v1/organizations/${orgId}/settings`
    const usageRes = await teamAdmin.request.get(`${base}/team-usage`)
    expect(usageRes.status()).toBe(403)

    const copyProviderRes = await teamAdmin.request.post(
      `${base}/model-providers/copy-from-team`,
      { data: { source_team_id: teamAId } }
    )
    expect(copyProviderRes.status()).toBe(403)

    const copySearchRes = await teamAdmin.request.post(
      `${base}/search/copy-from-team`,
      { data: { source_team_id: teamAId } }
    )
    expect(copySearchRes.status()).toBe(403)

    const copyFreshnessRes = await teamAdmin.request.post(
      `${base}/freshness/rules/copy-from-team`,
      {
        data: {
          source_team_id: teamAId,
          whole_team_target: 'source_team',
        },
      }
    )
    expect(copyFreshnessRes.status()).toBe(403)

    const promoteStatusRes = await teamAdmin.request.post(
      `${base}/statuses/promote`,
      {
        data: {
          resource_type: 'artifact',
          slug: statusSlug,
          name: statusName,
        },
      }
    )
    expect(promoteStatusRes.status()).toBe(403)

    const switchRes = await teamAdmin.request.put(`${base}/overrides`, {
      data: {
        model_providers: false,
        search: true,
        ai_summary: true,
        email: true,
        github: true,
        freshness: true,
      },
    })
    expect(switchRes.status()).toBe(403)

    await teamAdmin.goto('/organization/settings')
    await expect(
      teamAdmin.getByRole('heading', { level: 1, name: 'Page not found' })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(
      teamAdmin.getByTestId('organization-migration-overview-notice')
    ).toHaveCount(0)
  })

  test('3. organization admin sees the notice, copies settings and rule, and promotes status', async () => {
    // Overview notice lists the legacy groups and Team A.
    await orgAdmin.goto('/organization/settings')
    const notice = orgAdmin.getByTestId(
      'organization-migration-overview-notice'
    )
    await expect(notice).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(notice).toContainText(teamAName)

    // Copy model provider from Team A.
    await orgAdmin.goto('/organization/settings/model-providers')
    const mpBanner = orgAdmin.getByTestId(
      'organization-migration-banner-model_providers'
    )
    await expect(mpBanner).toBeVisible({ timeout: UI_TIMEOUT })
    await mpBanner.getByRole('button', { name: /Copy from a team/i }).click()
    const mpDialog = orgAdmin.getByTestId('copy-from-team-to-org-dialog')
    await expect(mpDialog).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(mpDialog).toContainText(providerName)
    await mpDialog.getByRole('button', { name: 'Confirm copy' }).click()
    await expect(mpDialog).toBeHidden({ timeout: UI_TIMEOUT })
    await expect(orgAdmin.getByText(providerName, { exact: true })).toBeVisible(
      {
        timeout: UI_TIMEOUT,
      }
    )

    // Copy search settings from Team A.
    await orgAdmin.goto('/organization/settings/search')
    const searchBanner = orgAdmin.getByTestId(
      'organization-migration-banner-search'
    )
    await expect(searchBanner).toBeVisible({ timeout: UI_TIMEOUT })
    await searchBanner
      .getByRole('button', { name: /Copy from a team/i })
      .click()
    const searchDialog = orgAdmin.getByTestId('copy-from-team-to-org-dialog')
    await expect(searchDialog).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(searchDialog).toContainText(String(SEARCH_HALF_LIFE))
    await searchDialog.getByRole('button', { name: 'Confirm copy' }).click()
    await expect(searchDialog).toBeHidden({ timeout: UI_TIMEOUT })
    await orgAdmin.getByRole('button', { name: /Advanced/ }).click()
    await expect(
      orgAdmin.getByLabel('Half-life (days)', { exact: true })
    ).toHaveValue(String(SEARCH_HALF_LIFE), { timeout: UI_TIMEOUT })

    // Copy freshness rule from Team A ("This team only" preselected, then widen to "All teams"
    // so both Team A and Team B inherit it after the switch).
    await orgAdmin.goto('/organization/settings/freshness')
    await orgAdmin.getByTestId('copy-freshness-rules-button').click()
    const copyRulesDialog = orgAdmin.getByTestId('copy-freshness-rules-dialog')
    await expect(copyRulesDialog).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(
      copyRulesDialog.getByRole('radio', { name: /This team only/i })
    ).toBeChecked()
    await copyRulesDialog.getByRole('radio', { name: /All teams/i }).click()
    await copyRulesDialog.getByRole('button', { name: 'Copy rules' }).click()
    await expect(copyRulesDialog).toBeHidden({ timeout: UI_TIMEOUT })
    await expect(
      orgAdmin.getByTestId('freshness-rule-target').first()
    ).toHaveText('All teams', { timeout: UI_TIMEOUT })

    // Promote legacy custom status from Team A to the organization.
    await orgAdmin.goto('/organization/settings/statuses')
    const legacyCard = orgAdmin.getByTestId('legacy-team-status-list')
    await expect(legacyCard).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(legacyCard).toContainText(statusSlug)
    await legacyCard
      .getByRole('button', { name: 'Promote to organization' })
      .click()
    const promoteDialog = orgAdmin.getByTestId('promote-definition-dialog')
    await expect(promoteDialog).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(promoteDialog).toContainText(teamAName)
    await promoteDialog
      .getByRole('button', { name: 'Promote to organization' })
      .click()
    await expect(promoteDialog).toBeHidden({ timeout: UI_TIMEOUT })
    await expect(orgAdmin.getByTestId('legacy-team-status-list')).toHaveCount(
      0,
      { timeout: UI_TIMEOUT }
    )

    await orgAdmin.getByRole('tab', { name: 'Artifacts', exact: true }).click()
    await expect(
      orgAdmin.getByTestId('status-item').filter({ hasText: statusSlug })
    ).toHaveCount(1, { timeout: UI_TIMEOUT })
  })

  test('4. admin switches; both teams use organization values and the notice is gone', async () => {
    const switchGroup = async (
      path: string,
      group: 'model_providers' | 'search' | 'freshness'
    ) => {
      await orgAdmin.goto(`/organization/settings/${path}`)
      const banner = orgAdmin.getByTestId(
        `organization-migration-banner-${group}`
      )
      await expect(banner).toBeVisible({ timeout: UI_TIMEOUT })
      await banner
        .getByRole('button', {
          name: 'Use organization settings for all teams',
        })
        .click()
      const dialog = orgAdmin.getByTestId('switch-to-organization-dialog')
      await expect(dialog).toBeVisible({ timeout: UI_TIMEOUT })
      await dialog
        .getByRole('button', {
          name: 'Use organization settings for all teams',
        })
        .click()
      await expect(dialog).toBeHidden({ timeout: UI_TIMEOUT })
      await expect(banner).toHaveCount(0, { timeout: UI_TIMEOUT })
    }

    await switchGroup('model-providers', 'model_providers')
    await switchGroup('search', 'search')
    await switchGroup('freshness', 'freshness')

    // Notice is gone on the organization settings overview and switched flags are false.
    const policy = await api<Record<string, boolean>>(
      orgAdmin,
      'GET',
      `/api/v1/organizations/${orgId}/settings/overrides`
    )
    expect(policy.model_providers).toBe(false)
    expect(policy.search).toBe(false)
    expect(policy.freshness).toBe(false)

    const usage = await api<TeamUsageView>(
      orgAdmin,
      'GET',
      `/api/v1/organizations/${orgId}/settings/team-usage`
    )
    expect(usage.nothing_left_to_move).toBe(true)

    const usageLoaded = orgAdmin.waitForResponse(
      r =>
        r
          .url()
          .includes(`/api/v1/organizations/${orgId}/settings/team-usage`) &&
        r.request().method() === 'GET' &&
        r.ok()
    )
    await orgAdmin.goto('/organization/settings')
    await usageLoaded
    await expect(
      orgAdmin.getByRole('heading', { level: 1, name: 'Organization settings' })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(
      orgAdmin.getByTestId('organization-migration-overview-notice')
    ).toHaveCount(0)

    // Both Team A and Team B now resolve the organization's values.
    for (const tid of [teamAId, teamBId]) {
      const search = await api<SearchSettingsView>(
        orgAdmin,
        'GET',
        `/api/v1/${tid}/settings/search`
      )
      expect(search.source).toBe('organization')
      expect(search.rank_half_life_days).toBe(SEARCH_HALF_LIFE)

      const providers = await api<ProviderView[]>(
        orgAdmin,
        'GET',
        `/api/v1/${tid}/model-providers`
      )
      expect(
        providers.some(p => p.name === providerName && p.inherited === true)
      ).toBe(true)

      const freshness = await api<FreshnessRulesView>(
        orgAdmin,
        'GET',
        `/api/v1/${tid}/freshness/rules`
      )
      expect(freshness.source).toBe('organization')
      expect(
        freshness.organization_rules.some(
          r => r.threshold_days === FRESHNESS_DAYS
        )
      ).toBe(true)

      const { statuses } = await api<{ statuses: StatusView[] }>(
        orgAdmin,
        'GET',
        `/api/v1/${tid}/statuses?resource_type=artifact`
      )
      expect(statuses.some(s => s.slug === statusSlug)).toBe(true)
    }

    // Team A's UI now shows "From organization" on Search and "Managed by your organization"
    // (not the legacy-in-use warning) on Model Providers.
    await teamAdmin.goto(`/teams/${teamAId}/settings/search`)
    await expect(teamAdmin.getByText('From organization')).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await teamAdmin.goto(`/teams/${teamAId}/settings/model-providers`)
    await expect(
      teamAdmin.getByTestId('team-managed-by-org-notice').first()
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(teamAdmin.getByTestId('team-legacy-warning')).toHaveCount(0)
  })

  test('5. private workspace uses organization values too, without GitHub', async () => {
    // Private workspace inherits search, model provider, and promoted status.
    const search = await api<SearchSettingsView>(
      orgAdmin,
      'GET',
      `/api/v1/${privateWorkspaceId}/settings/search`
    )
    expect(search.source).toBe('organization')
    expect(search.rank_half_life_days).toBe(SEARCH_HALF_LIFE)

    const providers = await api<ProviderView[]>(
      orgAdmin,
      'GET',
      `/api/v1/${privateWorkspaceId}/model-providers`
    )
    expect(
      providers.some(p => p.name === providerName && p.inherited === true)
    ).toBe(true)

    const { statuses } = await api<{ statuses: StatusView[] }>(
      orgAdmin,
      'GET',
      `/api/v1/${privateWorkspaceId}/statuses?resource_type=artifact`
    )
    expect(statuses.some(s => s.slug === statusSlug)).toBe(true)

    const freshness = await api<FreshnessRulesView>(
      orgAdmin,
      'GET',
      `/api/v1/${privateWorkspaceId}/freshness/rules`
    )
    expect(freshness.source).toBe('organization')
    expect(
      freshness.organization_rules.some(
        r => r.threshold_days === FRESHNESS_DAYS
      )
    ).toBe(true)

    // Switch GitHub to organization-only and verify the private workspace has
    // no GitHub integration (private workspaces never inherit the org App).
    const currentPolicy = await api<Record<string, boolean>>(
      orgAdmin,
      'GET',
      `/api/v1/organizations/${orgId}/settings/overrides`
    )
    await api(
      orgAdmin,
      'PUT',
      `/api/v1/organizations/${orgId}/settings/overrides`,
      { ...currentPolicy, github: false }
    )

    await orgAdmin.goto(
      `/teams/${privateWorkspaceId}/settings/integrations/github`
    )
    await expect(
      orgAdmin.getByText(/private workspace never uses the organization/i)
    ).toBeVisible({ timeout: UI_TIMEOUT })
  })
})
