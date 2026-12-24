import {
  type Browser,
  type BrowserContext,
  type Download,
  expect,
  type Locator,
  type Page,
  test,
} from '@playwright/test'
import { readFile } from 'node:fs/promises'

import { ADMIN_EMAIL, ADMIN_NAME } from '../features/admin/admin-emails'
import { devLogin } from '../fixtures/auth'

/**
 * The audit log, end to end (issue #1519, epic #1510).
 *
 * A per-run user signs in with dev login. As the instance admin, the Audit tab
 * filtered by that user and the operation shows the event with the right actor
 * and outcome; the URL carries both filters and a reload reproduces the list;
 * the detail drawer shows the event; and the CSV export of that filter matches
 * the visible rows one-for-one.
 *
 * The Audit tab is the instance's log (#1771): an event of an organization, here
 * a team created by the admin, is in the organization's log and not on the tab.
 *
 * ## Isolation
 *
 * Every spec in the run writes audit events in parallel, so this one never
 * reads "the newest row": it filters by its own per-run actor
 * (`e2e-audit-<run>@vibexp.test`), whose events nobody else can create.
 *
 * ## Waiting
 *
 * Events are recorded asynchronously (a worker pool persists them after the
 * request returns), so every "the row is there" assertion polls: reload the
 * list until it holds what is expected.
 */

const UI_TIMEOUT = 20_000
/** Long enough for the async recorder under a loaded CI stack. */
const EVENT_TIMEOUT = 30_000

/** The export's columns, in order; #1737 appended `organization_id`. */
const CSV_COLUMNS = [
  'created_at',
  'operation',
  'outcome',
  'source',
  'actor_type',
  'actor_email',
  'actor_name',
  'actor_user_id',
  'team_name',
  'team_id',
  'project_name',
  'project_id',
  'resource_type',
  'resource_name',
  'resource_id',
  'assistant_name',
  'api_key_name',
  'ip',
  'user_agent',
  'request_id',
  'metadata',
  'organization_id',
]

/**
 * RFC 4180 rows: quoted fields may hold commas, doubled quotes and line
 * breaks (the metadata column is quoted JSON). Good enough for the export,
 * which this spec controls; not a general CSV parser.
 */
function parseCsv(text: string): string[][] {
  const rows: string[][] = []
  let row: string[] = []
  let field = ''
  let quoted = false
  for (let i = 0; i < text.length; i++) {
    const ch = text[i]
    if (quoted) {
      if (ch === '"' && text[i + 1] === '"') {
        field += '"'
        i++
      } else if (ch === '"') {
        quoted = false
      } else {
        field += ch
      }
    } else if (ch === '"') {
      quoted = true
    } else if (ch === ',') {
      row.push(field)
      field = ''
    } else if (ch === '\n' || ch === '\r') {
      if (ch === '\r' && text[i + 1] === '\n') i++
      row.push(field)
      rows.push(row)
      row = []
      field = ''
    } else {
      field += ch
    }
  }
  if (field !== '' || row.length > 0) {
    row.push(field)
    rows.push(row)
  }
  return rows
}

async function signedInPage(
  browser: Browser,
  email: string,
  name: string
): Promise<{ context: BrowserContext; page: Page }> {
  const context = await browser.newContext({
    acceptDownloads: true,
    viewport: { width: 1440, height: 900 },
  })
  const page = await context.newPage()
  await devLogin(page, email, name)
  return { context, page }
}

/** The signed-in user's id, from the session. */
async function userIdOf(page: Page): Promise<string> {
  const response = await page.request.get('/api/v1/auth/me')
  expect(response.status()).toBe(200)
  const me = (await response.json()) as { id?: string }
  expect(me.id, 'auth/me returned no id').toBeTruthy()
  return me.id as string
}

