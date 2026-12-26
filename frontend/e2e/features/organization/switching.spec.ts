import { request } from '@playwright/test'

import { expect, type Page, test } from '../../fixtures/auth'
import { ADMIN_EMAIL, ADMIN_NAME } from '../admin/admin-emails'

/**
 * Switching between two organizations (#1785): what the workspace shows, the
 * back button, a reload, a team address of the other organization, and which
 * organization a new API key belongs to. The second organization is created by
 * the instance admin with the page's user as its first owner.
 */

interface Organization {
  id: string
  name: string
  default_team_id: string
}

async function organizationsOf(page: Page): Promise<Organization[]> {
  const response = await page.request.get('/api/v1/auth/me')
  expect(response.ok(), `auth/me failed: ${response.status()}`).toBe(true)
  return ((await response.json()) as { organizations: Organization[] })
    .organizations
}

/** Creates an organization owned by `email`; returns its invitation's token. */
async function createOrganization(
  page: Page,
  name: string,
  slug: string
): Promise<string> {
  const me = await page.request.get('/api/v1/auth/me')
  const { email } = (await me.json()) as { email: string }
  const admin = await request.newContext({
    baseURL: new URL(page.url()).origin,
  })
  try {
    await expect(async () => {
      const login = await admin.post('/api/v1/auth/dev/login', {
        data: { email: ADMIN_EMAIL, name: ADMIN_NAME },
      })
      expect(login.ok(), `admin login failed: ${login.status()}`).toBe(true)
    }).toPass({ timeout: 15_000 })
    const created = await admin.post('/api/v1/admin/organizations', {
      data: { name, slug, owner_email: email },
    })
    expect(created.ok(), await created.text()).toBe(true)
    const body = (await created.json()) as {
      owner_invitation: { token: string }
    }
    return body.owner_invitation.token
  } finally {
    await admin.dispose()
  }
}

async function createMemory(
  page: Page,
  teamId: string,
  title: string
): Promise<void> {
  const projects = await page.request.get(`/api/v1/${teamId}/projects`)
  expect(projects.ok(), await projects.text()).toBe(true)
  const [project] = ((await projects.json()) as { projects: { id: string }[] })
    .projects
  const memory = await page.request.post(`/api/v1/${teamId}/memories`, {
    data: { project_id: project.id, title, text: `${title} text` },
  })
  expect(memory.ok(), await memory.text()).toBe(true)
}

test('a member of two organizations switches between them', async ({
  authenticatedPage: page,
}) => {
  test.setTimeout(120_000)
  const tag = `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`
  const secondName = `Globex ${tag}`
  const switcher = page.getByTestId('organization-switcher')
  const switchTo = async (name: string) => {
    await switcher.click()
    await page.getByRole('option', { name }).click()
    await expect(page).toHaveURL(url => url.pathname === '/')
    await expect(switcher).toContainText(name)
  }

  // One organization: no trace of the switcher.
  await page.goto('/memories')
  await expect(page.getByTestId('team-switcher').first()).toBeVisible()
  await expect(switcher).toHaveCount(0)

  // Accepting the invitation enters the second organization.
  const token = await createOrganization(page, secondName, `globex-${tag}`)
  await page.goto(`/invitations/accept/${token}`)
  await page.getByRole('button', { name: /accept invitation/i }).click()
  await expect(page).toHaveURL(/\/teams\//)
  await expect(switcher).toContainText(secondName)

  const organizations = await organizationsOf(page)
  const second = organizations.find(o => o.name === secondName)
  const first = organizations.find(o => o.name !== secondName)
  if (!first || !second) throw new Error('expected two organizations')
  const firstMemory = `First ${tag}`
  const secondMemory = `Second ${tag}`
  await createMemory(page, first.default_team_id, firstMemory)
  await createMemory(page, second.default_team_id, secondMemory)

  // Each organization shows its own memories.
  await switchTo(first.name)
  await page.goto('/memories')
  await expect(page.getByText(firstMemory).first()).toBeVisible()
  await expect(page.getByText(secondMemory)).toHaveCount(0)

  // After switching, the back button returns to the address, not to the data.
  await switchTo(second.name)
  await page.goBack()
  await expect(page).toHaveURL(/\/memories/)
  await expect(page.getByText(secondMemory).first()).toBeVisible()
  await expect(page.getByText(firstMemory)).toHaveCount(0)

  // It survives a reload.
  await page.reload()
  await expect(switcher).toContainText(second.name)
  await expect(page.getByText(secondMemory).first()).toBeVisible()

  // A new API key belongs to it, and the dialog says so.
  await page.goto('/settings/api-keys')
  await page.getByTestId('create-api-key-button').click()
  await expect(page.getByRole('dialog')).toContainText(second.name)
  await page.getByTestId('api-key-name-input').fill(`Key ${tag}`)
  await page.getByTestId('integration-checkbox-cli').check()
  await page.getByTestId('submit-create-api-key-button').click()
  await page.getByTestId('close-api-key-modal-button').click()
  await expect(
    page.getByTestId('api-key-item').filter({ hasText: `Key ${tag}` })
  ).toContainText(second.name)

  // A team of the other organization is named as such and opens after a switch.
  await page.goto(`/teams/${first.default_team_id}`)
  await expect(
    page.getByText(`This team belongs to ${first.name}`)
  ).toBeVisible()
  await page.getByRole('button', { name: `Switch to ${first.name}` }).click()
  await expect(switcher).toContainText(first.name)
  await expect(page).toHaveURL(new RegExp(`/teams/${first.default_team_id}`))
  await expect(page.getByTestId('team-switcher').first()).toBeVisible()
})
