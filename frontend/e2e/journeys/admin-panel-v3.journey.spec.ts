import {
  expect,
  test,
  type Browser,
  type BrowserContext,
  type Page,
} from '@playwright/test'

import { ADMIN_EMAIL, ADMIN_NAME } from '../features/admin/admin-emails'
import { becomeOrganizationAdmin, devLogin } from '../fixtures/auth'
import { ApiRecorder } from '../helpers/apiRecorder'

/**
 * The record pages of the organization, end to end (issue #1151, the ship gate
 * for epic #1131; moved out of the admin area by #1777).
 *
 * One seeded dataset — three users, two shared teams, three projects with a
 * varied resource mix, and one team carrying real configuration (a model
 * provider and an email provider holding a known secret, search / AI summary /
 * freshness settings, a custom artifact type) — driven as an administrator of
 * both the organization and the instance:
 *
 *   members list -> member detail tabs, with the account -> teams list -> team
 *   configuration tabs -> projects list (URL state survives a reload and a back
 *   navigation) -> project detail charts and configuration -> the redirects from
 *   the old admin addresses -> a filter preset on the instance audit log.
 *
 * ## The session-wide assertions
 *
 * Two of the epic's promises are claims about the whole admin surface rather
 * than about one handler, so they are asserted over everything the run saw:
 *
 * - **Redaction.** Every `/api/v1/` response body — the admin browser's, the
 *   seeding users' and this spec's own `page.request` calls — is recorded, and
 *   the seeded secret must appear in none of them nor in any rendered admin
 *   page. The payloads behind these pages must also carry no secret-bearing key at all
 *   (`api_key`, `secret`, `webhook_url`, `webhook_secret`, `last_error`).
 *   Paired with a check that the recorder saw an admin config payload carrying
 *   `has_api_key`, so a run that recorded nothing cannot pass.
 * - **Counts only, never titles.** No seeded resource title appears in any
 *   `/api/v1/admin/` or `/api/v1/organizations/` response nor on any visited
 *   page.
 *
 * ## Determinism in a shared database
 *
 * Other specs create users and teams in the same database, so no assertion
 * reads a global total: every list is first narrowed to this attempt's rows by
 * searching for {@link TAG}, and only then filtered further. Names are scoped
 * per ATTEMPT (`describe.serial` re-runs `beforeAll` on a retry).
 */

const stamp = Date.now()
const worker = process.env.TEST_WORKER_INDEX ?? '0'

/** Combined-stack UI budget, matching the other journeys. */
const UI_TIMEOUT = 20_000

/**
 * The one string that must never be serialized or rendered. Distinctive, so a
 * substring hit can only be a leak. A failed test restarts the worker, which
 * re-evaluates this module: each attempt seeds a fresh secret and searches only
 * its own recorded traffic.
 */
const SECRET = `e2e-admin-secret-${worker}-${stamp}`

/** Presets this spec saves; pruned in `beforeAll` so a failed run cannot pile up. */
const PRESET_PREFIX = 'E2E admin v3 preset'

/** A letters-and-digits token every seeded name, slug and email carries. */
let TAG: string
let PRESET_NAME: string

interface SeedUser {
  email: string
  name: string
}
let userA: SeedUser
let userB: SeedUser
let userC: SeedUser

let alphaTeamName: string
let betaTeamName: string
let alphaTeamId: string
let userAId: string
let alphaOneSlug: string
let alphaTwoSlug: string
let betaOneSlug: string
let modelProviderName: string
let customTypeName: string

/** Every seeded resource title — none may reach an admin payload or page. */
const seededTitles: string[] = []

/** Every `/api/v1/` response body the run has seen — see ApiRecorder. */
const recorder = new ApiRecorder()
const send = recorder.send.bind(recorder)
/** `page.content()` of every page the journey asserted on. */
const adminPages: { url: string; html: string }[] = []

const contexts: BrowserContext[] = []
let adminPage: Page

async function newUserPage(browser: Browser, user: SeedUser): Promise<Page> {
  const context = await browser.newContext()
  contexts.push(context)
  recorder.attach(context)
  const page = await context.newPage()
  await devLogin(page, user.email, user.name)
  return page
}

async function createTeam(page: Page, name: string): Promise<string> {
  const body = await send(page, 'POST', '/api/v1/teams', {
    name,
    description: 'Seeded by the admin panel v3 e2e',
  })
  const id = ((body.team as { id?: string } | undefined)?.id ??
    body.id) as string
  expect(id, 'team id missing from create response').toBeTruthy()
  return id
}

