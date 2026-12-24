import { render, screen, waitFor } from '@testing-library/react'
import { userEvent } from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import type { MockInstance } from 'vitest'

import { ApiError } from '@/types/errors'
import type { OAuthConsentDetails } from '@/types/oauth'

// ---------------------------------------------------------------------------
// Mocks (set up before importing the component under test)
// ---------------------------------------------------------------------------

let mockLogin: string | null = 'login-abc'

vi.mock('react-router', async () => {
  const actual =
    await vi.importActual<typeof import('react-router')>('react-router')
  return {
    ...actual,
    useSearchParams: () => [new URLSearchParams({ login: mockLogin ?? '' })],
  }
})

const mockGetConsent = vi.hoisted(() => vi.fn())
const mockAttach = vi.hoisted(() => vi.fn())
const mockSubmitConsent = vi.hoisted(() => vi.fn())

vi.mock('@/services/oauthService', () => ({
  oauthService: {
    getConsent: (...args: unknown[]) => mockGetConsent(...args),
    attach: (...args: unknown[]) => mockAttach(...args),
    submitConsent: (...args: unknown[]) => mockSubmitConsent(...args),
  },
}))

const mockHardRedirect = vi.hoisted(() => vi.fn())

vi.mock('@/utils/navigation', () => ({
  hardRedirect: (...args: unknown[]) => mockHardRedirect(...args),
}))

// ---------------------------------------------------------------------------
// Imports after mocks
// ---------------------------------------------------------------------------

import {
  deriveSiteInfo,
  EMPTY_SITE_INFO,
  type SiteInfo,
} from '@/features/site-info/siteInfo'
import { SiteInfoContext } from '@/features/site-info/SiteInfoContext'

import { OAuthConsentPage } from './OAuthConsentPage'

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

const buildDetails = (
  overrides: Partial<OAuthConsentDetails> = {}
): OAuthConsentDetails => ({
  authenticated: true,
  client_name: 'Claude Code',
  redirect_host: 'claude.ai',
  scopes: ['mcp'],
  organizations: [{ id: 'org-1', name: 'Acme' }],
  csrf: 'csrf-token-123',
  ...overrides,
})

const unauthorizedError = () =>
  new ApiError({
    type: 'about:blank',
    title: 'Unauthorized',
    status: 401,
    detail: 'authentication required',
    code: 'AUTH_REQUIRED',
    request_id: '',
    timestamp: '2026-06-29T00:00:00Z',
  })