/** The organization whose audit log the signed-in user may read. */
async function auditedOrganizationOf(page: Page): Promise<string> {
  const response = await page.request.get('/api/v1/organizations')
  expect(response.status()).toBe(200)
  const { organizations } = (await response.json()) as {
    organizations: { id: string; permissions: string[] }[]
  }
  const readable = organizations.find(organization =>
    organization.permissions.includes('org.audit.read')
  )
  expect(readable, 'the admin may read no audit log').toBeTruthy()
  return (readable as { id: string }).id
}

/** The audit table's body rows (the phone-width cards are hidden here). */
function auditRows(page: Page): Locator {
  return page.getByRole('table').locator('tbody tr')
}

/** Reload the audit list until `check` holds: events land asynchronously. */
async function untilListed(
  page: Page,
  check: () => Promise<void>
): Promise<void> {
  await expect(async () => {
    await page.reload()
    await expect(page.getByRole('table')).toBeVisible({ timeout: 5_000 })
    await check()
  }).toPass({ timeout: EVENT_TIMEOUT, intervals: [1_000, 2_000, 3_000] })
}

/** Click Export CSV and read the download. */
async function exportCsv(page: Page): Promise<{
  filename: string
  rows: string[][]
}> {
  const [download]: [Download, void] = await Promise.all([
    page.waitForEvent('download', { timeout: UI_TIMEOUT }),
    page.getByRole('button', { name: 'Export CSV' }).click(),
  ])
  const path = await download.path()
  const text = await readFile(path, 'utf8')
  return { filename: download.suggestedFilename(), rows: parseCsv(text) }
}

const AUDIT_SETTINGS_PATH = '/api/v1/admin/settings/audit-log'

interface AuditLogSettings {
  source: 'instance' | 'default'
  values: { retention_weeks: number; capture_ip_ua: boolean }
}

async function readAuditSettings(page: Page): Promise<AuditLogSettings> {
  const response = await page.request.get(AUDIT_SETTINGS_PATH)
  expect(response.status()).toBe(200)
  return (await response.json()) as AuditLogSettings
}

/**
 * Put the audit-log settings back to what `original` read: the stored values,
 * or a reset when the built-in defaults applied. `capture_ip_ua` is written
 * back exactly as found; this journey never changes it.
 */
async function restoreAuditSettings(
  page: Page,
  original: AuditLogSettings
): Promise<void> {
  const response =
    original.source === 'default'
      ? await page.request.delete(AUDIT_SETTINGS_PATH)
      : await page.request.put(AUDIT_SETTINGS_PATH, { data: original.values })
  expect(response.ok(), `restore failed: ${String(response.status())}`).toBe(
    true
  )
  const after = await readAuditSettings(page)
  expect(after.source).toBe(original.source)
  expect(after.values).toEqual(original.values)
}

