import {
  type Browser,
  type BrowserContext,
  expect,
  type Page,
  test,
} from '@playwright/test'

import { ADMIN_EMAIL, ADMIN_NAME } from '../features/admin/admin-emails'
import { becomeOrganizationAdmin, devLogin } from '../fixtures/auth'
import { e2eAppAvailable } from '../helpers/e2eApp'
import { currentOrganization } from '../helpers/organization'
import {
  emailedInvitationLink,
  freshPage,
  type InstanceAuthSnapshot,
  passwordFor,
  RUN_ID,
  restoreInstanceAuth,
  setPolicy,
  snapshotInstanceAuth,
  useMailpit,
  whoAmI,
} from '../helpers/passwordAuth'

/**
 * Organization membership, end to end (#1752, the ship gate of epic #1726).
 *
 *   an org admin creates a team for someone else (Organization > Teams)
 *     -> invites a new address with that team assigned (Organization > Members)
 *     -> the invitee registers through the emailed link and lands in the team
 *     -> the team's owner, a plain org member, staffs it from the directory
 *     -> a plain member is offered no "Create team" and the API refuses it
 *     -> the org admin removes the owner: the team changes owner, the removed
 *        person's live session shows the "no organization" holding page
 *     -> the org admin restores them: workspace back, team NOT back
 *
 * Every step drives the web app and then confirms what the API stored. Each
 * "is not offered" check sits beside a positive one that would fail if the
 * page itself were missing.
 *
 * Isolation: an `instance-journeys` spec (one at a time), because registering
 * through the link needs instance-wide password sign-in and the Mailpit email
 * provider; both are snapshotted before each test and put back after it, pass
 * or fail. Every actor is a per-run account, so removing and restoring never
 * touches anyone another spec relies on, and API assertions filter by those
 * accounts' ids, never by "the newest row".
 *
 * Not covered here: role changes and ownership/workspace transfer (#1747), the
 * 30-day purge (#1748), resend/revoke of invitations (#1750), and the manager
 * view of a team the org admin is not in (#1751); their own tests cover them.
 */
const UI_TIMEOUT = 20_000

interface Actor {
  context: BrowserContext
  page: Page
  id: string
  email: string
  name: string
}

interface OrganizationMember {
  user_id: string
  role: string
  purge_after?: string | null
}

interface OrganizationTeam {
  id: string
  name: string
  owner: { user_id: string }
}

async function getJson<T>(page: Page, url: string): Promise<T> {
  const response = await page.request.get(url)
  expect(response.ok(), `GET ${url}: ${await response.text()}`).toBe(true)
  return (await response.json()) as T
}

/** A dev-login session of its own, so several people can be signed in. */
async function signIn(
  browser: Browser,
  email: string,
  name: string
): Promise<Actor> {
  const context = await browser.newContext({
    viewport: { width: 1920, height: 1080 },
  })
  const page = await context.newPage()
  await devLogin(page, email, name)
  const { id } = await getJson<{ id: string }>(page, '/api/v1/auth/me')
  return { context, page, id, email, name }
}

