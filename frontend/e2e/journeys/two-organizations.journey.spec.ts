import { type BrowserContext, expect, type Page, test } from '@playwright/test'

import { ADMIN_EMAIL, ADMIN_NAME } from '../features/admin/admin-emails'
import { completeOnboarding, devLogin } from '../fixtures/auth'
import { e2eAppAvailable } from '../helpers/e2eApp'
import {
  deleteTestOrganization,
  e2eStackAvailable,
} from '../helpers/e2eDatabase'
import {
  expectIssuerReady,
  ISSUER_CLIENT,
  ISSUER_URL,
  resetIssuer,
  scriptUser,
  signInWithProvider,
} from '../helpers/fakeIssuer'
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
 * Two organizations on one instance, end to end (#1788, ship gate for epic #1729).
 *
 *   instance admin creates a second organization and invites its owner
 *     -> instance admin sees only the organization list and counts
 *     -> owner registers through the emailed link, adds a model provider,
 *        creates a team + prompt, and invites a new member and a dual-org user
 *     -> dual-org user switches between both organizations and never sees the
 *        other's data; devLogin({ organizationId }) enters the chosen org;
 *        an API key bound to one org is refused on the other
 *     -> sign-up without an invitation is refused while two orgs exist
 *
 * Isolation: an `instance-journeys` spec (one at a time). `afterAll` removes
 * the temporary second organization and restores the instance auth snapshot so
 * subsequent projects (`password-journeys`) see a single-organization instance.
 */

const UI_TIMEOUT = 20_000
const PROVIDER_BASE_URL =
  process.env.E2E_LLM_PROVIDER_URL ?? 'http://llm-test-provider:9002/v1'
const OIDC_PROVIDER_SLUG = 'e2e-two-org-oidc'

interface Actor {
  context: BrowserContext
  page: Page
  id: string
  email: string
  name: string
}

async function getJson<T>(page: Page, url: string): Promise<T> {
  const response = await page.request.get(url)
  expect(response.ok(), `GET ${url}: ${await response.text()}`).toBe(true)
  return (await response.json()) as T
}

async function createPromptInTeam(
  page: Page,
  teamId: string,
  title: string
): Promise<string> {
  const { projects } = await getJson<{ projects: { id: string }[] }>(
    page,
    `/api/v1/${teamId}/projects`
  )
  let projectId = projects[0]?.id
  if (!projectId) {
    const createProj = await page.request.post(`/api/v1/${teamId}/projects`, {
      data: {
        name: 'Default Project',
        description: 'E2E project',
      },
    })
    expect(createProj.ok(), await createProj.text()).toBe(true)
    projectId = ((await createProj.json()) as { id: string }).id
  }
  const slug = title
    .toLowerCase()
    .replaceAll(/[^a-z0-9]+/g, '-')
    .replaceAll(/^-|-$/g, '')
  const res = await page.request.post(`/api/v1/${teamId}/prompts`, {
    data: {
      name: title,
      slug,
      description: 'Two-org isolation fixture',
      body: `Secret body for ${title}`,
      project_id: projectId,
    },
  })
  expect(res.ok(), await res.text()).toBe(true)
  return ((await res.json()) as { id: string }).id
}

async function deleteTestProviders(admin: Page): Promise<void> {
  const list = await admin.request.get('/api/v1/admin/settings/auth/providers')
  expect(
    list.ok(),
    `list auth providers failed: ${String(list.status())}`
  ).toBe(true)
  const { providers } = (await list.json()) as {
    providers: { id: string; slug: string }[]
  }
  for (const p of providers) {
    if (p.slug === OIDC_PROVIDER_SLUG) {
      const delRes = await admin.request.delete(
        `/api/v1/admin/settings/auth/providers/${p.id}?confirm_lockout_risk=true`
      )
      expect(delRes.status(), `delete test provider ${p.id} failed`).toBe(204)
    }
  }
}

test.describe.serial('Two organizations on one instance journey', () => {
  let snapshot: InstanceAuthSnapshot | undefined
  let admin: Actor
  let ownerCtx: BrowserContext | undefined
  let dualUser: Actor
  let defaultOrgId = ''
  let defaultOrgName = ''
  let betaOrgId = ''
  let betaOrgName = ''
  let betaOrgSlug = ''
  let betaTeamId = ''
  let betaTeamName = ''
  let orgAPromptTitle = ''
  let orgBPromptTitle = ''
  let orgATeamId = ''
  let tag = ''

  test.beforeAll(async ({ browser }, testInfo) => {
    if (!e2eAppAvailable() || !e2eStackAvailable()) return
    tag = `twoorg${RUN_ID}r${String(testInfo.retry)}`
    betaOrgName = `Beta Org ${tag}`
    betaOrgSlug = `beta-${tag}`.toLowerCase()
    betaTeamName = `Beta Team ${tag}`
    orgAPromptTitle = `Org A Secret ${tag}`
    orgBPromptTitle = `Org B Secret ${tag}`

    const adminCtx = await browser.newContext({
      viewport: { width: 1920, height: 1080 },
    })
    const adminPage = await adminCtx.newPage()
    await devLogin(adminPage, ADMIN_EMAIL, ADMIN_NAME)
    const adminMe = await getJson<{ id: string }>(adminPage, '/api/v1/auth/me')
    admin = {
      context: adminCtx,
      page: adminPage,
      id: adminMe.id,
      email: ADMIN_EMAIL,
      name: ADMIN_NAME,
    }
    ;({ id: defaultOrgId, name: defaultOrgName } =
      await currentOrganization(adminPage))

    snapshot = await snapshotInstanceAuth(adminPage)
    await setPolicy(adminPage, {
      password_login_enabled: true,
      registration_mode: 'open',
    })
    await useMailpit(adminPage)

    // Seed dual-org user in the default organization with a private prompt.
    const dualCtx = await browser.newContext({
      viewport: { width: 1920, height: 1080 },
    })
    const dualPage = await dualCtx.newPage()
    const dualEmail = `${tag}-dual@vibexp.test`
    const dualName = `Dual ${tag}`
    await devLogin(dualPage, dualEmail, dualName)
    const dualMe = await getJson<{ id: string }>(dualPage, '/api/v1/auth/me')
    dualUser = {
      context: dualCtx,
      page: dualPage,
      id: dualMe.id,
      email: dualEmail,
      name: dualName,
    }
    const { teams: dualOrgATeams } = await getJson<{ teams: { id: string }[] }>(
      dualPage,
      `/api/v1/teams?organization_id=${defaultOrgId}`
    )
    expect(dualOrgATeams.length).toBeGreaterThan(0)
    orgATeamId = dualOrgATeams[0].id
    await createPromptInTeam(dualPage, orgATeamId, orgAPromptTitle)
  })

  test.afterAll(async () => {
    try {
      if (admin?.page) {
        await deleteTestProviders(admin.page)
        await resetIssuer(admin.page.request).catch(() => undefined)
      }
      if (e2eStackAvailable()) {
        if (!betaOrgId && admin?.page && betaOrgSlug) {
          const listRes = await admin.page.request.get(
            '/api/v1/admin/organizations'
          )
          if (listRes.ok()) {
            const { organizations } = (await listRes.json()) as {
              organizations: { id: string; slug: string }[]
            }
            betaOrgId =
              organizations.find(o => o.slug === betaOrgSlug)?.id ?? ''
          }
        }
        if (betaOrgId) {
          deleteTestOrganization(betaOrgId)
        }
      }
      if (admin?.page && snapshot) {
        await restoreInstanceAuth(admin.page, snapshot)
      }
    } finally {
      for (const ctx of [ownerCtx, dualUser?.context, admin?.context]) {
        await ctx?.close()
      }
    }
  })

  test('1. instance admin creates a second organization and sees only org list and counts', async () => {
    test.skip(
      !e2eAppAvailable() || !e2eStackAvailable(),
      'needs the docker e2e stack (make e2e)'
    )
    const page = admin.page
    await page.goto('/admin/organizations')
    await expect(
      page.getByRole('heading', { name: 'Organizations', level: 1 })
    ).toBeVisible({ timeout: UI_TIMEOUT })

    // Instance admin sidebar no longer exposes instance-wide Users/Teams/Projects lists.
    const nav = page.getByRole('navigation')
    await expect(nav.getByRole('link', { name: 'Organizations' })).toBeVisible()
    await expect(nav.getByRole('link', { name: 'Users' })).toHaveCount(0)
    await expect(nav.getByRole('link', { name: 'Teams' })).toHaveCount(0)
    await expect(nav.getByRole('link', { name: 'Projects' })).toHaveCount(0)

    await page.getByRole('button', { name: 'Create organization' }).click()
    const dialog = page.getByRole('dialog', { name: 'Create organization' })
    await dialog.getByLabel('Name').fill(betaOrgName)
    await dialog.getByLabel('Slug').fill(betaOrgSlug)
    await dialog.getByLabel('Owner email').fill(`${tag}-owner@vibexp.test`)
    await dialog.getByRole('button', { name: 'Create organization' }).click()

    const createdDialog = page.getByRole('dialog', {
      name: 'Organization created',
    })
    await expect(createdDialog).toBeVisible({ timeout: UI_TIMEOUT })
    await createdDialog.getByRole('button', { name: 'Done' }).click()
    await expect(createdDialog).toBeHidden({ timeout: UI_TIMEOUT })

    await expect(
      page.getByRole('row').filter({ hasText: betaOrgName })
    ).toBeVisible({
      timeout: UI_TIMEOUT,
    })

    // Confirm admin API returns organization list + usage counts only (no prompts/content).
    const adminOrgsRes = await page.request.get('/api/v1/admin/organizations')
    expect(adminOrgsRes.ok()).toBe(true)
    const rawBody = await adminOrgsRes.text()
    expect(rawBody).not.toContain(orgAPromptTitle)
    const { organizations } = JSON.parse(rawBody) as {
      organizations: {
        id: string
        name: string
        slug: string
        usage: { members: number; teams: number }
      }[]
    }
    const created = organizations.find(o => o.slug === betaOrgSlug)
    expect(created, 'created organization not found in admin list').toBeTruthy()
    betaOrgId = created!.id
    expect(typeof created!.usage.members).toBe('number')
    expect(typeof created!.usage.teams).toBe('number')
  })

  test('2. owner registers, sets a provider, creates a team and invites members', async ({
    browser,
  }) => {
    test.setTimeout(120_000)
    test.skip(
      !e2eAppAvailable() || !e2eStackAvailable(),
      'needs the docker e2e stack (make e2e)'
    )
    const ownerEmail = `${tag}-owner@vibexp.test`
    const ownerLink = await emailedInvitationLink(ownerEmail)
    const { context: createdOwnerCtx, page: ownerPage } =
      await freshPage(browser)
    ownerCtx = createdOwnerCtx

    await ownerPage.goto(ownerLink)
    const preview = ownerPage.getByTestId('invitation-preview')
    await expect(preview).toContainText(betaOrgName, { timeout: UI_TIMEOUT })
    await expect(preview).toContainText('Owner')

    const form = ownerPage.getByRole('form', { name: 'Create your account' })
    const ownerPassword = passwordFor(`beta-owner-${tag}`)
    await form.getByLabel('Name (optional)').fill(`Beta Owner ${tag}`)
    await form.getByLabel('Password', { exact: true }).fill(ownerPassword)
    await form.getByLabel('Repeat the password').fill(ownerPassword)
    await form.getByRole('button', { name: 'Create account and join' }).click()
    await expect(ownerPage).not.toHaveURL(/\/invitations\/accept\//, {
      timeout: UI_TIMEOUT,
    })
    await completeOnboarding(ownerPage)
    expect(await whoAmI(ownerPage)).toBe(ownerEmail)

    // Owner configures a model provider for Beta Org.
    const providerRes = await ownerPage.request.post(
      `/api/v1/organizations/${betaOrgId}/settings/model-providers`,
      {
        data: {
          name: `Beta Provider ${tag}`,
          provider_type: 'openai',
          model: 'e2e-stub-model',
          base_url: PROVIDER_BASE_URL,
          api_key: 'e2e-beta-key',
          is_default: true,
        },
      }
    )
    expect(providerRes.ok(), await providerRes.text()).toBe(true)

    // Default org does NOT see Beta Org's provider.
    const defaultProviders = await getJson<{ name: string }[]>(
      admin.page,
      `/api/v1/organizations/${defaultOrgId}/settings/model-providers`
    )
    expect(defaultProviders.some(p => p.name === `Beta Provider ${tag}`)).toBe(
      false
    )

    // Owner creates a team in Beta Org via UI.
    await ownerPage.goto('/organization/teams')
    await ownerPage.getByTestId('org-create-team-button').click()
    const teamDialog = ownerPage.getByRole('dialog', {
      name: 'Create New Team',
    })
    await teamDialog.getByTestId('team-name-input').fill(betaTeamName)
    await teamDialog.getByTestId('submit-create-team-button').click()
    await expect(teamDialog).toBeHidden({ timeout: UI_TIMEOUT })

    const { teams: betaTeams } = await getJson<{
      teams: { id: string; name: string }[]
    }>(
      ownerPage,
      `/api/v1/organizations/${betaOrgId}/teams?search=${encodeURIComponent(betaTeamName)}`
    )
    const createdTeam = betaTeams.find(t => t.name === betaTeamName)
    expect(createdTeam, 'Beta team not found').toBeTruthy()
    betaTeamId = createdTeam!.id

    await createPromptInTeam(ownerPage, betaTeamId, orgBPromptTitle)

    // Owner invites a brand-new member AND the dual-org user to Beta Org with Beta Team.
    const newMemberEmail = `${tag}-member@vibexp.test`
    const inviteRes = await ownerPage.request.post(
      `/api/v1/organizations/${betaOrgId}/invitations`,
      {
        data: {
          emails: [newMemberEmail, dualUser.email],
          role: 'member',
          team_assignments: [{ team_id: betaTeamId, role: 'member' }],
        },
      }
    )
    expect(inviteRes.ok(), await inviteRes.text()).toBe(true)

    // New member registers through the emailed invitation link and lands in Beta Team.
    const memberLink = await emailedInvitationLink(newMemberEmail)
    const { context: memberCtx, page: memberPage } = await freshPage(browser)
    try {
      await memberPage.goto(memberLink)
      const memberForm = memberPage.getByRole('form', {
        name: 'Create your account',
      })
      const memberPassword = passwordFor(`beta-member-${tag}`)
      await memberForm.getByLabel('Name (optional)').fill(`Beta Member ${tag}`)
      await memberForm
        .getByLabel('Password', { exact: true })
        .fill(memberPassword)
      await memberForm.getByLabel('Repeat the password').fill(memberPassword)
      await memberForm
        .getByRole('button', { name: 'Create account and join' })
        .click()
      await expect(memberPage).toHaveURL(new RegExp(`/teams/${betaTeamId}`), {
        timeout: UI_TIMEOUT,
      })
      expect(await whoAmI(memberPage)).toBe(newMemberEmail)
    } finally {
      await memberCtx.close()
    }
  })

  test('3. dual-org user switches between orgs with full isolation and API keys are org-bound', async ({
    browser,
  }) => {
    test.setTimeout(90_000)
    test.skip(
      !e2eAppAvailable() || !e2eStackAvailable(),
      'needs the docker e2e stack (make e2e)'
    )
    const page = dualUser.page

    // Dual-org user accepts the Beta Org invitation.
    const dualInviteLink = await emailedInvitationLink(dualUser.email)
    const token = dualInviteLink.split('/invitations/accept/')[1]
    const acceptRes = await page.request.post(
      `/api/v1/invitations/${token}/accept`
    )
    expect(acceptRes.ok(), await acceptRes.text()).toBe(true)

    // Reload and verify the OrganizationSwitcher is visible.
    await page.goto('/')
    const switcher = page.getByTestId('organization-switcher')
    await expect(switcher).toBeVisible({ timeout: UI_TIMEOUT })

    // Switch to Beta Org via the switcher UI.
    await switcher.click()
    await page.getByRole('option', { name: betaOrgName }).click()
    await expect(switcher).toContainText(betaOrgName, { timeout: UI_TIMEOUT })

    // In Beta Org: sees Beta Team & Org B prompt, never Org A's prompt.
    const betaTeamsRes = await getJson<{
      teams: { id: string; name: string }[]
    }>(page, `/api/v1/teams?organization_id=${betaOrgId}`)
    expect(betaTeamsRes.teams.some(t => t.id === betaTeamId)).toBe(true)
    expect(betaTeamsRes.teams.some(t => t.id === orgATeamId)).toBe(false)

    await page.goto('/prompts')
    // Select Beta Team in Beta Org's team switcher.
    await page.getByTestId('team-switcher').click()
    await page.getByRole('option', { name: betaTeamName }).click()
    await expect(page.getByText(orgBPromptTitle)).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await expect(page.getByText(orgAPromptTitle)).toHaveCount(0)

    // Switch back to Default Org via the switcher UI.
    await switcher.click()
    await page.getByRole('option', { name: defaultOrgName }).click()
    await expect(switcher).toContainText(defaultOrgName, {
      timeout: UI_TIMEOUT,
    })

    await page.goto('/prompts')
    await expect(page.getByText(orgAPromptTitle)).toBeVisible({
      timeout: UI_TIMEOUT,
    })
    await expect(page.getByText(orgBPromptTitle)).toHaveCount(0)

    // Verify devLogin({ organizationId }) lands directly in Beta Org.
    const { context: chosenCtx, page: chosenPage } = await freshPage(browser)
    try {
      await devLogin(chosenPage, dualUser.email, dualUser.name, {
        organizationId: betaOrgId,
      })
      await expect(
        chosenPage.getByTestId('organization-switcher')
      ).toContainText(betaOrgName, { timeout: UI_TIMEOUT })
    } finally {
      await chosenCtx.close()
    }

    // Create an API key bound to Default Org and verify cross-org refusal.
    const keyRes = await page.request.post('/api/v1/api-keys', {
      data: {
        name: `org-a-key-${tag}`,
        integration_codes: ['cli'],
        organization_id: defaultOrgId,
      },
    })
    expect(keyRes.ok(), await keyRes.text()).toBe(true)
    const { full_key: apiKey } = (await keyRes.json()) as { full_key: string }
    expect(apiKey).toBeTruthy()

    const { context: apiCtx, page: apiPage } = await freshPage(browser)
    try {
      const allowed = await apiPage.request.get(
        `/api/v1/${orgATeamId}/prompts`,
        { headers: { Authorization: `Bearer ${apiKey}` } }
      )
      expect(allowed.status()).toBe(200)

      const refused = await apiPage.request.get(
        `/api/v1/${betaTeamId}/prompts`,
        { headers: { Authorization: `Bearer ${apiKey}` } }
      )
      expect([403, 404]).toContain(refused.status())
    } finally {
      await apiCtx.close()
    }
  })

  test('4. sign-up without an invitation is refused while two organizations exist', async ({
    browser,
  }) => {
    test.setTimeout(90_000)
    test.skip(
      !e2eAppAvailable() || !e2eStackAvailable(),
      'needs the docker e2e stack (make e2e)'
    )
    await expectIssuerReady(admin.page.request)
    await resetIssuer(admin.page.request)
    await deleteTestProviders(admin.page)

    const createProv = await admin.page.request.post(
      '/api/v1/admin/settings/auth/providers',
      {
        data: {
          slug: OIDC_PROVIDER_SLUG,
          display_name: 'Two Org E2E OIDC',
          type: 'oidc',
          enabled: true,
          sort_order: 99,
          issuer_url: ISSUER_URL,
          client_id: ISSUER_CLIENT.id,
          client_secret: ISSUER_CLIENT.secret,
        },
      }
    )
    expect(createProv.ok(), await createProv.text()).toBe(true)

    const uninvitedEmail = `${tag}-uninvited@vibexp.test`
    await scriptUser(admin.page.request, {
      sub: `sub-${tag}-uninvited`,
      email: uninvitedEmail,
    })

    const { context, page } = await freshPage(browser)
    try {
      await signInWithProvider(page, 'Two Org E2E OIDC')
      await expect(page).toHaveURL(
        /\/auth\/callback\?.*error=registration_closed/,
        {
          timeout: UI_TIMEOUT,
        }
      )
      const meRes = await page.request.get('/api/v1/auth/me')
      expect(meRes.status()).toBe(401)
    } finally {
      await context.close()
      await resetIssuer(admin.page.request)
      await deleteTestProviders(admin.page)
    }
  })
})