test.describe.serial('Admin → Audit', () => {
  let userContext: BrowserContext | undefined
  let adminContext: BrowserContext | undefined

  test.afterEach(async () => {
    await userContext?.close()
    await adminContext?.close()
  })

  test('a user’s sign-in shows up, filters, opens and exports', async ({
    browser,
  }, testInfo) => {
    test.setTimeout(180_000)

    const run = `${String(testInfo.workerIndex)}-${Date.now().toString(36)}-${String(testInfo.retry)}`
    const userEmail = `e2e-audit-${run}@vibexp.test`
    const userName = `Audit Journey ${run}`

    // --- The per-run actor signs in ---
    const user = await signedInPage(browser, userEmail, userName)
    userContext = user.context
    const userId = await userIdOf(user.page)

    // --- As the admin, open Admin → Audit from the sidebar ----------------
    const admin = await signedInPage(browser, ADMIN_EMAIL, ADMIN_NAME)
    adminContext = admin.context
    const page = admin.page
    await page.goto('/admin')
    await page
      .getByRole('navigation', { name: 'Admin sections' })
      .getByRole('link', { name: 'Audit', exact: true })
      .click()
    await expect(page).toHaveURL(/\/admin\/audit$/)
    await expect(
      page.getByRole('heading', { name: 'Audit', level: 1 })
    ).toBeVisible()

    // --- Filter by the per-run user through the user picker --------------
    await page.getByRole('combobox', { name: 'Filter by user' }).click()
    await page.getByPlaceholder('Search name or email…').fill(userEmail)
    await page.getByRole('option', { name: new RegExp(userName) }).click()
    await expect(page).toHaveURL(new RegExp(`actor_user_id=${userId}`))
    await expect(
      page.getByRole('combobox', { name: 'Filter by user' })
    ).toHaveText(userName)

    // The sign-in is there, and nothing but this user's.
    const signInRow = auditRows(page).filter({ hasText: 'Signed in' })
    await untilListed(page, async () => {
      await expect(signInRow).toHaveCount(1)
    })
    await expect(signInRow).toContainText(userName)
    await expect(signInRow).toContainText('Success')
    for (const row of await auditRows(page).all()) {
      await expect(row).toContainText(userName)
    }

    // --- Narrow to the sign-in with the operation filter -----------------
    await page.getByRole('combobox', { name: 'Filter by operation' }).click()
    await page.getByPlaceholder('Search operations…').fill('Signed in')
    await page.getByRole('option', { name: 'Signed in' }).click()
    await page.keyboard.press('Escape')
    await expect(page).toHaveURL(/operation=auth\.login/)
    await expect(auditRows(page)).toHaveCount(1, { timeout: UI_TIMEOUT })
    await expect(auditRows(page).first()).toContainText(userName)

    // The URL carries both filters, so a reload reproduces the list.
    const filtered = new URL(page.url())
    expect(filtered.searchParams.get('actor_user_id')).toBe(userId)
    expect(filtered.searchParams.get('operation')).toBe('auth.login')
    await page.reload()
    await expect(auditRows(page)).toHaveCount(1, { timeout: UI_TIMEOUT })
    await expect(auditRows(page).first()).toContainText(userName)
    await expect(
      page.getByRole('combobox', { name: 'Filter by user' })
    ).toHaveText(userName, { timeout: UI_TIMEOUT })
    await expect(
      page.getByRole('combobox', { name: 'Filter by operation' })
    ).toHaveText('Signed in')

    // --- The detail drawer ------------------------------------------------
    await auditRows(page).first().click()
    const drawer = page.getByRole('dialog')
    await expect(drawer).toBeVisible()
    await expect(
      drawer.getByRole('heading', { name: 'Signed in' })
    ).toBeVisible()
    await expect(drawer).toContainText('auth.login')
    await expect(drawer).toContainText(userEmail)
    await expect(drawer).toContainText(userId)
    await page.keyboard.press('Escape')
    await expect(drawer).toBeHidden()

    // --- The export of that filter matches the visible rows --------------
    const visible = await auditRows(page).count()
    const csv = await exportCsv(page)
    expect(csv.filename).toMatch(/^admin-audit-\d{8}\.csv$/)
    expect(csv.rows[0]).toEqual(CSV_COLUMNS)
    const data = csv.rows.slice(1)
    expect(data).toHaveLength(visible)
    const col = (name: string) => CSV_COLUMNS.indexOf(name)
    for (const record of data) {
      expect(record).toHaveLength(CSV_COLUMNS.length)
      expect(record[col('operation')]).toBe('auth.login')
      expect(record[col('actor_email')]).toBe(userEmail)
      expect(record[col('actor_user_id')]).toBe(userId)
      expect(record[col('outcome')]).toBe('success')
      expect(record[col('organization_id')]).toBe('')
    }
  })

  test('an organization’s event is in its own log, not in the instance’s', async ({
    browser,
  }, testInfo) => {
    test.setTimeout(120_000)

    const admin = await signedInPage(browser, ADMIN_EMAIL, ADMIN_NAME)
    adminContext = admin.context
    const page = admin.page
    const organizationId = await auditedOrganizationOf(page)
    const name = `Audit team ${String(testInfo.workerIndex)}-${Date.now().toString(36)}`
    const created = await page.request.post('/api/v1/teams', { data: { name } })
    expect(created.ok(), await created.text()).toBe(true)

    // Polled, as events land asynchronously. Once it is here it is recorded, so
    // its absence below means it was left out, not that it is late.
    const query = new URLSearchParams({ operation: 'team.created', q: name })
    const organizationLog = `/api/v1/organizations/${organizationId}/audit-events`
    await expect(async () => {
      const response = await page.request.get(
        `${organizationLog}?${query.toString()}`
      )
      expect(response.status()).toBe(200)
      const { items } = (await response.json()) as {
        items: { resource_name: string; organization_id: string }[]
      }
      expect(items).toHaveLength(1)
      expect(items[0].resource_name).toBe(name)
      expect(items[0].organization_id).toBe(organizationId)
    }).toPass({ timeout: EVENT_TIMEOUT, intervals: [1_000, 2_000, 3_000] })

    const params = new URLSearchParams({
      operation: 'team.created',
      search: name,
    })
    await page.goto(`/admin/audit?${params.toString()}`)
    await expect(
      page.getByText('No audit events match these filters')
    ).toBeVisible({ timeout: UI_TIMEOUT })
  })

  test('a retention change is saved, in the change history and in the audit log', async ({
    browser,
  }) => {
    test.setTimeout(120_000)

    const admin = await signedInPage(browser, ADMIN_EMAIL, ADMIN_NAME)
    adminContext = admin.context
    const page = admin.page
    const adminId = await userIdOf(page)
    const original = await readAuditSettings(page)
    const before = original.values.retention_weeks
    // In 1..52 and never equal to the value found.
    const retention = (before % 52) + 1
    // Over built-in defaults the snapshot's "before" side is null, which the
    // drawer names instead of printing a number.
    const oldShown =
      original.source === 'default' ? 'Built-in defaults' : String(before)

    try {
      // --- Audit tab → "Audit settings" → Settings → Audit log ---------------
      await page.goto('/admin/audit')
      await page.getByRole('link', { name: 'Audit settings' }).click()
      await expect(page).toHaveURL(/\/admin\/settings\/audit-log$/)
      const field = page.getByLabel('Retention', { exact: true })
      await expect(field).toHaveValue(String(before), { timeout: UI_TIMEOUT })

      await field.fill(String(retention))
      await page.getByRole('button', { name: 'Save changes' }).click()
      await expect(page.getByTestId('instance-settings-source')).toHaveText(
        'Customized',
        { timeout: UI_TIMEOUT }
      )

      // The change history shows this save, old → new.
      // The newest entry, unfiltered: a retry saves the same old → new pair,
      // so filtering first could match the previous attempt's entry.
      const newest = page.getByTestId('instance-audit-log-audit-entry').first()
      await expect(newest).toContainText('Saved', { timeout: UI_TIMEOUT })
      await expect(newest).toContainText(
        new RegExp(
          `Retention \\(weeks\\).*\\b${String(before)}\\b.*→ ${String(retention)}\\b`
        )
      )

      // --- The change is itself an audit event ------------------------------
      await page.goto(
        `/admin/audit?actor_user_id=${adminId}&operation=audit.settings.updated`
      )
      const rows = auditRows(page).filter({ hasText: 'Audit settings updated' })
      // Newest first; reopen until this save's event (old → new) is the one.
      await expect(async () => {
        await page.reload()
        await expect(rows.first()).toBeVisible({ timeout: 5_000 })
        await rows.first().click()
        const drawer = page.getByRole('dialog')
        await expect(drawer).toContainText('audit.settings.updated')
        // The row also reads "changed to" for screen readers.
        await expect(
          drawer
            .getByRole('list', { name: 'Changes' })
            .getByRole('listitem')
            .filter({ hasText: 'retention_weeks' })
        ).toHaveText(
          new RegExp(
            `retention_weeks:\\s*${oldShown}\\s*→\\s*changed to\\s*${String(retention)}$`
          )
        )
      }).toPass({ timeout: EVENT_TIMEOUT, intervals: [1_000, 2_000, 3_000] })
    } finally {
      // Pass or fail, put the shared singleton back and verify it.
      await restoreAuditSettings(page, original)
    }
  })
})