interface ResourceMix {
  prompts: number
  memories?: number
  artifacts?: number
  blueprints?: number
}

/** A project in `team` holding `mix` resources, each with a distinctive title. */
async function seedProject(
  page: Page,
  team: string,
  slug: string,
  mix: ResourceMix
): Promise<void> {
  const project = await send(page, 'POST', `/api/v1/${team}/projects`, {
    name: `Admin V3 ${slug}`,
    slug,
  })
  const projectId = project.id as string
  expect(projectId).toBeTruthy()

  const title = (kind: string, i: number) => {
    // Prompt names cap at 50 characters, so the title stays short.
    const t = `Hidden ${kind} ${String(i)} ${slug}`
    seededTitles.push(t)
    return t
  }
  for (let i = 1; i <= mix.prompts; i++) {
    await send(page, 'POST', `/api/v1/${team}/prompts`, {
      project_id: projectId,
      name: title('prompt', i),
      slug: `p${String(i)}-${slug}`,
      body: 'Seeded prompt body.',
    })
  }
  for (let i = 1; i <= (mix.memories ?? 0); i++) {
    await send(page, 'POST', `/api/v1/${team}/memories`, {
      project_id: projectId,
      title: title('memory', i),
      text: 'Seeded memory text.',
    })
  }
  for (let i = 1; i <= (mix.artifacts ?? 0); i++) {
    await send(page, 'POST', `/api/v1/${team}/artifacts`, {
      project_id: projectId,
      slug: `a${String(i)}-${slug}`,
      title: title('artifact', i),
      content: 'Seeded artifact content.',
    })
  }
  for (let i = 1; i <= (mix.blueprints ?? 0); i++) {
    await send(page, 'POST', `/api/v1/${team}/blueprints`, {
      project_id: projectId,
      slug: `b${String(i)}-${slug}`,
      title: title('blueprint', i),
      content: 'Seeded blueprint content.',
    })
  }
}

/** Drop this spec's presets from earlier runs so the 20-preset cap never bites. */
async function prunePresets(page: Page): Promise<void> {
  const current = (await send(
    page,
    'GET',
    '/api/v1/admin/saved-filters/audit'
  )) as { presets: { name: string }[]; version: number }
  const kept = current.presets.filter(p => !p.name.startsWith(PRESET_PREFIX))
  if (kept.length === current.presets.length) return
  await send(page, 'PUT', '/api/v1/admin/saved-filters/audit', {
    presets: kept,
    version: current.version,
  })
}

/** Keep the rendered page for the end-of-run redaction and no-title search. */
async function snapshot(page: Page): Promise<void> {
  adminPages.push({ url: page.url(), html: await page.content() })
}

const rows = (page: Page) => page.locator('tbody tr')

/** Wait until the list shows exactly these row keys, in this order. */
async function expectRows(page: Page, keys: string[]): Promise<void> {
  await expect(rows(page)).toHaveCount(keys.length, { timeout: UI_TIMEOUT })
  for (const [index, key] of keys.entries()) {
    await expect(rows(page).nth(index)).toContainText(key)
  }
}

async function search(page: Page, placeholder: string, value: string) {
  await page.getByPlaceholder(placeholder).fill(value)
}

