import { type BrowserContext, expect, type Page, test } from '@playwright/test'

import { ADMIN_EMAIL, ADMIN_NAME } from '../features/admin/admin-emails'
import { devLogin } from '../fixtures/auth'
import {
  deleteTestOrganization,
  e2eStackAvailable,
} from '../helpers/e2eDatabase'

/**
 * Shared teams (organization brain), end to end (issue #1716, ship gate for
 * epic #1703).
 *
 *   an organization owner opens /organization/teams/:teamId (not instance
 *   admin) and shares team `Org` with "All teams in this organization"
 *     -> a member of another team (`Product`) in the same organization sees
 *        `Org` under "Shared with you" in TeamSwitcher, sees the read-only
 *        indicator, opens a blueprint read-only with the "Shared from Org"
 *        label, and sees no edit/delete controls
 *     -> from `Product`, the user finds the shared blueprint in both the
 *        Search page (with the `Org` team badge and the "Include shared teams"
 *        toggle) and the Command Palette (Cmd/Ctrl+K), and opening it from
 *        either surface lands in the read-only view under `Org`
 *     -> direct API writes by the reader against `Org` return 403
 *     -> the organization owner turns sharing off on /organization/teams/:teamId,
 *        and the reader's shared access and shared search hits disappear
 *        immediately
 *
 * ## Isolation
 *
 * Creates a dedicated temporary organization via the instance-admin API, signs
 * both users into it via organization `devLogin` (#1788), and removes it in
 * `afterAll` via `deleteTestOrganization`. Listed in `INSTANCE_JOURNEYS` so
 * the temporary second organization never overlaps with single-org specs.
 */

const HAS_E2E_STACK = e2eStackAvailable()
const UI_TIMEOUT = 20_000

const stamp = Date.now()
const worker = process.env.TEST_WORKER_INDEX ?? '0'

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

async function openTeamSwitcher(page: Page) {
  const switcher = page.getByTestId('team-switcher').first()
  await expect(switcher).toBeVisible({ timeout: UI_TIMEOUT })
  await switcher.click()
  await expect(switcher).toHaveAttribute('aria-expanded', 'true')
  return switcher
}

async function selectTeamInSwitcher(
  page: Page,
  teamName: string,
  groupHeading?: string
): Promise<void> {
  const switcher = await openTeamSwitcher(page)
  const scope = groupHeading
    ? page.getByRole('group', { name: groupHeading })
    : page
  const option = scope.getByRole('option', { name: teamName, exact: true })
  await expect(option).toBeVisible({ timeout: UI_TIMEOUT })
  await option.click()
  await expect(switcher.getByTestId('current-team-name')).toHaveText(teamName, {
    timeout: UI_TIMEOUT,
  })
}

async function assertReadOnlySharedBlueprint(
  page: Page,
  options: {
    projectId: string
    slug: string
    title: string
    bodySnippet: string
    teamName: string
  }
): Promise<void> {
  await expect(page).toHaveURL(
    new RegExp(`/blueprints/${options.projectId}/${options.slug}(?:\\?.*)?$`),
    { timeout: UI_TIMEOUT }
  )
  await expect(
    page.getByTestId('team-switcher').first().getByTestId('current-team-name')
  ).toHaveText(options.teamName, { timeout: UI_TIMEOUT })
  await expect(page.getByTestId('shared-team-readonly-badge')).toBeVisible({
    timeout: UI_TIMEOUT,
  })
  await expect(page.getByTestId('shared-team-readonly-badge')).toContainText(
    'Read-only · Shared team'
  )
  await expect(page.getByTestId('shared-from-team-badge')).toBeVisible({
    timeout: UI_TIMEOUT,
  })
  await expect(page.getByTestId('shared-from-team-badge')).toHaveText(
    `Shared from ${options.teamName}`
  )
  await expect(
    page.getByRole('heading', { name: options.title, level: 1 })
  ).toBeVisible({ timeout: UI_TIMEOUT })
  await expect(page.getByText(options.bodySnippet)).toBeVisible({
    timeout: UI_TIMEOUT,
  })

  // Negative checks paired with the positive title/body assertions above.
  await expect(page.getByRole('button', { name: /^Edit$/i })).toHaveCount(0)
  await expect(page.getByRole('button', { name: /Delete/i })).toHaveCount(0)
}

