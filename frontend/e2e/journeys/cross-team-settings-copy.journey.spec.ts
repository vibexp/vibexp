import { expect, test, type BrowserContext, type Page } from '@playwright/test'

import { becomeOrganizationAdmin, devLogin } from '../fixtures/auth'

/**
 * Cross-team settings copy, end to end (issue #838, the ship gate for epic
 * #827). One owner, two teams, custom artifact types only: providers belong to
 * the organization now (#1755, #1762), and the deprecated provider copy is
 * covered by the backend tests.
 *
 *   custom artifact types in team A
 *     -> copied into team B through the settings-page dialog (#833)
 *     -> a type slug team B already owns comes back SKIPPED, not failed
 *     -> Settings › Audit lists the copy, attributed to the actor and the
 *        source team (#832/#836), which spans three services, a migration and
 *        a page.
 *
 * Nothing waits on wall-clock time and nothing is conditional: the collision
 * is seeded before the copy rather than discovered. Scaffolding (teams, types)
 * goes through the API because it is not what is under test.
 */

const stamp = Date.now()
const worker = process.env.TEST_WORKER_INDEX ?? '0'

const OWNER_NAME = 'Copy Owner'

/**
 * Everything a locator matches by NAME is scoped per ATTEMPT, not per file.
 *
 * `describe.serial` re-runs `beforeAll` on a retry, so a second attempt seeds a
 * second pair of teams. With a file-scoped name the source-team picker would
 * then offer two identically named options and the retry would fail on an
 * ambiguity that has nothing to do with the feature — a red ship gate caused by
 * the harness. These are assigned in `beforeAll` from the attempt index.
 */
let SOURCE_TEAM_NAME: string
let DEST_TEAM_NAME: string
/** Present in BOTH teams before the copy runs — this is the skip under test. */
let SHARED_TYPE_SLUG: string
let SHARED_TYPE_NAME: string
/** Present only in the source team — this is the one the copy must add. */
let SOURCE_ONLY_TYPE_SLUG: string
let SOURCE_ONLY_TYPE_NAME: string

/** Combined-stack UI budget, matching the other journeys. */
const UI_TIMEOUT = 20_000

let ownerCtx: BrowserContext
let ownerPage: Page

let sourceTeamId: string
let destTeamId: string

async function api(
  page: Page,
  method: 'GET' | 'POST',
  url: string,
  data?: unknown
): Promise<Record<string, unknown>> {
  const response = await page.request.fetch(url, { method, data })
  const body = await response.text()
  expect(
    response.ok(),
    `${method} ${url} failed: ${String(response.status())} ${body}`
  ).toBe(true)
  return JSON.parse(body) as Record<string, unknown>
}

/**
 * Pin a page's active team from boot. `addInitScript` rather than a post-load
 * localStorage write, which races team hydration — the settings pages read
 * `useTeam().teams` for the source-team picker, and under load a late write
 * leaves the picker empty.
 */
async function pinTeam(page: Page, id: string) {
  await page.addInitScript(tid => {
    localStorage.setItem('vx_current_team_id', tid)
  }, id)
}

/** Open a settings page in the destination team and wait for its own h1. */
async function openDestSettings(
  page: Page,
  path: string,
  heading: string
): Promise<void> {
  await page.goto(`/teams/${destTeamId}/settings/${path}`)
  await expect(
    page.getByRole('heading', { level: 1, name: heading })
  ).toBeVisible({ timeout: UI_TIMEOUT })
}

/** Pick the source team in the shared CopyFromTeamDialog. */
async function chooseSourceTeam(page: Page): Promise<void> {
  await page.getByTestId('source-team-picker').click()
  await page
    .getByTestId('source-team-option')
    .filter({ hasText: SOURCE_TEAM_NAME })
    .click()
}