function renderPage() {
  return render(
    <MemoryRouter>
      <OAuthConsentPage />
    </MemoryRouter>
  )
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe('OAuthConsentPage', () => {
  let consoleErrorSpy: MockInstance

  beforeEach(() => {
    vi.clearAllMocks()
    // Radix Select needs these; jsdom has neither.
    Element.prototype.hasPointerCapture = () => false
    Element.prototype.scrollIntoView = () => {}
    mockLogin = 'login-abc'
    consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  afterEach(() => {
    consoleErrorSpy.mockRestore()
  })

  it('renders the request details and Approve/Deny when already authenticated', async () => {
    mockGetConsent.mockResolvedValueOnce(buildDetails())

    renderPage()

    expect(
      await screen.findByRole('button', { name: /approve/i })
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /deny/i })).toBeInTheDocument()
    expect(screen.getAllByText('Claude Code').length).toBeGreaterThan(0)
    expect(screen.getByText('claude.ai')).toBeInTheDocument()
    expect(screen.getByText('mcp')).toBeInTheDocument()
    expect(mockGetConsent).toHaveBeenCalledWith('login-abc')
    // Already bound — no attach needed.
    expect(mockAttach).not.toHaveBeenCalled()
  })

  it('asks which organization when the user belongs to several', async () => {
    const user = userEvent.setup()
    mockGetConsent.mockResolvedValueOnce(
      buildDetails({
        organizations: [
          { id: 'org-1', name: 'Acme' },
          { id: 'org-2', name: 'Globex' },
        ],
      })
    )
    mockSubmitConsent.mockResolvedValueOnce({ redirect_to: 'https://c/cb' })
    renderPage()

    const approve = await screen.findByRole('button', { name: /approve/i })
    expect(approve).toBeDisabled()
    expect(screen.getByRole('button', { name: /deny/i })).toBeEnabled()

    await user.click(screen.getByRole('combobox', { name: 'Organization' }))
    await user.click(await screen.findByRole('option', { name: 'Globex' }))
    await user.click(approve)

    expect(mockSubmitConsent).toHaveBeenCalledWith(
      'login-abc',
      'csrf-token-123',
      'approve',
      'org-2'
    )
  })

  it('names the only organization instead of asking', async () => {
    mockGetConsent.mockResolvedValueOnce(buildDetails())
    renderPage()

    expect(
      await screen.findByRole('button', { name: /approve/i })
    ).toBeEnabled()
    expect(screen.getByText('Acme')).toBeInTheDocument()
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument()
  })

  it('lets the user choose again when the organization is refused', async () => {
    const user = userEvent.setup()
    mockGetConsent
      .mockResolvedValueOnce(buildDetails())
      .mockResolvedValueOnce(
        buildDetails({ organizations: [{ id: 'org-2', name: 'Globex' }] })
      )
    mockSubmitConsent
      .mockRejectedValueOnce(
        new ApiError({
          type: 'about:blank',
          title: 'Bad Request',
          status: 400,
          detail: 'HTTP 400 error',
          code: 'UNKNOWN_ERROR',
          request_id: '',
          timestamp: '2026-06-29T00:00:00Z',
        })
      )
      .mockResolvedValueOnce({ redirect_to: 'https://c/cb' })
    renderPage()

    await user.click(await screen.findByRole('button', { name: /approve/i }))
    expect(
      await screen.findByText(/no longer use this organization/i)
    ).toBeInTheDocument()
    expect(screen.getByText('Globex')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: /approve/i }))
    expect(mockSubmitConsent).toHaveBeenLastCalledWith(
      'login-abc',
      'csrf-token-123',
      'approve',
      'org-2'
    )
  })

  it('cannot be approved by a user without an organization', async () => {
    mockGetConsent.mockResolvedValueOnce(buildDetails({ organizations: [] }))
    renderPage()

    expect(
      await screen.findByText(/do not belong to an organization/i)
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /approve/i })).toBeDisabled()
    expect(screen.getByRole('button', { name: /deny/i })).toBeEnabled()
  })

  it('attaches the session then renders when not yet bound but signed in', async () => {
    mockGetConsent
      .mockResolvedValueOnce(buildDetails({ authenticated: false }))
      .mockResolvedValueOnce(buildDetails())
    mockAttach.mockResolvedValueOnce({ authenticated: true })

    renderPage()

    expect(
      await screen.findByRole('button', { name: /approve/i })
    ).toBeInTheDocument()
    expect(mockAttach).toHaveBeenCalledWith('login-abc', 'csrf-token-123')
    expect(mockGetConsent).toHaveBeenCalledTimes(2)
    expect(mockHardRedirect).not.toHaveBeenCalled()
  })

  it('redirects to /login with a return_to when signed out (attach 401)', async () => {
    mockGetConsent.mockResolvedValueOnce(buildDetails({ authenticated: false }))
    mockAttach.mockRejectedValueOnce(unauthorizedError())

    renderPage()

    await waitFor(() => {
      expect(mockHardRedirect).toHaveBeenCalledWith(
        '/login?return_to=%2Foauth%2Fconsent%3Flogin%3Dlogin-abc'
      )
    })
    // No approval screen and no error — we navigated away.
    expect(
      screen.queryByRole('button', { name: /approve/i })
    ).not.toBeInTheDocument()
  })

  it('shows the expired/invalid error state when the request fails to load', async () => {
    mockGetConsent.mockRejectedValueOnce(new Error('expired'))

    renderPage()

    expect(
      await screen.findByText(/expired or is no longer valid/i)
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /approve/i })
    ).not.toBeInTheDocument()
  })

  it('shows the load error when attach fails for a non-auth reason', async () => {
    mockGetConsent.mockResolvedValueOnce(buildDetails({ authenticated: false }))
    mockAttach.mockRejectedValueOnce(new Error('boom'))

    renderPage()

    expect(
      await screen.findByText(/expired or is no longer valid/i)
    ).toBeInTheDocument()
    expect(mockHardRedirect).not.toHaveBeenCalled()
  })

  it('shows the missing-login error when no login id is present', async () => {
    mockLogin = null

    renderPage()

    expect(
      await screen.findByText(/missing required information/i)
    ).toBeInTheDocument()
    expect(mockGetConsent).not.toHaveBeenCalled()
  })

  it('approves and navigates the browser to redirect_to', async () => {
    const user = userEvent.setup()
    mockGetConsent.mockResolvedValueOnce(buildDetails())
    mockSubmitConsent.mockResolvedValueOnce({
      redirect_to: 'https://claude.ai/cb?code=xyz',
    })

    renderPage()

    const approve = await screen.findByRole('button', { name: /approve/i })
    await user.click(approve)

    await waitFor(() => {
      expect(mockSubmitConsent).toHaveBeenCalledWith(
        'login-abc',
        'csrf-token-123',
        'approve',
        'org-1'
      )
    })
    expect(mockHardRedirect).toHaveBeenCalledWith(
      'https://claude.ai/cb?code=xyz'
    )
  })

  it('denies and navigates the browser to the access_denied redirect', async () => {
    const user = userEvent.setup()
    mockGetConsent.mockResolvedValueOnce(buildDetails())
    mockSubmitConsent.mockResolvedValueOnce({
      redirect_to: 'https://claude.ai/cb?error=access_denied',
    })

    renderPage()

    const deny = await screen.findByRole('button', { name: /deny/i })
    await user.click(deny)

    await waitFor(() => {
      expect(mockSubmitConsent).toHaveBeenCalledWith(
        'login-abc',
        'csrf-token-123',
        'deny',
        undefined
      )
    })
    expect(mockHardRedirect).toHaveBeenCalledWith(
      'https://claude.ai/cb?error=access_denied'
    )
  })

  it('shows an error when submitting the decision fails', async () => {
    const user = userEvent.setup()
    mockGetConsent.mockResolvedValueOnce(buildDetails())
    mockSubmitConsent.mockRejectedValueOnce(new Error('boom'))

    renderPage()

    const approve = await screen.findByRole('button', { name: /approve/i })
    await user.click(approve)

    expect(
      await screen.findByText(/could not complete the authorization/i)
    ).toBeInTheDocument()
    expect(mockHardRedirect).not.toHaveBeenCalled()
  })

  it('omits the scopes row when no scopes are requested', async () => {
    mockGetConsent.mockResolvedValueOnce(buildDetails({ scopes: [] }))

    renderPage()

    await screen.findByRole('button', { name: /approve/i })
    expect(screen.queryByText('Requested access')).not.toBeInTheDocument()
  })
})