test.describe.serial('Shared teams (organization brain) journey', () => {
  test.describe.configure({ timeout: 180_000 })

  test.skip(
    !HAS_E2E_STACK && !process.env.CI,
    'needs the docker e2e stack (make e2e): creates and cleans up an isolated test organization'
  )

  let instanceAdminCtx: BrowserContext
  let orgOwnerCtx: BrowserContext
  let readerCtx: BrowserContext
  let instanceAdmin: Page
  let orgOwner: Page
  let reader: Page

  let orgId = ''
  let orgTeamId = ''
  let productTeamId = ''
  let orgProjectId = ''
  const orgTeamName = 'Org'
  const productTeamName = 'Product'
  let searchToken = ''
  let blueprintSlug = ''
  let blueprintTitle = ''
  let blueprintBodySnippet = ''

  test.beforeAll(async ({ browser }, testInfo) => {
    const run = `${worker}-${String(stamp)}-${String(testInfo.retry)}`
    const orgSlug = `shared-teams-e2e-${run}`.toLowerCase()
    const orgOwnerEmail = `shared-org-owner-${run}@vibexp.test`
    const orgOwnerName = `Org Owner ${run}`
    const readerEmail = `shared-reader-${run}@vibexp.test`
    const readerName = `Team Reader ${run}`

    searchToken = `orgbrain${String(stamp)}r${String(testInfo.retry)}`
    blueprintSlug = `org-standards-${run}`.toLowerCase()
    blueprintTitle = `Org Standards ${searchToken}`
    blueprintBodySnippet = `Mandatory organization policy token ${searchToken}`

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
      name: `Shared Teams Journey Org ${run}`,
      slug: orgSlug,
      owner_email: orgOwnerEmail,
    })
    orgId = createdOrg.organization.id

    // 2. Org owner signs in, accepts the owner invitation, and enters the org
    //    via organization devLogin (#1788).
    orgOwnerCtx = await browser.newContext({
      viewport: { width: 1920, height: 1080 },
    })
    orgOwner = await orgOwnerCtx.newPage()
    await devLogin(orgOwner, orgOwnerEmail, orgOwnerName)
    await api(
      orgOwner,
      'POST',
      `/api/v1/invitations/${encodeURIComponent(createdOrg.owner_invitation.token)}/accept`
    )
    await devLogin(orgOwner, orgOwnerEmail, orgOwnerName, {
      organizationId: orgId,
    })

    // 3. Org owner creates team `Org` (with a project + blueprint) and `Product`.
    const createdOrgTeam = await api<{ id?: string; team?: { id?: string } }>(
      orgOwner,
      'POST',
      '/api/v1/teams',
      {
        name: orgTeamName,
        description: 'Organization-wide engineering standards',
        organization_id: orgId,
      }
    )
    orgTeamId = (createdOrgTeam.team?.id ?? createdOrgTeam.id) as string
    expect(orgTeamId).toBeTruthy()

    const createdProductTeam = await api<{
      id?: string
      team?: { id?: string }
    }>(orgOwner, 'POST', '/api/v1/teams', {
      name: productTeamName,
      description: 'Product delivery team',
      organization_id: orgId,
    })
    productTeamId = (createdProductTeam.team?.id ??
      createdProductTeam.id) as string
    expect(productTeamId).toBeTruthy()

    const orgProject = await api<{ id: string }>(
      orgOwner,
      'POST',
      `/api/v1/${orgTeamId}/projects`,
      { name: 'Org Standards', slug: `org-standards-proj-${run}` }
    )
    orgProjectId = orgProject.id

    await api(orgOwner, 'POST', `/api/v1/${orgTeamId}/blueprints`, {
      project_id: orgProjectId,
      slug: blueprintSlug,
      title: blueprintTitle,
      content: `# ${blueprintTitle}\n\n${blueprintBodySnippet}.`,
    })

    // 4. Invite reader as a plain org member assigned only to `Product`.
    await api(orgOwner, 'POST', `/api/v1/organizations/${orgId}/invitations`, {
      emails: [readerEmail],
      role: 'member',
      team_assignments: [{ team_id: productTeamId, role: 'member' }],
    })

    readerCtx = await browser.newContext({
      viewport: { width: 1920, height: 1080 },
    })
    reader = await readerCtx.newPage()
    await devLogin(reader, readerEmail, readerName)
    const { invitations: pending } = await api<{
      invitations: { token: string }[]
    }>(reader, 'GET', '/api/v1/invitations/pending')
    expect(pending.length).toBeGreaterThan(0)
    await api(
      reader,
      'POST',
      `/api/v1/invitations/${encodeURIComponent(pending[0].token)}/accept`
    )
    await devLogin(reader, readerEmail, readerName, {
      organizationId: orgId,
    })
  })

  test.afterAll(async () => {
    try {
      if (HAS_E2E_STACK && orgId) {
        deleteTestOrganization(orgId)
      }
    } finally {
      for (const ctx of [readerCtx, orgOwnerCtx, instanceAdminCtx]) {
        await ctx?.close()
      }
    }
  })

  test('1. org owner shares team Org with all teams via the organization team detail page', async () => {
    await orgOwner.goto(`/organization/teams/${orgTeamId}`)
    await expect(orgOwner).toHaveURL(
      new RegExp(`/organization/teams/${orgTeamId}`),
      { timeout: UI_TIMEOUT }
    )
    await expect(
      orgOwner.getByRole('heading', { name: orgTeamName, level: 1 })
    ).toBeVisible({ timeout: UI_TIMEOUT })

    await orgOwner.getByRole('tab', { name: 'Sharing' }).click()
    await expect(orgOwner.getByTestId('team-sharing-status-badge')).toHaveText(
      'Not shared',
      { timeout: UI_TIMEOUT }
    )

    await orgOwner
      .getByRole('radio', { name: /All teams in this organization/ })
      .check()
    await orgOwner.getByTestId('save-team-sharing-button').click()

    const confirmDialog = orgOwner.getByRole('alertdialog')
    await expect(confirmDialog).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(confirmDialog).toContainText(
      `Share ${orgTeamName} with all teams in this organization?`
    )
    await confirmDialog
      .getByRole('button', { name: 'Share with all teams' })
      .click()

    await expect(orgOwner.getByTestId('team-sharing-status-badge')).toHaveText(
      'Shared · All teams',
      { timeout: UI_TIMEOUT }
    )

    const persisted = await api<{ mode: string }>(
      orgOwner,
      'GET',
      `/api/v1/organizations/${orgId}/teams/${orgTeamId}/sharing`
    )
    expect(persisted.mode).toBe('all')
  })

  test('2. member of another team opens Org under "Shared with you" and reads blueprint read-only', async () => {
    await reader.reload()
    await selectTeamInSwitcher(reader, orgTeamName, 'Shared with you')

    await expect(reader.getByTestId('shared-team-readonly-badge')).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await expect(
      reader.getByTestId('shared-team-readonly-badge')
    ).toContainText('Read-only · Shared team')

    await reader.goto('/blueprints')
    const blueprintLink = reader.getByRole('link', { name: blueprintTitle })
    await expect(blueprintLink).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(
      reader.getByRole('button', { name: /new blueprint|create blueprint/i })
    ).toHaveCount(0)

    await blueprintLink.click()
    await assertReadOnlySharedBlueprint(reader, {
      projectId: orgProjectId,
      slug: blueprintSlug,
      title: blueprintTitle,
      bodySnippet: blueprintBodySnippet,
      teamName: orgTeamName,
    })
  })

  test('3. from their own team, reader finds the shared blueprint in Search and Command Palette and opens it read-only', async () => {
    // Switch back to the reader's member team (`Product`).
    await selectTeamInSwitcher(reader, productTeamName, 'Your teams')
    await expect(reader.getByTestId('shared-team-readonly-badge')).toHaveCount(
      0
    )

    // Search page: shared hit carries the `Org` badge, toggle hides/shows it,
    // and clicking opens it read-only in `Org`.
    await reader.goto('/search')
    await reader.getByLabel('Search query').fill(searchToken)
    await reader
      .locator('#main-content')
      .getByRole('button', { name: 'Search', exact: true })
      .click()

    await expect(
      reader.getByRole('heading', { name: blueprintTitle })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(reader.getByTestId('search-result-shared-team')).toHaveText(
      orgTeamName
    )

    const includeSharedToggle = reader.getByRole('switch', {
      name: 'Include shared teams',
    })
    await expect(includeSharedToggle).toBeChecked()

    // Turning off "Include shared teams" sends include_shared: false and hides shared hits.
    await includeSharedToggle.click()
    await expect(includeSharedToggle).not.toBeChecked()
    await expect(reader).toHaveURL(/include_shared=false/, {
      timeout: UI_TIMEOUT,
    })
    await expect(reader.getByText('No matches found')).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await expect(
      reader.getByRole('heading', { name: blueprintTitle })
    ).toHaveCount(0)

    // Turning it back on restores the shared hit; clicking opens it read-only in `Org`.
    await includeSharedToggle.click()
    await expect(includeSharedToggle).toBeChecked()
    const searchHitLink = reader.getByRole('link', {
      name: new RegExp(blueprintTitle),
    })
    await expect(searchHitLink).toBeVisible({ timeout: UI_TIMEOUT })
    await searchHitLink.click()

    await assertReadOnlySharedBlueprint(reader, {
      projectId: orgProjectId,
      slug: blueprintSlug,
      title: blueprintTitle,
      bodySnippet: blueprintBodySnippet,
      teamName: orgTeamName,
    })

    // Return to `Product` on the dashboard, then open the same shared blueprint
    // from the Command Palette (Ctrl/Cmd+K).
    await selectTeamInSwitcher(reader, productTeamName, 'Your teams')
    await reader.goto('/')
    await expect(reader.getByTestId('shared-team-readonly-badge')).toHaveCount(
      0
    )

    await reader.keyboard.press('Control+k')
    const palette = reader.getByTestId('command-palette')
    await expect(palette).toBeVisible({ timeout: UI_TIMEOUT })

    await palette.getByRole('combobox').fill(searchToken)
    const paletteOption = palette.getByRole('option', {
      name: new RegExp(blueprintTitle),
    })
    await expect(paletteOption).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(
      paletteOption.getByTestId('command-palette-shared-team')
    ).toHaveText(orgTeamName)

    await paletteOption.click()
    await expect(palette).toBeHidden({ timeout: UI_TIMEOUT })

    await assertReadOnlySharedBlueprint(reader, {
      projectId: orgProjectId,
      slug: blueprintSlug,
      title: blueprintTitle,
      bodySnippet: blueprintBodySnippet,
      teamName: orgTeamName,
    })
  })

  test('4. direct API writes by the reader against the shared team return 403', async () => {
    // Positive control: the reader can still read the shared blueprint over REST.
    const readRes = await reader.request.get(
      `/api/v1/${orgTeamId}/blueprints/${orgProjectId}/${blueprintSlug}`
    )
    expect(readRes.status(), await readRes.text()).toBe(200)

    // Writes (create, update, delete) are all refused with 403.
    const createRes = await reader.request.post(
      `/api/v1/${orgTeamId}/blueprints`,
      {
        data: {
          project_id: orgProjectId,
          slug: `reader-forbidden-${searchToken}`,
          title: 'Reader forbidden blueprint',
          content: 'Should be rejected.',
        },
      }
    )
    expect(createRes.status(), await createRes.text()).toBe(403)

    const updateRes = await reader.request.put(
      `/api/v1/${orgTeamId}/blueprints/${orgProjectId}/${blueprintSlug}`,
      {
        data: {
          title: 'Tampered title',
          content: 'Should be rejected.',
        },
      }
    )
    expect(updateRes.status(), await updateRes.text()).toBe(403)

    const deleteRes = await reader.request.delete(
      `/api/v1/${orgTeamId}/blueprints/${orgProjectId}/${blueprintSlug}`
    )
    expect(deleteRes.status(), await deleteRes.text()).toBe(403)
  })

  test('5. turning sharing off immediately revokes reader access and removes shared search hits', async () => {
    await orgOwner.goto(`/organization/teams/${orgTeamId}?tab=sharing`)
    await expect(orgOwner.getByTestId('team-sharing-status-badge')).toHaveText(
      'Shared · All teams',
      { timeout: UI_TIMEOUT }
    )

    await orgOwner.getByRole('radio', { name: /^Off\b/ }).check()
    await orgOwner.getByTestId('save-team-sharing-button').click()
    await expect(orgOwner.getByTestId('team-sharing-status-badge')).toHaveText(
      'Not shared',
      { timeout: UI_TIMEOUT }
    )

    // Direct API access to the formerly shared team is immediately refused.
    const readAfterRevoke = await reader.request.get(
      `/api/v1/${orgTeamId}/blueprints/${orgProjectId}/${blueprintSlug}`
    )
    expect(readAfterRevoke.status(), await readAfterRevoke.text()).toBe(403)

    const { teams: readerTeams } = await api<{ teams: { id: string }[] }>(
      reader,
      'GET',
      `/api/v1/teams?organization_id=${orgId}`
    )
    expect(readerTeams.some(t => t.id === orgTeamId)).toBe(false)

    // Shared search results are immediately gone via API...
    const searchAfterRevoke = await api<{ results: unknown[] }>(
      reader,
      'POST',
      `/api/v1/${productTeamId}/search`,
      { query: searchToken, include_shared: true }
    )
    expect(searchAfterRevoke.results).toEqual([])

    // ...and in the UI: `Org` is gone from TeamSwitcher and Search returns no matches.
    await reader.goto(`/search?q=${encodeURIComponent(searchToken)}`)
    const switcher = await openTeamSwitcher(reader)
    await expect(
      reader.getByRole('group', { name: 'Shared with you' })
    ).toHaveCount(0)
    await expect(
      reader.getByRole('option', { name: orgTeamName, exact: true })
    ).toHaveCount(0)
    await reader.keyboard.press('Escape')
    await expect(switcher).toHaveAttribute('aria-expanded', 'false')

    await selectTeamInSwitcher(reader, productTeamName)
    await expect(reader.getByText('No matches found')).toBeVisible({
      timeout: UI_TIMEOUT,
    })
  })
})
