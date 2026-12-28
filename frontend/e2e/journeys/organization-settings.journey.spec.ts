import {
  type Browser,
  type BrowserContext,
  expect,
  type Page,
  test,
} from '@playwright/test'

import { becomeOrganizationAdmin, devLogin } from '../fixtures/auth'
import {
  e2eStackAvailable,
  restoreOrganizationOverridePolicy,
} from '../helpers/e2eDatabase'
import { currentOrganization } from '../helpers/organization'

/**
 * Organization settings and what teams inherit from them (issue #1767, the
 * ship gate for epic #1727).
 *
 *   a team without any provider has keyword search and no AI summary
 *     -> an organization admin adds a model and an embedding provider
 *     -> the team, which has content already, is NOT switched by that; the
 *        admin switches it and the page follows the switch to the end
 *     -> the same search now finds what keyword search could not, and is
 *        summarised by the organization's model
 *     -> the organization's AI summary settings reach the team; with overrides
 *        off the team can only read them, with overrides on it can use its own
 *     -> an organization status is selectable on a resource of the team
 *
 * ## Telling semantic from keyword search
 *
 * The stack's `llm-test-provider` embeds "automobile" as "car". The team has a
 * document about a car and searches for the automobile: keyword search finds
 * nothing, so a result can only come from embeddings.
 *
 * ## Isolation
 *
 * All specs share the default organization, and its settings reach every team
 * at once, so this is an `instance-journeys` spec (one at a time). `beforeAll`
 * removes what a killed run of this journey left behind (recognised by PREFIX),
 * then refuses to start beside providers it did not create: their keys cannot
 * be read, so they could not be put back. `afterAll` removes everything this
 * run added and restores the AI summary settings and the override policy, pass
 * or fail, and checks it.
 * Only this journey's own team is switched, never all of them.
 */

const HAS_E2E_STACK = e2eStackAvailable()

/** Where the BACKEND (not the browser) reaches the stub. */
const PROVIDER_BASE_URL =
  process.env.E2E_LLM_PROVIDER_URL ?? 'http://llm-test-provider:9002/v1'
const MODEL = 'e2e-stub-model'
const EMBEDDING_MODEL = 'e2e-stub-embedding'

const PREFIX = 'Org journey'
const STATUS_SLUG_PREFIX = 'org-journey-'
const UI_TIMEOUT = 20_000

const SUMMARY_TEXT = 'E2E stub summary of the matching documents'
const CONFIGURE_HINT = 'Configure a model provider to enable AI Summary'

const stamp = Date.now()
const worker = process.env.TEST_WORKER_INDEX ?? '0'

