import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, useLocation } from 'react-router'
import { beforeEach, expect, it, vi } from 'vitest'

import { toast } from '@/lib/toast'
import { ApiError } from '@/types/errors'
import { safeRedirect } from '@/utils/urlValidation'

import { organization } from '../../__tests__/fixtures'
import { ORGANIZATION_SETTINGS_CARDS } from '../organization-settings-cards'
import { OrganizationGitHubApp } from '../OrganizationGitHubApp'
import { OrganizationSettingsRoutes } from '../OrganizationSettingsRoutes'

const api = vi.hoisted(() => ({
  getStatus: vi.fn(),
  getInstallUrl: vi.fn(),
  handleCallback: vi.fn(),
  disconnect: vi.fn(),
  getApp: vi.fn(),
  createApp: vi.fn(),
  updateApp: vi.fn(),
  removeApp: vi.fn(),
  validateApp: vi.fn(),
  rotateWebhookToken: vi.fn(),
}))
const forOrganization = vi.hoisted(() => vi.fn())
vi.mock('@/services/githubConnectionApi', () => ({
  organizationGitHubConnectionApi: forOrganization,
}))
vi.mock('@/hooks', () => {
  const trackEvent = vi.fn()
  return { useAnalytics: () => ({ trackEvent }) }
})
vi.mock('@/hooks/useErrorHandler', () => {
  const handleError = vi.fn()
  return { useErrorHandler: () => ({ handleError }) }
})
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock('@/utils/urlValidation', () => ({ safeRedirect: vi.fn() }))

const PAGE = '/organization/settings/github'
const RETURN = `${PAGE}?installation_id=502&setup_action=install&state=st`

const problem = (status: number, code: string) =>
  new ApiError({
    status,
    code,
    title: code,
    detail: code,
    request_id: 'req-1',
    type: 'about:blank',
  } as ConstructorParameters<typeof ApiError>[0])

const app = {
  id: 'cfg-1',
  organization_id: 'org-1',
  app_id: '2',
  app_slug: 'acme-app',
  client_id: 'Iv1.abc',
  has_private_key: true,
  has_client_secret: true,
  has_webhook_secret: true,
  webhook_url: 'https://vibexp.test/api/v1/webhooks/github/tok',
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:00:00Z',
  version: 1,
}
const connected = {
  installed: true,
  suspended: false,
  account_login: 'orgco',
  installation_id: 502,
}

function Location() {
  const { pathname, search } = useLocation()
  return <div data-testid="location">{pathname + search}</div>
}

function renderPage(entry = PAGE) {
  render(
    <MemoryRouter initialEntries={[entry]}>
      <OrganizationGitHubApp organization={organization()} />
      <Location />
    </MemoryRouter>
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  forOrganization.mockReturnValue(api)
  api.getStatus.mockResolvedValue({ installed: false })
  api.getApp.mockResolvedValue(app)
  api.validateApp.mockResolvedValue({ is_valid: true, message: 'ok' })
})

it('registers an App and hands over its webhook secret', async () => {
  const user = userEvent.setup()
  api.getApp
    .mockRejectedValueOnce(problem(409, 'GITHUB_APP_NOT_CONFIGURED'))
    .mockResolvedValue(app)
  api.createApp.mockResolvedValue({ ...app, webhook_secret: 'whsec' })
  renderPage()

  await user.click(
    await screen.findByRole('button', { name: 'Register GitHub App' })
  )
  expect(screen.queryByRole('button', { name: 'Connect GitHub' })).toBeNull()
  const dialog = within(screen.getByRole('dialog'))
  await user.type(dialog.getByLabelText('App ID'), '2')
  await user.type(dialog.getByLabelText('App slug'), 'acme-app')
  await user.type(dialog.getByLabelText('Client ID'), 'Iv1.abc')
  await user.type(dialog.getByLabelText('Client secret'), 'cs')
  await user.type(dialog.getByLabelText('Private key'), 'key')
  await user.click(dialog.getByRole('button', { name: 'Register App' }))

  expect(await screen.findByText('whsec')).toBeInTheDocument()
  expect(forOrganization).toHaveBeenCalledWith('org-1')
})

it.each([
  ['before registering', false],
  ['once an App is registered', true],
])('shows the callback URL of the page it is on %s', async (_name, has) => {
  if (!has) {
    api.getApp.mockRejectedValue(problem(409, 'GITHUB_APP_NOT_CONFIGURED'))
  }
  renderPage()

  expect(
    await screen.findByText(`${window.location.origin}${PAGE}`)
  ).toBeInTheDocument()
  // Nothing on this page may send an organization admin to a team's setup.
  expect(screen.queryByText(/this team/i)).toBeNull()
})

