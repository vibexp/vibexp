import { test, expect, devLogin } from '../../fixtures/auth'

import { ADMIN_EMAIL, ADMIN_NAME } from './admin-emails'

/**
 * Instance-admin happy path (#317, epic #309): an admin sees the Admin Portal
 * menu entry and the dashboard. The record pages live in the organization since
 * #1777: members → member detail → teams → team configuration.
 */
test.describe('Admin portal — happy path', () => {
  test('an instance admin can browse the dashboard, members, and teams', async ({
    page,
  }) => {
    await devLogin(page, ADMIN_EMAIL, ADMIN_NAME)

    // The Admin Portal entry is visible in the user menu for an instance admin.
    await page.getByTestId('user-menu').click()
    const adminItem = page.getByRole('menuitem', { name: 'Admin Portal' })
    await expect(adminItem).toBeVisible()
    await adminItem.click()

    // Lands on the instance-admin dashboard. Assert the chrome AdminShell
    // actually renders (#456 replaced AdminLayout): the page <h1> comes from
    // `adminSectionFor(pathname)`, which is "Dashboard" on /admin, while
    // "Admin Portal" survives only as the header brand text. Scope that one to
    // the banner — UserMenu renders an "Admin Portal" item with the same string.
    await expect(page).toHaveURL(/\/admin$/)
    await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible()
    await expect(
      page.getByRole('banner').getByText('Admin Portal')
    ).toBeVisible()
    // Case-insensitive: #458 moved this to "Backend version <v>" and getByText
    // is case-sensitive, which is what hid this second staleness behind the
    // first one.
    await expect(page.getByText(/Backend version/i)).toBeVisible()

    // The admin area links to no record pages.
    const nav = page.getByRole('navigation', { name: 'Admin sections' })
    await expect(
      nav.getByRole('link', { name: 'Audit', exact: true })
    ).toBeVisible()
    await expect(nav.getByRole('link', { name: 'Users' })).toHaveCount(0)
    await expect(nav.getByRole('link', { name: 'Teams' })).toHaveCount(0)

    // Members list → the admin's own row → member detail → Teams tab.
    await page.goto('/organization/members')
    // Search first: the list is paged and other specs add members.
    await page.getByPlaceholder('Search name or email…').fill(ADMIN_EMAIL)
    // Exact match: nonadmin-e2e@vibexp.test contains admin-e2e@vibexp.test as a
    // substring, so a non-exact getByText would match both rows.
    await page
      .getByRole('row')
      .filter({ has: page.getByText(ADMIN_EMAIL, { exact: true }) })
      .getByRole('link')
      .first()
      .click()
    await expect(page).toHaveURL(/\/organization\/members\/[^/?]+$/)
    await page.getByRole('tab', { name: 'Teams' }).click()
    await expect(page).toHaveURL(/\/organization\/members\/[^/]+\?tab=teams$/)
    await expect(
      page.getByRole('heading', { name: 'Team memberships' })
    ).toBeVisible()

    // Teams list → a team of its own → its configuration page (member list).
    const name = `E2E Admin Happy ${Date.now().toString(36)}`
    const created = await page.request.post('/api/v1/teams', { data: { name } })
    expect(created.ok(), await created.text()).toBe(true)
    await page.goto('/organization/teams')
    await page.getByPlaceholder('Search teams…').fill(name)
    await page.getByRole('button', { name: `Actions for ${name}` }).click()
    await page.getByRole('menuitem', { name: 'View configuration' }).click()
    await expect(page).toHaveURL(/\/organization\/teams\/[^/]+$/)
    await expect(page.getByRole('heading', { name: 'Members' })).toBeVisible()
  })
})