type Policy = Record<string, boolean>
interface Named {
  id: string
  name: string
}
interface Provider extends Named {
  inherited?: boolean
}
interface Status extends Named {
  slug: string
  is_system: boolean
}
interface AiSummarySettings {
  source: 'organization' | 'instance'
  values: Record<string, unknown>
}
interface OrganizationState {
  policy: Policy
  aiSummary: AiSummarySettings
  modelProviders: Provider[]
  embeddingProvider: Provider | null
  statuses: Status[]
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

async function readOrganization(
  page: Page,
  settings: string
): Promise<OrganizationState> {
  const embedding = await page.request.get(`${settings}/embedding-provider`)
  if (!embedding.ok()) {
    expect(await embedding.text()).toContain('PROVIDER_NOT_FOUND')
  }
  const { statuses } = await api<{ statuses: Status[] }>(
    page,
    'GET',
    `${settings}/statuses?resource_type=artifact`
  )
  return {
    policy: await api<Policy>(page, 'GET', `${settings}/overrides`),
    aiSummary: await api<AiSummarySettings>(
      page,
      'GET',
      `${settings}/ai-summary`
    ),
    modelProviders: await api<Provider[]>(
      page,
      'GET',
      `${settings}/model-providers`
    ),
    embeddingProvider: embedding.ok()
      ? ((await embedding.json()) as Provider)
      : null,
    statuses: statuses.filter(status => !status.is_system),
  }
}

/** What this journey created, in this run or in one that was killed. */
function ownParts(state: OrganizationState) {
  const own = (item: Named) => item.name.startsWith(PREFIX)
  return {
    modelProviders: state.modelProviders.filter(own),
    embeddingProvider:
      state.embeddingProvider && own(state.embeddingProvider)
        ? state.embeddingProvider
        : null,
    statuses: state.statuses.filter(s => s.slug.startsWith(STATUS_SLUG_PREFIX)),
  }
}

/** Runs every step, also after one that failed; throws the first failure. */
async function runAll(steps: (() => Promise<unknown>)[]): Promise<void> {
  const failures: unknown[] = []
  for (const step of steps) {
    try {
      await step()
    } catch (error) {
      failures.push(error)
    }
  }
  if (failures.length > 0) throw failures[0]
}

/**
 * Puts the shared settings back to `original`, then deletes everything this
 * journey created. Without `original` (before the run) the settings are touched
 * only when a killed run left something behind: they then go back to the
 * stack's defaults.
 *
 * The order matters. What the journey created is how the next run recognises
 * an unfinished cleanup, so it stays until the settings are back.
 */
async function cleanUp(
  page: Page,
  organizationId: string,
  settings: string,
  original?: OrganizationState
): Promise<void> {
  const found = await readOrganization(page, settings)
  const own = ownParts(found)
  const urls = [
    ...own.modelProviders.map(p => `${settings}/model-providers/${p.id}`),
    ...(own.embeddingProvider ? [`${settings}/embedding-provider`] : []),
    ...own.statuses.map(s => `${settings}/statuses/${s.id}`),
  ]
  if (!original && urls.length === 0) return

  const aiSummary = `${settings}/ai-summary`
  const policy = original?.policy ?? { ...found.policy, ai_summary: true }
  await runAll([
    async () => {
      restoreOrganizationOverridePolicy(organizationId, policy)
    },
    async () => {
      if (original?.aiSummary.source === 'organization') {
        await api(page, 'PUT', aiSummary, original.aiSummary.values)
      } else if (found.aiSummary.source === 'organization') {
        await api(page, 'DELETE', aiSummary)
      }
    },
  ])
  await runAll(urls.map(url => () => api(page, 'DELETE', url)))
}

test.describe.serial('Organization settings journey', () => {
  test.describe.configure({ timeout: 180_000 })

  // Never under CI: there the stack always exists, and a skip would leave the
  // epic's ship gate green while testing nothing.
  test.skip(
    !HAS_E2E_STACK && !process.env.E2E_LLM_PROVIDER_URL && !process.env.CI,
    'needs the docker e2e stack (make e2e): the providers are its llm-test-provider stub'
  )

  let adminCtx: BrowserContext | undefined
  let ownerCtx: BrowserContext | undefined
  let admin: Page // organization admin
  let owner: Page // plain organization member who owns the team
  let organizationId = ''
  let settings = '' // the organization's settings API
  let original: OrganizationState | undefined

  // Scoped per attempt: a retry runs `beforeAll` again beside the old team.
  let teamId = ''
  let teamName = ''
  let projectId = ''
  let providerName = ''
  let embeddingName = ''
  let statusName = ''
  let statusSlug = ''
  let carTitle = ''
  let carSlug = ''

  async function signIn(browser: Browser, email: string, name: string) {
    const context = await browser.newContext({
      viewport: { width: 1920, height: 1080 },
    })
    const page = await context.newPage()
    await devLogin(page, email, name)
    return { context, page }
  }

  async function openOrganizationPage(path: string, heading: string) {
    await admin.goto(`/organization/settings/${path}`)
    await expect(
      admin.getByRole('heading', { level: 1, name: heading })
    ).toBeVisible({ timeout: UI_TIMEOUT })
  }

  /** Titles the team's search returns, best match first. */
  async function foundTitles(query: string): Promise<string[]> {
    const { results } = await api<{ results: { title: string }[] }>(
      owner,
      'POST',
      `/api/v1/${teamId}/search`,
      { query }
    )
    return results.map(result => result.title)
  }

  async function search(query: string) {
    await owner.goto(`/search?q=${encodeURIComponent(query)}`)
  }

  async function openTeamAiSummary() {
    await owner.goto(`/teams/${teamId}/settings/model-providers`)
    const card = owner.getByTestId('ai-summary-settings')
    await expect(card).toBeVisible({ timeout: UI_TIMEOUT })
    return card
  }

  /** A fresh summary; the stub echoes the style it was asked for. */
  async function expectSummaryStyle(style: string) {
    // The section was expanded before, and the app remembers that.
    await search('automobile')
    await expect(owner.getByText(`Style: ${style} ·`)).toBeVisible({
      timeout: UI_TIMEOUT,
    })
  }

  test.beforeAll(async ({ browser }, testInfo) => {
    const tag = `${worker}${stamp.toString(36)}${String(testInfo.retry)}`
    teamName = `${PREFIX} team ${tag}`
    providerName = `${PREFIX} model ${tag}`
    embeddingName = `${PREFIX} embedding ${tag}`
    statusName = `${PREFIX} ${tag}`
    statusSlug = `${STATUS_SLUG_PREFIX}${tag}`
    carTitle = `Car maintenance ${tag}`
    carSlug = `car-maintenance-${tag}`

    ;({ context: adminCtx, page: admin } = await signIn(
      browser,
      `e2e_org_settings_admin_${tag}@example.com`,
      'Settings Admin'
    ))
    await becomeOrganizationAdmin(admin)
    ;({ id: organizationId } = await currentOrganization(admin))
    settings = `/api/v1/organizations/${organizationId}/settings`

    await cleanUp(admin, organizationId, settings)
    const found = await readOrganization(admin, settings)
    expect(
      [found.embeddingProvider, ...found.modelProviders].filter(Boolean),
      'the organization has providers this journey did not create; their keys cannot be read, so it will not touch them'
    ).toEqual([])
    original = found

    ;({ context: ownerCtx, page: owner } = await signIn(
      browser,
      `e2e_org_settings_owner_${tag}@example.com`,
      'Settings Owner'
    ))
    const { id: ownerId } = await api<Named>(owner, 'GET', '/api/v1/auth/me')
    const team = await api<{ id?: string; team?: { id: string } }>(
      admin,
      'POST',
      '/api/v1/teams',
      { name: teamName, owner_id: ownerId }
    )
    teamId = team.team?.id ?? team.id ?? ''
    expect(teamId, 'team id missing from create response').toBeTruthy()

    // The content comes before the provider: a team without any would use the
    // provider at once, and there would be nothing to switch.
    const project = await api<Named>(
      owner,
      'POST',
      `/api/v1/${teamId}/projects`,
      { name: `${PREFIX} project ${tag}`, slug: `org-journey-${tag}` }
    )
    projectId = project.id
    for (const artifact of [
      { slug: carSlug, title: carTitle, content: 'Change the oil of the car.' },
      {
        slug: `pasta-${tag}`,
        title: `Pasta recipe ${tag}`,
        content: 'Boil water, add salt.',
      },
    ]) {
      await api(owner, 'POST', `/api/v1/${teamId}/artifacts`, {
        project_id: projectId,
        ...artifact,
      })
    }
    await owner.addInitScript(id => {
      localStorage.setItem('vx_current_team_id', id)
    }, teamId)
  })

  test.afterAll(async () => {
    try {
      if (original) {
        await cleanUp(admin, organizationId, settings, original)
        expect(await readOrganization(admin, settings)).toEqual(original)
        // The team is back on keyword search, not on a provider that is gone.
        if (projectId) expect(await foundTitles('automobile')).toEqual([])
      }
    } finally {
      await ownerCtx?.close()
      await adminCtx?.close()
    }
  })

  test('without providers the team has keyword search and no AI summary', async () => {
    // The document is searchable by its own word...
    await search('car')
    await expect(owner.getByRole('heading', { name: carTitle })).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await expect(
      owner.getByRole('link', { name: CONFIGURE_HINT })
    ).toBeVisible()

    // ...but not by another word for it.
    await search('automobile')
    await expect(owner.getByText('No matches found')).toBeVisible({
      timeout: UI_TIMEOUT,
    })
  })

  test('an organization admin adds a model and an embedding provider', async () => {
    await openOrganizationPage('model-providers', 'Model Providers')
    await admin.getByRole('button', { name: 'Add provider' }).first().click()
    const modelDialog = admin.getByRole('dialog', {
      name: 'Add model provider',
    })
    await modelDialog.getByLabel('Name', { exact: true }).fill(providerName)
    await modelDialog.getByLabel('Model', { exact: true }).fill(MODEL)
    await modelDialog
      .getByLabel('Base URL', { exact: true })
      .fill(PROVIDER_BASE_URL)
    await modelDialog.getByRole('button', { name: 'Add provider' }).click()
    await expect(modelDialog).toBeHidden({ timeout: UI_TIMEOUT })
    // The box was not ticked: the first provider becomes the default, or the
    // teams would inherit nothing.
    await expect(
      admin.getByRole('row').filter({ hasText: providerName })
    ).toContainText('Default')

    await openOrganizationPage('embedding-provider', 'Embedding Provider')
    await admin.getByRole('button', { name: 'Add provider' }).click()
    const dialog = admin.getByRole('dialog', { name: 'Add embedding provider' })
    await dialog.getByLabel('Name', { exact: true }).fill(embeddingName)
    await dialog.getByLabel('Model', { exact: true }).fill(EMBEDDING_MODEL)
    await dialog.getByLabel('Base URL', { exact: true }).fill(PROVIDER_BASE_URL)
    await dialog.getByRole('button', { name: 'Add provider' }).click()
    await expect(dialog).toBeHidden({ timeout: UI_TIMEOUT })
    await expect(admin.getByText(embeddingName, { exact: true })).toBeVisible()
  })

  test('the admin switches the team onto the embedding provider', async () => {
    await openOrganizationPage('embedding-provider', 'Embedding Provider')
    const row = admin.getByRole('row').filter({ hasText: teamName })
    await expect(row).toContainText('Not switched', { timeout: UI_TIMEOUT })
    await expect(row).toContainText('0 of 2')

    // Until then the team keeps the search it had.
    await search('automobile')
    await expect(owner.getByText('No matches found')).toBeVisible({
      timeout: UI_TIMEOUT,
    })

    await row.getByRole('button', { name: `Switch: ${teamName}` }).click()
    const confirm = admin.getByRole('alertdialog')
    await expect(confirm).toContainText(`Switch ${teamName}?`)
    await confirm.getByRole('button', { name: 'Start' }).click()

    // The page follows the switch without a reload.
    await expect(row.getByText('Switched', { exact: true })).toBeVisible({
      timeout: 60_000,
    })
    await expect(row).toContainText('2 of 2')
  })

  test('the team searches by meaning and gets an AI summary', async () => {
    await expect
      .poll(() => foundTitles('automobile'), { timeout: UI_TIMEOUT })
      .toContain(carTitle)

    await search('automobile')
    // Semantic search ranks every document; the one about the car comes first.
    await expect(owner.getByRole('heading', { level: 2 }).first()).toHaveText(
      carTitle,
      { timeout: UI_TIMEOUT }
    )

    await owner.getByRole('button', { name: 'AI Summary', exact: true }).click()
    await expect(owner.getByText(SUMMARY_TEXT)).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await expect(owner.getByText(`Generated by ${MODEL}`)).toBeVisible()

    // Inherited, not copied: the team still has no provider of its own.
    const providers = await api<Provider[]>(
      owner,
      'GET',
      `/api/v1/${teamId}/model-providers`
    )
    expect(providers.map(p => [p.name, p.inherited])).toEqual([
      [providerName, true],
    ])
  })

  test('with overrides off, the team can only read the organization’s settings', async () => {
    await openOrganizationPage('ai-summary', 'AI Summary')
    const organizationCard = admin.getByTestId('ai-summary-settings')
    await organizationCard.getByLabel('Style').selectOption('detailed')
    await organizationCard.getByRole('button', { name: 'Save changes' }).click()
    await expect(
      organizationCard.getByText('Saved', { exact: true })
    ).toBeVisible({ timeout: UI_TIMEOUT })

    // Switch AI summary overrides off via the one-way policy endpoint (the
    // legacy Team Overrides page was removed in #2001; its route redirects to
    // the settings hub).
    const beforeSwitch = await api<Policy>(
      admin,
      'GET',
      `${settings}/overrides`
    )
    expect(beforeSwitch.ai_summary).toBe(true)
    const afterSwitch = await api<Policy>(
      admin,
      'PUT',
      `${settings}/overrides`,
      { ...beforeSwitch, ai_summary: false }
    )
    expect(afterSwitch.ai_summary).toBe(false)

    const card = await openTeamAiSummary()
    await expect(card.getByText('From organization')).toBeVisible()
    await expect(
      owner.getByTestId('team-managed-by-org-notice').first()
    ).toBeVisible()
    await expect(card.getByLabel('Style')).toHaveValue('detailed')
    await expect(card.getByLabel('Style')).toHaveAttribute(
      'aria-disabled',
      'true'
    )
    await expect(
      card.getByRole('button', { name: 'Save changes' })
    ).toHaveCount(0)
    // Team settings are read-only legacy views (#2003): no Add provider action on team pages.
    await expect(
      owner.getByRole('button', { name: 'Add provider' })
    ).toHaveCount(0)
    await expectSummaryStyle('detailed')
  })

  test('switching overrides off is one-way and team-level writes are refused', async () => {
    const currentPolicy = await api<Policy>(
      admin,
      'GET',
      `${settings}/overrides`
    )
    expect(currentPolicy.ai_summary).toBe(false)

    // Turning a switched-off group back on is refused (#1994).
    const reenable = await admin.request.put(`${settings}/overrides`, {
      data: { ...currentPolicy, ai_summary: true },
    })
    expect(reenable.status()).toBe(409)
    expect(await reenable.text()).toContain('TEAM_OVERRIDE_SWITCH_IRREVERSIBLE')

    // Team-level writes are refused even for a group that has not switched yet.
    expect(currentPolicy.search).toBe(true)
    const teamWrite = await owner.request.put(
      `/api/v1/${teamId}/settings/search`,
      {
        data: {
          recency_ranking_enabled: true,
          rank_weight_relevance: 1,
          rank_weight_created: 0,
          rank_weight_updated: 0,
          rank_half_life_days: 30,
        },
      }
    )
    expect(teamWrite.status()).toBe(403)
    expect(await teamWrite.text()).toContain('TEAM_OVERRIDE_NOT_ALLOWED')
  })

  test('an organization status is selectable on an artifact of the team', async () => {
    await openOrganizationPage('statuses', 'Statuses')
    await admin.getByRole('tab', { name: 'Artifacts', exact: true }).click()
    await admin.getByTestId('create-status-button').click()
    await admin.getByTestId('status-name-input').fill(statusName)
    await expect(admin.getByTestId('status-slug-input')).toHaveValue(statusSlug)
    await admin.getByTestId('submit-status-button').click()
    await expect(
      admin.getByTestId('status-item').filter({ hasText: statusSlug })
    ).toHaveCount(1, { timeout: UI_TIMEOUT })

    await owner.goto(`/artifacts/${projectId}/${carSlug}`)
    await owner.getByTestId('edit-artifact-button').click()
    await owner.getByTestId('artifact-status-select').click()
    await owner.getByRole('option', { name: statusName, exact: true }).click()
    await owner.getByRole('button', { name: 'Save changes' }).click()
    await expect(owner.getByTestId('resource-header-meta')).toContainText(
      statusName,
      { timeout: UI_TIMEOUT }
    )
    const artifact = await api<{ status: string }>(
      owner,
      'GET',
      `/api/v1/${teamId}/artifacts/${projectId}/${carSlug}`
    )
    expect(artifact.status).toBe(statusSlug)
  })
})
