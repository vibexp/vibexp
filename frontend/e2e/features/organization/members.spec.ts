import { request } from '@playwright/test'

import {
  expect,
  orgAdminTest,
  type Page,
  test,
  uniqueEmail,
} from '../../fixtures/auth'

/**
 * Smoke: the Organization area's Members page (#1749).
 *
 * A plain member sees the directory and none of the admin controls; an
 * organization admin changes a member's role, removes them (the confirmation
 * spells out the 30-day workspace hold) and finds them under Removed with a
 * purge date, then restores them. Controls follow the server's `permissions`
 * array; the fixtures only decide which role the server grants.
 */

interface Me {
  id: string
  organizations: { id: string; name: string }[]
}

async function me(page: Page): Promise<Me> {
  const response = await page.request.get('/api/v1/auth/me')
  expect(response.ok(), `auth/me failed: ${response.status()}`).toBe(true)
  return (await response.json()) as Me
}

/**
 * Signs a second person in, in a context of its own, so they become a member
 * of the organization without touching the page's session.
 */
async function createMember(page: Page, email: string, name: string) {
  const other = await request.newContext({
    baseURL: new URL(page.url()).origin,
  })
  try {
    const login = await other.post('/api/v1/auth/dev/login', {
      data: { email, name },
    })
    expect(login.ok(), `member login failed: ${login.status()}`).toBe(true)
  } finally {
    await other.dispose()
  }
}

async function memberRole(
  page: Page,
  organizationId: string,
  email: string,
  status: 'active' | 'removed' = 'active'
): Promise<string | undefined> {
  const response = await page.request.get(
    `/api/v1/organizations/${organizationId}/members`,
    { params: { search: email, status } }
  )
  expect(response.ok(), await response.text()).toBe(true)
  const { members } = (await response.json()) as {
    members: { email: string; role: string }[]
  }
  return members.find(m => m.email === email)?.role
}

async function openMembers(page: Page, organizationName: string) {
  await page.goto('/organization')
  await page.waitForURL(/\/organization\/members/)
  await expect(
    page.getByRole('heading', { name: organizationName, level: 1 })
  ).toBeVisible({ timeout: 10000 })
}

async function search(page: Page, text: string) {
  await page.getByLabel('Search members').fill(text)
  // The search reaches the URL once the debounce fires.
  await expect(page).toHaveURL(/[?&]search=/)
}

function rowOf(page: Page, email: string) {
  return page.getByRole('row').filter({ hasText: email })
}

test.describe('Organization members', () => {
  test('a member sees the directory without admin controls', async ({
    authenticatedPage: page,
  }) => {
    const { organizations } = await me(page)
    const email = uniqueEmail('org_peer')
    await createMember(page, email, 'Org Peer')

    await openMembers(page, organizations[0].name)
    // The nav entry leads here too.
    await expect(
      page.getByRole('link', { name: 'Organization' }).first()
    ).toBeVisible()

    await search(page, email)
    const row = rowOf(page, email)
    await expect(row).toBeVisible({ timeout: 10000 })
    await expect(row).toContainText('Member')

    // The role select specifically: the sidebar's team switcher is a combobox
    // too.
    await expect(page.getByTestId('org-member-role-select')).toHaveCount(0)
    await expect(page.getByTestId('org-member-remove')).toHaveCount(0)
    await expect(page.getByRole('tab', { name: 'Removed' })).toHaveCount(0)
  })
})

orgAdminTest.describe('Organization members (admin)', () => {
  orgAdminTest(
    'an admin changes a role, removes and restores a member',
    async ({ authenticatedPage: page }) => {
      const { organizations } = await me(page)
      const org = organizations[0]
      const email = uniqueEmail('org_target')
      const name = `Target ${Date.now().toString(36)}`
      await createMember(page, email, name)

      await openMembers(page, org.name)
      // An admin gets the tabs; the same control the member test proves absent.
      await expect(page.getByRole('tab', { name: 'Removed' })).toBeVisible()
      await search(page, email)
      const row = rowOf(page, email)
      await expect(row).toBeVisible({ timeout: 10000 })

      // Change the role.
      await row
        .getByRole('combobox', { name: `Change role for ${name}` })
        .click()
      await page.getByRole('option', { name: 'Admin' }).click()
      await expect
        .poll(() => memberRole(page, org.id, email), { timeout: 10000 })
        .toBe('admin')

      // Remove, reading the consequences first.
      await row.getByRole('button', { name: `Remove ${name}` }).click()
      const dialog = page.getByRole('dialog')
      await expect(dialog.getByTestId('owned-teams-none')).toBeVisible({
        timeout: 10000,
      })
      await expect(dialog.getByTestId('workspace-hold-notice')).toContainText(
        'purged after 30 days'
      )
      await dialog.getByTestId('confirm-remove-member').click()
      await expect(dialog).toBeHidden({ timeout: 10000 })
      await expect(rowOf(page, email)).toHaveCount(0, { timeout: 10000 })
      expect(await memberRole(page, org.id, email)).toBeUndefined()

      // Listed under Removed with a purge date.
      await page.getByRole('tab', { name: 'Removed' }).click()
      await expect(page).toHaveURL(/tab=removed/)
      const removed = rowOf(page, email)
      await expect(removed).toBeVisible({ timeout: 10000 })
      await expect(removed.getByTestId('org-member-purge-date')).not.toHaveText(
        '—'
      )

      // Restore: back in the active list with the role they had.
      await removed.getByRole('button', { name: `Restore ${name}` }).click()
      await page
        .getByRole('alertdialog')
        .getByRole('button', { name: 'Restore' })
        .click()
      await expect(rowOf(page, email)).toHaveCount(0, { timeout: 10000 })
      await expect
        .poll(() => memberRole(page, org.id, email), { timeout: 10000 })
        .toBe('admin')
    }
  )
})