test.describe.serial('Organization record pages journey', () => {
  test.describe.configure({ timeout: 240_000 })

  test.beforeAll(async ({ browser }, testInfo) => {
    const run = `${worker}x${stamp.toString(36)}x${String(testInfo.retry)}`
    TAG = `avthree${run}`
    PRESET_NAME = `${PRESET_PREFIX} ${run}`
    userA = { email: `e2e_a_${TAG}@example.com`, name: `Alpha Owner ${TAG}` }
    userB = { email: `e2e_b_${TAG}@example.com`, name: `Beta Owner ${TAG}` }
    userC = { email: `e2e_c_${TAG}@example.com`, name: `Idle User ${TAG}` }
    alphaTeamName = `Alpha ${TAG}`
    betaTeamName = `Beta ${TAG}`
    alphaOneSlug = `alpha-one-${TAG}`
    alphaTwoSlug = `alpha-two-${TAG}`
    betaOneSlug = `beta-one-${TAG}`
    modelProviderName = `Admin V3 Provider ${TAG}`
    customTypeName = `Admin V3 Type ${TAG}`

    // --- User A: team Alpha, two projects, and every piece of team config.
    const pageA = await newUserPage(browser, userA)
    await becomeOrganizationAdmin(pageA)
    alphaTeamId = await createTeam(pageA, alphaTeamName)
    await seedProject(pageA, alphaTeamId, alphaOneSlug, {
      prompts: 3,
      memories: 1,
      artifacts: 1,
      blueprints: 1,
    })
    await seedProject(pageA, alphaTeamId, alphaTwoSlug, { prompts: 1 })

    const provider = await send(
      pageA,
      'POST',
      `/api/v1/${alphaTeamId}/model-providers`,
      {
        name: modelProviderName,
        provider_type: 'openai_compatible',
        model: 'gpt-4o-mini',
        base_url: 'https://api.openai.com/v1',
        api_key: SECRET,
        is_default: true,
      }
    )
    const providerId = provider.id as string
    expect(providerId).toBeTruthy()
    await send(pageA, 'PUT', `/api/v1/${alphaTeamId}/settings/email-provider`, {
      provider_type: 'sendgrid',
      secret: SECRET,
      from_address: 'noreply@example.com',
    })
    await send(pageA, 'PUT', `/api/v1/${alphaTeamId}/settings/search`, {
      recency_ranking_enabled: true,
      rank_weight_relevance: 1,
      rank_weight_created: 0.5,
      rank_weight_updated: 0.25,
      rank_half_life_days: 30,
    })
    await send(pageA, 'PUT', `/api/v1/${alphaTeamId}/settings/ai-summary`, {
      enabled: true,
      model_provider_id: providerId,
      top_n: 5,
      style: 'concise',
      max_output_tokens: 512,
    })
    await send(pageA, 'PUT', `/api/v1/${alphaTeamId}/settings/freshness`, {
      interval_seconds: 7200,
      reversibility_enabled: true,
    })
    await send(pageA, 'POST', `/api/v1/${alphaTeamId}/types`, {
      resource_type: 'artifacts',
      slug: `admin-v3-type-${TAG}`,
      name: customTypeName,
    })

    // --- User B: team Beta with one small project. User C creates nothing.
    const pageB = await newUserPage(browser, userB)
    await becomeOrganizationAdmin(pageB)
    const betaTeamId = await createTeam(pageB, betaTeamName)
    await seedProject(pageB, betaTeamId, betaOneSlug, { prompts: 1 })
    await newUserPage(browser, userC)

    // --- The instance admin.
    adminPage = await newUserPage(browser, {
      email: ADMIN_EMAIL,
      name: ADMIN_NAME,
    })
    await prunePresets(adminPage)
  })

  test.afterAll(async () => {
    for (const context of contexts) await context.close()
  })

  test('members: the list opens a member, and back keeps the view', async () => {
    const page = adminPage
    await page.goto('/organization/members')
    await search(page, 'Search name or email…', TAG)
    // Narrowed to this attempt. Matched by tag, not by `rows`: the page lists the
    // pending invitations in a table too, and other specs create some.
    await expect(page).toHaveURL(new RegExp(`search=${TAG}`))
    await expect(page.getByRole('row').filter({ hasText: TAG })).toHaveCount(
      3,
      {
        timeout: UI_TIMEOUT,
      }
    )
    await snapshot(page)

    await page.getByRole('link', { name: userA.name, exact: true }).click()
    await expect(page).toHaveURL(/\/organization\/members\/[^/?]+$/)
    userAId = new URL(page.url()).pathname.split('/').pop() ?? ''
    expect(userAId).toBeTruthy()
  })

  test('members: detail tabs render for the seeded user, account included', async () => {
    const page = adminPage
    await page.goto(`/organization/members/${userAId}`)
    await expect(page.getByText(userA.email).first()).toBeVisible({
      timeout: UI_TIMEOUT,
    })

    // Loaded counts, not just the section heading: A created 4 prompts (a
    // skeleton stands in while loading, an alert on failure).
    await expect(
      page.getByRole('heading', { name: 'Resource counts' })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(page.getByTestId('count-prompts')).toHaveText(
      /^\s*Prompts\s*4\s*$/,
      {
        timeout: UI_TIMEOUT,
      }
    )
    await snapshot(page)

    await page.getByRole('tab', { name: 'Teams' }).click()
    await expect(page).toHaveURL(/tab=teams/)
    await expect(
      page.getByRole('tabpanel').getByRole('link', { name: alphaTeamName })
    ).toHaveAttribute('href', `/organization/teams/${alphaTeamId}`, {
      timeout: UI_TIMEOUT,
    })
    await snapshot(page)

    // The signed-in user is an instance administrator too.
    await page.getByRole('tab', { name: 'Account' }).click()
    await expect(page).toHaveURL(/tab=account/)
    const account = page.getByRole('region', { name: 'Account' })
    await expect(account).toContainText('on the whole instance')
    await expect(account.getByRole('button', { name: 'Suspend' })).toBeEnabled()
    // The account, not the person's settings: an instance admin no longer
    // reads a user's notification preferences (#1783).
    await expect(account.getByTestId('user-sign-in-methods')).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await expect(page.getByText('Email categories')).toHaveCount(0)
    await snapshot(page)
  })

  test('teams: the list leads to the configuration', async () => {
    const page = adminPage
    await page.goto('/organization/teams')
    await search(page, 'Search teams…', TAG)
    // Shared teams only: private workspaces are never listed.
    await expect(rows(page)).toHaveCount(2, { timeout: UI_TIMEOUT })
    await snapshot(page)

    await page
      .getByRole('button', { name: `Actions for ${alphaTeamName}` })
      .click()
    await page.getByRole('menuitem', { name: 'View configuration' }).click()
    await expect(page).toHaveURL(
      new RegExp(`/organization/teams/${alphaTeamId}$`)
    )
    await expect(page.getByRole('tabpanel')).toContainText(userA.email, {
      timeout: UI_TIMEOUT,
    })
    await snapshot(page)
  })

  test('teams: every configuration tab renders, secrets as state only', async () => {
    const page = adminPage
    await page.goto(`/organization/teams/${alphaTeamId}`)
    await expect(
      page.getByRole('heading', { name: alphaTeamName })
    ).toBeVisible({ timeout: UI_TIMEOUT })

    const openTab = async (label: string, param: string) => {
      await page.getByRole('tab', { name: label, exact: true }).click()
      await expect(page).toHaveURL(new RegExp(`tab=${param}`))
    }
    const panel = page.getByRole('tabpanel')

    // Each settings tab reports the team's own values (source "Team"), not
    // the instance defaults ("Inherited from instance") it would show had the
    // seeded settings not landed.
    const source = panel.getByTestId('config-source').first()

    await openTab('Search', 'search')
    await expect(
      page.getByRole('heading', { name: 'Search ranking' })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(source).toHaveText('Team')
    await snapshot(page)

    await openTab('AI summary', 'ai-summary')
    await expect(page.getByRole('heading', { name: 'AI summary' })).toBeVisible(
      { timeout: UI_TIMEOUT }
    )
    await expect(source).toHaveText('Team')
    await expect(panel).toContainText(modelProviderName)
    await snapshot(page)

    await openTab('Freshness', 'freshness')
    await expect(
      page.getByRole('heading', { name: 'Freshness evaluation' })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(source).toHaveText('Team')
    await snapshot(page)

    // The key is shown as "configured", never as a value.
    await openTab('Model providers', 'model-providers')
    const providerRow = page
      .getByTestId('provider-row')
      .filter({ hasText: modelProviderName })
    await expect(providerRow).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(providerRow).toContainText('Configured ✓')
    await snapshot(page)

    await openTab('Embedding providers', 'embedding-providers')
    await expect(
      page.getByRole('heading', { name: 'Embedding coverage' })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await snapshot(page)

    await openTab('Email', 'email')
    await expect(panel).toContainText('sendgrid', { timeout: UI_TIMEOUT })
    await expect(panel).toContainText('Configured ✓')
    await snapshot(page)

    await openTab('GitHub', 'github')
    await expect(page.getByRole('heading', { name: 'GitHub App' })).toBeVisible(
      { timeout: UI_TIMEOUT }
    )
    await snapshot(page)

    await openTab('Artifact types', 'artifact-types')
    await expect(
      page.getByTestId('artifact-type-row').filter({ hasText: customTypeName })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await snapshot(page)

    // Alpha was configured directly: nothing was copied into it and it has no
    // custom status changes, so the log is empty.
    await openTab('Settings audit', 'settings-audit')
    await expect(page.getByTestId('config-empty')).toContainText(
      'Nothing has been copied into this team, and none of its custom statuses have changed.',
      { timeout: UI_TIMEOUT }
    )
    await snapshot(page)
  })

  test('projects: sort, filter, and the project detail charts and config', async () => {
    const page = adminPage
    await page.goto('/organization/projects')
    await search(page, 'Search name or slug…', TAG)
    await expect(page).toHaveURL(new RegExp(`search=${TAG}`))
    await expect(rows(page)).toHaveCount(3, { timeout: UI_TIMEOUT })

    // Resources: alpha-one 6, beta-one 1, alpha-two 1 — alpha-one leads.
    await page.getByRole('button', { name: 'Resources', exact: true }).click()
    await expect(page).toHaveURL(/sort_by=total_resource_count/)
    await expect(rows(page).first()).toContainText(alphaOneSlug, {
      timeout: UI_TIMEOUT,
    })

    // The team filter keeps Alpha's two.
    await page.getByRole('combobox', { name: 'Filter by team' }).click()
    await page.getByPlaceholder('Search teams…').fill(alphaTeamName)
    await page.getByRole('option', { name: alphaTeamName }).click()
    await expect(page).toHaveURL(new RegExp(`team_id=${alphaTeamId}`))
    await expectRows(page, [alphaOneSlug, alphaTwoSlug])

    // Reload: the URL alone restores the view.
    await page.reload()
    await expectRows(page, [alphaOneSlug, alphaTwoSlug])
    await snapshot(page)

    // Project detail — Overview: the breakdown and both time-series charts.
    const projectName = `Admin V3 ${alphaOneSlug}`
    await page.getByRole('link', { name: projectName }).click()
    await expect(page).toHaveURL(/\/organization\/projects\/[^/?]+$/)
    await page.goBack()
    await expect(page).toHaveURL(new RegExp(`team_id=${alphaTeamId}`))
    await expectRows(page, [alphaOneSlug, alphaTwoSlug])
    await page.goForward()
    await expect(page.getByRole('heading', { name: 'Breakdown' })).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await expect(
      page.getByRole('heading', { name: 'Created over time' })
    ).toBeVisible()
    await expect(
      page.getByRole('heading', { name: 'Access over time' })
    ).toBeVisible()
    // Non-empty data, not pixels. Each total renders only once its request has
    // settled (a Skeleton stands in while loading, an error message on
    // failure), so these fail on a broken endpoint rather than passing early.
    // alpha-one holds 3 prompts + 1 memory + 1 artifact + 1 blueprint.
    await expect(
      page
        .getByTestId('category-breakdown-chart')
        .filter({ hasText: 'By type' })
    ).toContainText(/Resources:\s*6/, { timeout: UI_TIMEOUT })
    await expect(
      page
        .getByTestId('timeseries-bar-chart')
        .filter({ hasText: 'Resources created' })
    ).toContainText(/Total created:\s*6/, { timeout: UI_TIMEOUT })
    await expect(
      page
        .getByTestId('timeseries-bar-chart')
        .filter({ hasText: 'Resource access by source' })
    ).toContainText(/Total accesses:\s*\d+/, { timeout: UI_TIMEOUT })
    // A failed access series still prints "Total accesses: 0", so rule the
    // error out explicitly.
    await expect(
      page.getByText('Failed to load the access series')
    ).toHaveCount(0)
    await snapshot(page)

    await page.getByRole('tab', { name: 'Configuration' }).click()
    await expect(page).toHaveURL(/tab=configuration/)
    await expect(
      page.getByRole('heading', { name: 'Rules for this project' })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(
      page.getByRole('link', { name: /Team configuration/ })
    ).toHaveAttribute(
      'href',
      `/organization/teams/${alphaTeamId}?tab=freshness`
    )
    await snapshot(page)
  })

  test('the old admin addresses lead to the organization pages (#1777)', async () => {
    const page = adminPage
    for (const [from, to] of [
      [`/admin/users?search=${TAG}`, `/organization/members?search=${TAG}`],
      ['/admin/teams', '/organization/teams'],
      ['/admin/projects', '/organization/projects'],
      [
        `/admin/teams/${alphaTeamId}?tab=search`,
        `/organization/teams/${alphaTeamId}?tab=search`,
      ],
      [`/admin/users/${userAId}`, `/organization/members/${userAId}`],
    ]) {
      await page.goto(from)
      await expect(page).toHaveURL(url => `${url.pathname}${url.search}` === to)
    }

    await page.goto('/admin')
    const nav = page.getByRole('navigation', { name: 'Admin sections' })
    await expect(nav).toBeVisible({ timeout: UI_TIMEOUT })
    for (const name of ['Users', 'Teams', 'Projects']) {
      await expect(nav.getByRole('link', { name })).toHaveCount(0)
    }
  })

  test('instance audit log: a saved preset round trip', async () => {
    const page = adminPage
    await page.goto('/admin/audit?outcome=success&resource_type=team')

    await page.getByRole('button', { name: /Presets/ }).click()
    await page.getByRole('menuitem', { name: 'Save current filters…' }).click()
    const saveDialog = page.getByRole('dialog', {
      name: 'Save current filters',
    })
    await saveDialog.getByLabel('Preset name').fill(PRESET_NAME)
    await saveDialog.getByRole('button', { name: 'Save preset' }).click()
    await expect(saveDialog).toHaveCount(0, { timeout: UI_TIMEOUT })

    // Clear, then apply the preset: the whole view comes back from it.
    await page.getByRole('button', { name: 'Clear filters' }).first().click()
    await expect(page).not.toHaveURL(/outcome=/)
    await page.getByRole('button', { name: /Presets/ }).click()
    await page.getByRole('menuitem', { name: PRESET_NAME }).click()
    await expect(page).toHaveURL(/outcome=success/)
    await expect(page).toHaveURL(/resource_type=team/)

    // Delete it (two-step) through the manage dialog.
    await page.getByRole('button', { name: /Presets/ }).click()
    await page.getByRole('menuitem', { name: 'Manage presets…' }).click()
    const manage = page.getByRole('dialog', { name: 'Manage presets' })
    const presetRow = manage
      .getByRole('listitem')
      .filter({ has: page.getByLabel(`Name for preset ${PRESET_NAME}`) })
    await presetRow.getByRole('button', { name: 'Delete' }).click()
    await presetRow.getByRole('button', { name: 'Confirm delete' }).click()
    await expect(presetRow).toHaveCount(0, { timeout: UI_TIMEOUT })
    await expect
      .poll(async () => {
        const body = (await send(
          page,
          'GET',
          '/api/v1/admin/saved-filters/audit'
        )) as { presets: { name: string }[] }
        return body.presets.some(p => p.name === PRESET_NAME)
      })
      .toBe(false)
  })

  test('no payload or page carried a secret or a resource title', async () => {
    const observed = await recorder.settled()

    // What the record pages read: the organization's endpoints, and the admin
    // ones behind the Account tab. Not the audit log: it names what was created
    // and which setting changed (`api_key`) by design. The secret itself is
    // looked for in every body below, the audit log's included.
    const admin = observed.filter(
      o =>
        /\/api\/v1\/(admin|organizations)\//.test(o.url) &&
        !o.url.includes('/audit-events')
    )
    // Positive companions: a recorder that saw nothing must not pass.
    expect(
      admin.length,
      'the recorder captured no admin payloads — the checks below would be vacuous'
    ).toBeGreaterThan(20)
    expect(
      admin.filter(o => o.body.includes('"has_api_key"')).length,
      'no admin config payload carrying has_api_key was observed'
    ).toBeGreaterThan(0)
    expect(adminPages.length).toBeGreaterThan(10)
    expect(seededTitles.length).toBeGreaterThan(5)

    // The secret: nowhere in any recorded body, admin or not, nor any page.
    const leakedBodies = observed
      .filter(o => o.body.includes(SECRET))
      .map(o => o.url)
    expect(
      leakedBodies,
      `the secret appeared in these responses (bodies not inspected: ${recorder.unreadable.join(', ') || 'none'})`
    ).toEqual([])
    const leakedPages = adminPages
      .filter(p => p.html.includes(SECRET))
      .map(p => p.url)
    expect(leakedPages, 'the secret was rendered on these pages').toEqual([])

    // No secret-bearing key in any admin payload.
    for (const key of [
      '"api_key"',
      '"secret"',
      '"webhook_url"',
      '"webhook_secret"',
      '"last_error"',
    ]) {
      const hits = admin.filter(o => o.body.includes(key)).map(o => o.url)
      expect(hits, `admin payloads carried ${key}`).toEqual([])
    }

    // Counts only, never titles.
    for (const title of seededTitles) {
      const inBodies = admin.filter(o => o.body.includes(title)).map(o => o.url)
      expect(inBodies, `"${title}" appeared in admin payloads`).toEqual([])
      const onPages = adminPages
        .filter(p => p.html.includes(title))
        .map(p => p.url)
      expect(onPages, `"${title}" was rendered on admin pages`).toEqual([])
    }
  })
})