test.describe.serial('Cross-team settings copy journey', () => {
  test.describe.configure({ timeout: 180_000 })

  test.beforeAll(async ({ browser }, testInfo) => {
    // Fresh identities per attempt too, so the owner's team list is exactly
    // "personal + source + destination" and the picker can never be ambiguous.
    const run = `${worker}-${stamp}-${String(testInfo.retry)}`
    const uniqueEmail = (prefix: string) => `${prefix}_${run}@example.com`
    SOURCE_TEAM_NAME = `Copy Source Team ${run}`
    DEST_TEAM_NAME = `Copy Destination Team ${run}`
    SHARED_TYPE_SLUG = `shared-type-${run}`
    SHARED_TYPE_NAME = `Shared Type ${run}`
    SOURCE_ONLY_TYPE_SLUG = `source-only-type-${run}`
    SOURCE_ONLY_TYPE_NAME = `Source Only Type ${run}`

    ownerCtx = await browser.newContext()
    ownerPage = await ownerCtx.newPage()
    await devLogin(ownerPage, uniqueEmail('e2e_copy_owner'), OWNER_NAME)
    await becomeOrganizationAdmin(ownerPage)

    // Two teams, one owner. Both are created by this user, so the owner may
    // change the settings of each.
    const source = await api(ownerPage, 'POST', '/api/v1/teams', {
      name: SOURCE_TEAM_NAME,
      description: 'Source of the cross-team copy e2e',
    })
    sourceTeamId = ((source.team as { id?: string })?.id ??
      (source.id as string)) as string
    expect(
      sourceTeamId,
      'source team id missing from create response'
    ).toBeTruthy()

    const dest = await api(ownerPage, 'POST', '/api/v1/teams', {
      name: DEST_TEAM_NAME,
      description: 'Destination of the cross-team copy e2e',
    })
    destTeamId = ((dest.team as { id?: string })?.id ??
      (dest.id as string)) as string
    expect(
      destTeamId,
      'destination team id missing from create response'
    ).toBeTruthy()

    // --- Source team configuration (scaffolding, not the behaviour under test).
    for (const type of [
      { slug: SHARED_TYPE_SLUG, name: SHARED_TYPE_NAME },
      { slug: SOURCE_ONLY_TYPE_SLUG, name: SOURCE_ONLY_TYPE_NAME },
    ]) {
      await api(ownerPage, 'POST', `/api/v1/${sourceTeamId}/types`, {
        resource_type: 'artifacts',
        ...type,
      })
    }

    // The collision, seeded deliberately: the destination already owns one of
    // the source's slugs, so the copy has something to skip.
    await api(ownerPage, 'POST', `/api/v1/${destTeamId}/types`, {
      resource_type: 'artifacts',
      slug: SHARED_TYPE_SLUG,
      name: SHARED_TYPE_NAME,
    })

    // The owner works inside the destination team from here on.
    await pinTeam(ownerPage, destTeamId)
  })

  // Optional chaining is not defensive noise: a `beforeAll` that fails partway
  // leaves the context unassigned, and an unguarded `close()` would then
  // throw a TypeError that REPLACES the real setup failure in the report.
  test.afterAll(async () => {
    await ownerCtx?.close()
  })

  test('copying the artifact types skips the slug the destination already owns', async () => {
    await openDestSettings(ownerPage, 'customization', 'Customization')

    await ownerPage.getByTestId('copy-types-button').click()
    await chooseSourceTeam(ownerPage)

    // The preview states the skip BEFORE the copy runs — a skip is a normal
    // outcome the user is told about, not an error they discover afterwards.
    const preview = ownerPage.getByTestId('copy-preview')
    await expect(preview).toContainText(/1 type will be added/i, {
      timeout: UI_TIMEOUT,
    })
    await expect(preview).toContainText(
      /1 already exists here and will be skipped/i
    )
    await expect(ownerPage.getByTestId('copy-preview-add')).toHaveText([
      SOURCE_ONLY_TYPE_NAME,
    ])

    // The response is the contract: a collision is reported in `skipped`, with
    // a 2xx. Armed before the click so the body cannot be missed.
    const copyResponse = ownerPage.waitForResponse(
      response =>
        response.url().includes('/settings/types/copy') &&
        response.request().method() === 'POST'
    )
    await ownerPage.getByTestId('confirm-copy-from-team-button').click()

    const response = await copyResponse
    expect(response.status()).toBe(200)
    const result = (await response.json()) as {
      added_count: number
      skipped_count: number
      added: { slug: string }[]
      skipped: { resource_type: string; slug: string }[]
    }
    expect(result.added_count).toBe(1)
    expect(result.added.map(t => t.slug)).toEqual([SOURCE_ONLY_TYPE_SLUG])
    expect(result.skipped_count).toBe(1)
    expect(result.skipped).toEqual([
      { resource_type: 'artifacts', slug: SHARED_TYPE_SLUG },
    ])

    // And the destination ends up with both, the pre-existing one untouched.
    const types = (await api(
      ownerPage,
      'GET',
      `/api/v1/${destTeamId}/types?resource_type=artifacts`
    )) as { types: { slug: string; is_system?: boolean }[] }
    const custom = types.types
      .filter(t => t.is_system !== true)
      .map(t => t.slug)
      .sort((a, b) => a.localeCompare(b))
    expect(custom).toEqual(
      [SHARED_TYPE_SLUG, SOURCE_ONLY_TYPE_SLUG].sort((a, b) =>
        a.localeCompare(b)
      )
    )
  })

  test('the audit tab lists the copy with its actor and source team', async () => {
    await openDestSettings(ownerPage, 'audit', 'Audit')

    const rows = ownerPage.getByTestId('settings-audit-row')
    await expect(rows).toHaveCount(1, { timeout: UI_TIMEOUT })
    await expect(rows).toContainText('Artifact types')
    await expect(rows).toContainText(OWNER_NAME)
    await expect(rows).toContainText(`from ${SOURCE_TEAM_NAME}`)
    await expect(rows).toContainText(`1 type: ${SOURCE_ONLY_TYPE_SLUG}`)
    // Types carry no credential, so the badge for one must be absent.
    await expect(ownerPage.getByTestId('carried-credential')).toHaveCount(0)
  })
})