// ---------------------------------------------------------------------------
// Company branding from site info (#1361)
// ---------------------------------------------------------------------------

function renderBranded(info: Partial<SiteInfo>) {
  return render(
    <SiteInfoContext.Provider
      value={deriveSiteInfo({ ...EMPTY_SITE_INFO, ...info })}
    >
      <MemoryRouter>
        <OAuthConsentPage />
      </MemoryRouter>
    </SiteInfoContext.Provider>
  )
}

describe('OAuthConsentPage — site info branding', () => {
  let consoleErrorSpy: MockInstance

  beforeEach(() => {
    vi.clearAllMocks()
    mockLogin = 'login-abc'
    consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  afterEach(() => {
    consoleErrorSpy.mockRestore()
  })

  it('shows no lockup and no credit, and names VibeXP, when nothing is configured', async () => {
    mockGetConsent.mockResolvedValueOnce(buildDetails())

    renderPage()

    await screen.findByRole('button', { name: /approve/i })
    expect(
      screen.getByText(/requesting access to your VibeXP account/i)
    ).toBeInTheDocument()
    expect(
      screen.getByText(/access your VibeXP account on\s+your behalf/i)
    ).toBeInTheDocument()
    expect(screen.queryByTestId('public-page-brand')).not.toBeInTheDocument()
    expect(screen.queryByText(/powered by/i)).not.toBeInTheDocument()
  })

  it('shows the company lockup, names the company and credits VibeXP when branded', async () => {
    mockGetConsent.mockResolvedValueOnce(buildDetails())

    renderBranded({
      company_name: 'Acme Inc.',
      logo_url: 'https://cdn.acme.test/logo.svg',
    })

    await screen.findByRole('button', { name: /approve/i })
    expect(
      screen.getByText(/requesting access to your Acme Inc\. account/i)
    ).toBeInTheDocument()
    expect(
      screen.getByText(/access your Acme Inc\. account on\s+your behalf/i)
    ).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'Acme Inc.' })).toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: /powered by vibexp/i })
    ).toHaveAttribute('href', 'https://vibexp.io')
    // The decision buttons are untouched by the branding.
    expect(screen.getByRole('button', { name: /deny/i })).toBeInTheDocument()
  })

  it('keeps the branding on the error state', async () => {
    mockGetConsent.mockRejectedValueOnce(new Error('expired'))

    renderBranded({ company_name: 'Acme Inc.' })

    expect(
      await screen.findByText(/expired or is no longer valid/i)
    ).toBeInTheDocument()
    expect(screen.getByTestId('public-page-brand')).toHaveTextContent(
      'Acme Inc.'
    )
  })
})