it('says who reaches the repositories before connecting, then goes to GitHub', async () => {
  const user = userEvent.setup()
  const url = 'https://github.com/apps/acme-app/installations/new?state=s'
  api.getInstallUrl.mockResolvedValue({ install_url: url })
  renderPage()

  const connect = await screen.findByRole('button', { name: 'Connect GitHub' })
  const notice = screen.getByTestId('organization-github-notice')
  expect(notice).toHaveTextContent(/private ones included/)
  expect(notice).toHaveTextContent(/Private workspaces never use it/)

  await user.click(connect)
  await user.click(screen.getByRole('button', { name: 'Install GitHub App' }))
  await waitFor(() => {
    expect(safeRedirect).toHaveBeenCalledWith(url, ['github.com'])
  })
})

it('completes the installation when GitHub returns', async () => {
  api.handleCallback.mockResolvedValue({ reconnected: false })
  api.getStatus
    .mockResolvedValueOnce({ installed: false })
    .mockResolvedValue(connected)
  renderPage(`${RETURN}&code=co`)

  expect(await screen.findByText('orgco')).toBeInTheDocument()
  expect(api.handleCallback).toHaveBeenCalledTimes(1)
  expect(api.handleCallback).toHaveBeenCalledWith({
    installation_id: 502,
    setup_action: 'install',
    state: 'st',
    code: 'co',
  })
  await waitFor(() => {
    expect(screen.getByTestId('location').textContent).toBe(PAGE)
  })
})

it.each([
  ['GITHUB_APP_NOT_CONFIGURED', 409, /organization has no GitHub App/],
  ['github_user_auth_not_configured', 503, /no OAuth credentials/],
  ['installation_already_connected', 409, /another team or organization/],
  ['FORBIDDEN', 403, /to the organization/],
])('explains a failed return: %s', async (code, status, message) => {
  api.handleCallback.mockRejectedValue(problem(status, code))
  renderPage(`${RETURN}&code=co`)

  await waitFor(() => {
    expect(toast.error).toHaveBeenCalledWith(expect.stringMatching(message))
  })
})

// The server decides whose state it is. The page sends it only to its own
// organization, and shows a refusal as an error with nothing connected.
it.each([
  ['made for a team', 403, 'FORBIDDEN', /check that the App’s Callback URL/],
  ['unknown or expired', 400, 'invalid_request', /try again/],
  [
    'used before, with a spent code',
    403,
    'installation_not_authorized',
    /cannot administer this installation/,
  ],
])('connects nothing for a state %s', async (_name, status, code, message) => {
  api.handleCallback.mockRejectedValue(problem(status, code))
  renderPage(`${RETURN}&code=co`)

  await waitFor(() => {
    expect(toast.error).toHaveBeenCalledWith(expect.stringMatching(message))
  })
  await waitFor(() => {
    expect(screen.getByTestId('location').textContent).toBe(PAGE)
  })
  expect(api.handleCallback).toHaveBeenCalledTimes(1)
  expect(forOrganization.mock.calls.every(([id]) => id === 'org-1')).toBe(true)
  expect(toast.success).not.toHaveBeenCalled()
  expect(
    screen.getByText('No GitHub account is connected to the organization.')
  ).toBeInTheDocument()
})

it('does not call the server when GitHub returned no code', async () => {
  renderPage(RETURN)

  await waitFor(() => {
    expect(toast.error).toHaveBeenCalledWith(
      expect.stringContaining('Organization → Settings → GitHub App')
    )
  })
  expect(api.handleCallback).not.toHaveBeenCalled()
})

it('disconnects after saying what teams lose', async () => {
  const user = userEvent.setup()
  api.getStatus
    .mockResolvedValueOnce(connected)
    .mockResolvedValue({ installed: false })
  api.disconnect.mockResolvedValue(undefined)
  renderPage()

  await user.click(await screen.findByText('orgco'))
  await user.click(screen.getByRole('button', { name: 'Disconnect GitHub' }))
  const dialog = await screen.findByRole('alertdialog')
  expect(dialog).toHaveTextContent(/teams that use this App/)
  await user.click(within(dialog).getByRole('button', { name: 'Disconnect' }))

  expect(
    await screen.findByText('GitHub disconnected — one more step')
  ).toBeInTheDocument()
  expect(screen.getByText('Organization installation')).toBeInTheDocument()
  expect(api.disconnect).toHaveBeenCalledTimes(1)
})

it.each(ORGANIZATION_SETTINGS_CARDS.map(card => card.href))(
  'has a page behind the card %s',
  href => {
    // Mounted on a path without the section's prefix, as the area does it.
    render(
      <MemoryRouter
        initialEntries={[href.replace('/organization/settings', '')]}
      >
        <OrganizationSettingsRoutes organization={organization()} />
      </MemoryRouter>
    )
    expect(screen.queryByText(/page not found/i)).toBeNull()
  }
)