test.describe.serial('Organization membership journey', () => {
  let snapshot: InstanceAuthSnapshot | undefined
  let organizationId = ''
  let organizationName = ''
  let admin: Actor // A: organization admin
  let owner: Actor // T: plain org member who owns team X
  let member: Actor // M: plain org member
  let teamName = ''
  let teamId = ''
  let tag = ''

  /** One member of the organization by id, or undefined. */
  async function orgMember(
    userId: string,
    status: 'active' | 'removed' = 'active'
  ): Promise<OrganizationMember | undefined> {
    const { members } = await getJson<{ members: OrganizationMember[] }>(
      admin.page,
      `/api/v1/organizations/${organizationId}/members?status=${status}&limit=100&search=${encodeURIComponent(tag)}`
    )
    return members.find(m => m.user_id === userId)
  }

  /** Team X as the organization's team list reports it. */
  async function orgTeam(): Promise<OrganizationTeam | undefined> {
    const { teams } = await getJson<{ teams: OrganizationTeam[] }>(
      admin.page,
      `/api/v1/organizations/${organizationId}/teams?search=${encodeURIComponent(teamName)}`
    )
    return teams.find(t => t.id === teamId)
  }

  /** The role `page`'s user holds in team X, or undefined when not in it. */
  async function roleInTeam(page: Page): Promise<string | undefined> {
    const { teams } = await getJson<{ teams: { id: string; role: string }[] }>(
      page,
      '/api/v1/teams'
    )
    return teams.find(t => t.id === teamId)?.role
  }

  async function openMembers(page: Page): Promise<void> {
    await page.goto('/organization/members')
    await expect(
      page.getByRole('heading', { name: organizationName, level: 1 })
    ).toBeVisible({ timeout: UI_TIMEOUT })
  }

  async function searchMembers(page: Page, text: string): Promise<void> {
    await page.getByLabel('Search members').fill(text)
    await expect(page).toHaveURL(/[?&]search=/)
  }

  test.beforeAll(async ({ browser }, testInfo) => {
    if (!e2eAppAvailable()) return
    // Retry-safe names: a retry starts from new accounts and a new team.
    tag = `orgjourney${RUN_ID}r${String(testInfo.retry)}`
    teamName = `E2E Org Team ${tag}`
    admin = await signIn(browser, `${tag}-admin@vibexp.test`, `Admin ${tag}`)
    await becomeOrganizationAdmin(admin.page)
    owner = await signIn(browser, `${tag}-owner@vibexp.test`, `Owner ${tag}`)
    member = await signIn(browser, `${tag}-member@vibexp.test`, `Member ${tag}`)
    ;({ id: organizationId, name: organizationName } =
      await currentOrganization(admin.page))
    expect((await orgMember(admin.id))?.role).toBe('admin')
    expect((await orgMember(owner.id))?.role).toBe('member')
    expect((await orgMember(member.id))?.role).toBe('member')
  })

  test.afterAll(async () => {
    for (const actor of [admin, owner, member]) {
      await actor?.context.close()
    }
  })

  test.beforeEach(async ({ page }) => {
    snapshot = undefined
    test.skip(!e2eAppAvailable(), 'needs the docker e2e stack (make e2e)')
    await devLogin(page, ADMIN_EMAIL, ADMIN_NAME)
    snapshot = await snapshotInstanceAuth(page)
    await setPolicy(page, {
      password_login_enabled: true,
      registration_mode: 'open',
    })
    await useMailpit(page)
  })

  // In afterEach, not a finally in the test: it also runs after a timeout.
  test.afterEach(async ({ page }) => {
    if (snapshot) await restoreInstanceAuth(page, snapshot)
  })

  test('1. an org admin creates a team owned by someone else', async () => {
    const page = admin.page
    await page.goto('/organization/teams')
    await page.getByTestId('org-create-team-button').click()
    const dialog = page.getByRole('dialog', { name: 'Create New Team' })
    await dialog.getByTestId('team-name-input').fill(teamName)

    await dialog.getByTestId('team-owner-picker').click()
    await page.getByPlaceholder('Search name or email…').fill(owner.email)
    await page.getByRole('option').filter({ hasText: owner.email }).click()
    await expect(dialog.getByTestId('team-owner-picker')).toContainText(
      owner.email
    )
    await dialog.getByTestId('submit-create-team-button').click()
    await expect(dialog).toBeHidden({ timeout: UI_TIMEOUT })

    await page.getByLabel('Search teams').fill(teamName)
    const row = page.getByRole('row').filter({ hasText: teamName })
    await expect(row).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(row).toContainText(owner.email)

    const { teams } = await getJson<{ teams: OrganizationTeam[] }>(
      page,
      `/api/v1/organizations/${organizationId}/teams?search=${encodeURIComponent(teamName)}`
    )
    const created = teams.find(t => t.name === teamName)
    expect(created, 'the team is not in the organization').toBeTruthy()
    teamId = created!.id
    expect(created!.owner.user_id).toBe(owner.id)
    expect(await roleInTeam(owner.page)).toBe('owner')
  })

  test('2. an invitee registers through the link and lands in the team', async ({
    browser,
  }) => {
    test.setTimeout(120_000)
    const invitee = `${tag}-invitee@vibexp.test`
    const page = admin.page

    await openMembers(page)
    await page.getByTestId('org-invite-button').click()
    const dialog = page.getByRole('dialog', { name: 'Invite people' })
    await dialog.getByLabel('Email addresses').fill(invitee)
    await expect(dialog.getByLabel('Role in the organization')).toContainText(
      'Member'
    )
    await dialog.getByTestId('invite-add-team').click()
    await dialog.getByRole('combobox', { name: 'Team 1', exact: true }).click()
    await page.getByRole('option', { name: teamName, exact: true }).click()
    await expect(
      dialog.getByRole('combobox', { name: 'Role in team 1', exact: true })
    ).toContainText('Member')
    await dialog.getByTestId('org-invite-submit').click()
    await expect(dialog).toBeHidden({ timeout: UI_TIMEOUT })
    const pendingRow = page
      .getByTestId('org-invitations')
      .getByRole('row')
      .filter({ hasText: invitee })
    await expect(pendingRow).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(pendingRow).toContainText(teamName)

    const link = await emailedInvitationLink(invitee)
    const { context, page: person } = await freshPage(browser)
    try {
      await person.goto(link)
      const preview = person.getByTestId('invitation-preview')
      await expect(preview).toContainText(organizationName, {
        timeout: UI_TIMEOUT,
      })
      await expect(preview).toContainText(teamName)
      await expect(preview).toContainText('Member')
      await expect(preview).toContainText(invitee)

      const form = person.getByRole('form', { name: 'Create your account' })
      const password = passwordFor(`org-invitee-${tag}`)
      await form.getByLabel('Name (optional)').fill(`Invitee ${tag}`)
      await form.getByLabel('Password', { exact: true }).fill(password)
      await form.getByLabel('Repeat the password').fill(password)
      await form
        .getByRole('button', { name: 'Create account and join' })
        .click()

      await expect(person).toHaveURL(new RegExp(`/teams/${teamId}`), {
        timeout: UI_TIMEOUT,
      })
      await expect(
        person.getByText(`Welcome to ${organizationName}`)
      ).toBeVisible({ timeout: UI_TIMEOUT })
      expect(await whoAmI(person)).toBe(invitee)

      const { id: inviteeId } = await getJson<{ id: string }>(
        person,
        '/api/v1/auth/me'
      )
      expect((await orgMember(inviteeId))?.role).toBe('member')
      expect(await roleInTeam(person)).toBe('member')
    } finally {
      await context.close()
    }
  })

  test('3. the team owner adds an organization member from the directory', async () => {
    const page = owner.page
    await page.goto(`/teams/${teamId}`)
    await page.getByTestId('add-members-button').click()
    const dialog = page.getByRole('dialog', { name: 'Add members' })
    const search = dialog.getByTestId('add-members-search')
    await expect(search).toBeVisible({ timeout: UI_TIMEOUT })
    // The picker searches the directory; there is nothing to type an address
    // into (#1816 replaced invite-by-email).
    await expect(dialog.locator('textarea')).toHaveCount(0)
    await expect(dialog.locator('input[type="email"]')).toHaveCount(0)

    await search.fill(member.email)
    await dialog
      .getByRole('checkbox', { name: `Select ${member.name}` })
      .click()
    await dialog.getByTestId('add-members-submit').click()
    await expect(dialog).toBeHidden({ timeout: UI_TIMEOUT })

    await expect(
      page.getByTestId('team-member-row').filter({ hasText: member.email })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    const { members } = await getJson<{
      members: { user_id: string; role: string }[]
    }>(page, `/api/v1/teams/${teamId}/members?limit=100`)
    expect(members.find(m => m.user_id === member.id)?.role).toBe('member')
    await expect.poll(() => roleInTeam(member.page)).toBe('member')
  })

  test('4. a plain member cannot create a team', async () => {
    await admin.page.goto('/teams')
    await expect(admin.page.getByTestId('create-team-button')).toBeVisible({
      timeout: UI_TIMEOUT,
    })

    await member.page.goto('/teams')
    // The page loaded with the member's team in it, so the missing control is
    // a decision and not an empty page.
    await expect(
      member.page.getByTestId('team-row').filter({ hasText: teamName })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(member.page.getByTestId('create-team-button')).toHaveCount(0)
    await expect(
      member.page.getByRole('button', { name: 'Create team' })
    ).toHaveCount(0)

    const refused = await member.page.request.post('/api/v1/teams', {
      data: { name: `E2E Refused ${tag}`, description: 'must not exist' },
    })
    expect(refused.status(), await refused.text()).toBe(403)
  })

  test('5. removing the owner moves the team and cuts their session', async () => {
    const page = admin.page
    await openMembers(page)
    await searchMembers(page, owner.email)
    const row = page.getByRole('row').filter({ hasText: owner.email })
    await expect(row).toBeVisible({ timeout: UI_TIMEOUT })
    await row.getByRole('button', { name: `Remove ${owner.name}` }).click()

    const dialog = page.getByRole('dialog')
    await expect(dialog.getByTestId('owned-teams-list')).toContainText(
      teamName,
      { timeout: UI_TIMEOUT }
    )
    await expect(dialog.getByTestId('workspace-hold-notice')).toContainText(
      'purged after 30 days'
    )
    await dialog.getByTestId('confirm-remove-member').click()
    await expect(dialog).toBeHidden({ timeout: UI_TIMEOUT })
    await expect(
      page.getByRole('row').filter({ hasText: owner.email })
    ).toHaveCount(0, { timeout: UI_TIMEOUT })
    expect(await orgMember(owner.id)).toBeUndefined()

    await page.getByRole('tab', { name: 'Removed' }).click()
    await expect(page).toHaveURL(/tab=removed/)
    const removed = page.getByRole('row').filter({ hasText: owner.email })
    await expect(removed).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(removed.getByTestId('org-member-purge-date')).not.toHaveText(
      '—'
    )
    expect((await orgMember(owner.id, 'removed'))?.purge_after).toBeTruthy()

    // The team passed to the admin who removed its owner.
    await expect
      .poll(async () => (await orgTeam())?.owner.user_id)
      .toBe(admin.id)
    await page.goto('/organization/teams')
    await page.getByLabel('Search teams').fill(teamName)
    const teamRow = page.getByRole('row').filter({ hasText: teamName })
    await expect(teamRow).toContainText(admin.email, { timeout: UI_TIMEOUT })

    // The removed person's open session loses the workspace.
    await owner.page.reload()
    await expect(
      owner.page.getByText('You are not a member of any organization')
    ).toBeVisible({ timeout: UI_TIMEOUT })
    await expect(owner.page.getByTestId('team-switcher')).toHaveCount(0)
    const lost = await owner.page.request.get(`/api/v1/teams/${teamId}`)
    // The non-member answer: the team does not exist for them (as on
    // getTeam's 404).
    expect(lost.status(), await lost.text()).toBe(404)
  })

  test('6. restoring the owner gives back the workspace, not the team', async () => {
    const page = admin.page
    await page.goto('/organization/members?tab=removed')
    await searchMembers(page, owner.email)
    const removed = page.getByRole('row').filter({ hasText: owner.email })
    await expect(removed).toBeVisible({ timeout: UI_TIMEOUT })
    await removed.getByRole('button', { name: `Restore ${owner.name}` }).click()
    await page
      .getByRole('alertdialog')
      .getByRole('button', { name: 'Restore' })
      .click()
    await expect(removed).toHaveCount(0, { timeout: UI_TIMEOUT })

    await page.getByRole('tab', { name: 'Members' }).click()
    await expect(
      page.getByRole('row').filter({ hasText: owner.email })
    ).toBeVisible({ timeout: UI_TIMEOUT })
    expect((await orgMember(owner.id))?.role).toBe('member')

    // Their page was still on team X, which they are no longer in; the
    // workspace itself is where a restored member lands.
    await owner.page.goto('/')
    await expect(owner.page.getByTestId('team-switcher')).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await expect(
      owner.page.getByText('You are not a member of any organization')
    ).toHaveCount(0)

    // Documented on restoreOrganizationMember: former team memberships are
    // not restored, and the team keeps its new owner.
    expect(await roleInTeam(owner.page)).toBeUndefined()
    expect((await orgTeam())?.owner.user_id).toBe(admin.id)
  })
})
