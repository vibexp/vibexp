import { render, screen, waitFor } from '@testing-library/react'
import { userEvent } from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import type { MockInstance } from 'vitest'

import type { TeamInvitation } from '@/services/teamService'
import type { APIErrorResponse } from '@/types/errors'
import { ApiError } from '@/types/errors'

// ---------------------------------------------------------------------------
// Mocks (set up before importing the component under test)
// ---------------------------------------------------------------------------

const mockNavigate = vi.hoisted(() => vi.fn())
let mockTokenParam: string | undefined = 'token-abc'

vi.mock('react-router', async () => {
  const actual =
    await vi.importActual<typeof import('react-router')>('react-router')
  return {
    ...actual,
    useNavigate: () => mockNavigate,
    useParams: () => ({ token: mockTokenParam }),
  }
})

vi.mock('./invitation/SignedOutInvitation', () => ({
  SignedOutInvitation: ({ token }: { token: string }) => (
    <div data-testid="signed-out-invitation">{token}</div>
  ),
}))

const mockGetInvitationByToken = vi.hoisted(() => vi.fn())
const mockAcceptInvitation = vi.hoisted(() => vi.fn())
const mockRejectInvitation = vi.hoisted(() => vi.fn())

vi.mock('@/services/teamService', () => ({
  teamService: {
    getInvitationByToken: (...args: unknown[]) =>
      mockGetInvitationByToken(...args),
    acceptInvitation: (...args: unknown[]) => mockAcceptInvitation(...args),
    rejectInvitation: (...args: unknown[]) => mockRejectInvitation(...args),
  },
}))

let mockIsAuthenticated = true
let mockAuthLoading = false
const mockCheckPendingInvitation = vi.hoisted(() =>
  vi.fn((): string | null => null)
)

vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({
    isAuthenticated: mockIsAuthenticated,
    isLoading: mockAuthLoading,
    checkPendingInvitation: mockCheckPendingInvitation,
  }),
}))

const mockSessionStoreSet = vi.hoisted(() => vi.fn())
const mockSessionStoreRemove = vi.hoisted(() => vi.fn())
const mockSessionStoreGet = vi.hoisted(() => vi.fn((): string | null => null))

vi.mock('@/utils/storage', () => ({
  sessionStore: {
    set: (...args: unknown[]) => mockSessionStoreSet(...args),
    remove: (...args: unknown[]) => mockSessionStoreRemove(...args),
    get: () => mockSessionStoreGet(),
  },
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

import { AcceptInvitation } from './AcceptInvitation'

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

const buildInvitation = (
  overrides: Partial<TeamInvitation> = {}
): TeamInvitation => ({
  id: 'inv-1',
  token: 'token-abc',
  team_id: 'team-123',
  team_name: 'Engineering',
  invitee_email: 'invited@example.com',
  role: 'member',
  status: 'pending',
  created_at: '2024-01-01T00:00:00Z',
  expires_at: '2025-12-31T23:59:59Z',
  invited_by: {
    id: 'user-99',
    name: 'Jane Inviter',
    email: 'jane@example.com',
  },
  ...overrides,
})

const buildApiError = (
  status: number,
  overrides: Partial<APIErrorResponse> = {}
): ApiError =>
  new ApiError({
    type: 'https://api.vibexp.io/errors/test',
    title: 'Test Error',
    status,
    detail: 'detail',
    code: 'TEST',
    request_id: 'req-1',
    timestamp: '2024-01-01T00:00:00Z',
    ...overrides,
  })

function pageElement() {
  return (
    <MemoryRouter>
      <AcceptInvitation />
    </MemoryRouter>
  )
}

function renderPage() {
  return render(pageElement())
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe('AcceptInvitation', () => {
  let consoleErrorSpy: MockInstance

  beforeEach(() => {
    vi.clearAllMocks()
    mockIsAuthenticated = true
    mockAuthLoading = false
    mockTokenParam = 'token-abc'
    mockCheckPendingInvitation.mockReturnValue(null)
    mockSessionStoreGet.mockReturnValue(null)
    // Component logs a console.error on every catch — intentionally silence
    // it in tests so failure noise stays readable.
    consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  afterEach(() => {
    consoleErrorSpy.mockRestore()
  })

  it('renders invitation details and the Accept button on success', async () => {
    mockGetInvitationByToken.mockResolvedValueOnce({
      invitation: buildInvitation(),
    })

    renderPage()

    expect(
      await screen.findByRole('button', { name: /accept invitation/i })
    ).toBeInTheDocument()
    expect(screen.getByText('Engineering')).toBeInTheDocument()
    expect(screen.getByText('Jane Inviter')).toBeInTheDocument()
    expect(screen.getByText('invited@example.com')).toBeInTheDocument()
  })

  it.each([
    {
      teams: [],
      expected: ['None yet, you start in your private workspace'],
      note: "By accepting, you'll join the organization.",
    },
    {
      teams: [{ id: 'team-1', name: 'Platform' }],
      expected: ['Platform'],
      note: "By accepting, you'll join the organization and the teams listed above.",
    },
    {
      teams: [
        { id: 'team-1', name: 'Platform' },
        { id: 'team-2', name: 'Design' },
      ],
      expected: ['Platform', 'Design'],
      note: "By accepting, you'll join the organization and the teams listed above.",
    },
  ])(
    'renders an organization invitation with $teams.length assigned teams',
    async ({ teams, expected, note }) => {
      mockGetInvitationByToken.mockResolvedValueOnce({
        invitation: buildInvitation({
          team_name: teams[0]?.name ?? 'Acme',
          role: 'admin',
          organization_id: 'org-1',
          organization_name: 'Acme',
          teams,
        }),
      })

      renderPage()

      expect(
        await screen.findByText('Organization invitation')
      ).toBeInTheDocument()
      expect(screen.getByText('Organization')).toBeInTheDocument()
      expect(screen.getByText('Acme')).toBeInTheDocument()
      expect(screen.getByText('Admin in the organization')).toBeInTheDocument()
      const list = screen.getByTestId('invitation-teams')
      for (const name of expected) {
        expect(list).toHaveTextContent(name)
      }
      expect(screen.getByText(note)).toBeInTheDocument()
    }
  )

  it('renders a team invitation without organization details', async () => {
    mockGetInvitationByToken.mockResolvedValueOnce({
      invitation: buildInvitation(),
    })

    renderPage()

    expect(await screen.findByText('Team invitation')).toBeInTheDocument()
    expect(screen.getByText('Team')).toBeInTheDocument()
    expect(screen.queryByTestId('invitation-teams')).not.toBeInTheDocument()
    expect(screen.queryByText(/in the organization/)).not.toBeInTheDocument()
  })

  it('accepts a team invitation converted to an organization one (#1742) and welcomes to the organization', async () => {
    const user = userEvent.setup()
    // What #1742 makes of a pending team invitation: an organization
    // invitation assigning the team it was for, reached through the old link.
    mockGetInvitationByToken.mockResolvedValueOnce({
      invitation: buildInvitation({
        organization_id: 'org-1',
        organization_name: 'Acme',
        teams: [{ id: 'team-123', name: 'Engineering' }],
      }),
    })
    mockAcceptInvitation.mockResolvedValueOnce({
      team_id: 'team-123',
      team_name: 'Engineering',
      message: 'Successfully joined Acme',
      organization_id: 'org-1',
      organization_name: 'Acme',
      teams: [{ id: 'team-123', name: 'Engineering' }],
    })

    renderPage()

    expect(await screen.findByText('Acme')).toBeInTheDocument()
    expect(screen.getByTestId('invitation-teams')).toHaveTextContent(
      'Engineering'
    )
    await user.click(screen.getByRole('button', { name: /accept invitation/i }))

    await waitFor(() => {
      expect(mockNavigate).toHaveBeenCalledWith('/teams/team-123')
    })
    expect(mockSessionStoreSet).toHaveBeenCalledWith(
      'vx_invitation_just_accepted',
      { team_id: 'team-123', team_name: 'Engineering', welcome_name: 'Acme' }
    )
  })

  it('renders "expired" alert on 410', async () => {
    mockGetInvitationByToken.mockRejectedValueOnce(
      buildApiError(410, {
        title: 'Invitation Expired',
        code: 'RESOURCE_CONFLICT',
        detail: 'Invitation has expired',
      })
    )

    renderPage()

    expect(await screen.findByText(/invitation expired/i)).toBeInTheDocument()
    expect(screen.getByText('This invitation has expired.')).toBeInTheDocument()
  })

  it('renders "revoked" alert on 409 with metadata.status=revoked', async () => {
    mockGetInvitationByToken.mockRejectedValueOnce(
      buildApiError(409, {
        title: 'Resource Conflict',
        code: 'RESOURCE_CONFLICT',
        detail: 'Invitation has been revoked',
        metadata: { status: 'revoked' },
      })
    )

    renderPage()

    expect(await screen.findByText('Invitation revoked')).toBeInTheDocument()
    expect(
      screen.getByText('This invitation has been revoked.')
    ).toBeInTheDocument()
  })

  it('renders "already accepted" alert on 409 with metadata.status=accepted', async () => {
    mockGetInvitationByToken.mockRejectedValueOnce(
      buildApiError(409, {
        code: 'RESOURCE_CONFLICT',
        detail: 'Invitation has already been accepted',
        metadata: { status: 'accepted' },
      })
    )

    renderPage()

    expect(
      await screen.findByText('This invitation has already been accepted.')
    ).toBeInTheDocument()
    expect(
      screen.getByText('Invitation no longer available')
    ).toBeInTheDocument()
  })

  it('renders "already rejected" alert on 409 with metadata.status=rejected', async () => {
    mockGetInvitationByToken.mockRejectedValueOnce(
      buildApiError(409, {
        code: 'RESOURCE_CONFLICT',
        detail: 'Invitation has been rejected',
        metadata: { status: 'rejected' },
      })
    )

    renderPage()

    expect(
      await screen.findByText('This invitation has already been rejected.')
    ).toBeInTheDocument()
  })

  it('renders fallback "no longer valid" alert on 409 with unknown metadata.status', async () => {
    mockGetInvitationByToken.mockRejectedValueOnce(
      buildApiError(409, {
        code: 'RESOURCE_CONFLICT',
        detail: 'Invitation is no longer pending',
        // No metadata at all — exercises the disambiguation fallback.
      })
    )

    renderPage()

    expect(
      await screen.findByText('This invitation is no longer valid.')
    ).toBeInTheDocument()
    expect(
      screen.getByText('Invitation no longer available')
    ).toBeInTheDocument()
  })

  it('renders "not found" alert on 404', async () => {
    mockGetInvitationByToken.mockRejectedValueOnce(
      buildApiError(404, {
        code: 'RESOURCE_NOT_FOUND',
        detail: 'Invitation not found',
      })
    )

    renderPage()

    expect(await screen.findByText('Invitation not found')).toBeInTheDocument()
    expect(screen.getByText('Invitation not found.')).toBeInTheDocument()
  })

  it('renders generic retry alert on 500 / unknown failure', async () => {
    mockGetInvitationByToken.mockRejectedValueOnce(
      buildApiError(500, {
        code: 'INTERNAL_ERROR',
        detail: 'Failed to load invitation',
      })
    )

    renderPage()

    expect(
      await screen.findByText(
        "Couldn't load invitation. Please try again later."
      )
    ).toBeInTheDocument()
  })

  it('renders "session expired" alert on 401 (cookie evicted mid-mount)', async () => {
    // The unauthenticated-redirect path runs in useAuth before we ever issue
    // the GET; this case covers the rarer "auth was true, then expired" race.
    mockGetInvitationByToken.mockRejectedValueOnce(
      buildApiError(401, {
        code: 'UNAUTHORIZED',
        detail: 'Session expired',
      })
    )

    renderPage()

    expect(await screen.findByText('Sign in required')).toBeInTheDocument()
    expect(
      screen.getByText(
        'Your session has expired. Please sign in again to continue.'
      )
    ).toBeInTheDocument()
  })

  it('renders generic retry alert when a non-ApiError (e.g. network) is thrown', async () => {
    mockGetInvitationByToken.mockRejectedValueOnce(
      new Error('Network error: Unable to connect')
    )

    renderPage()

    expect(
      await screen.findByText(
        "Couldn't load invitation. Please try again later."
      )
    ).toBeInTheDocument()
  })

  it('shows the public invitation view, not a redirect, when signed out (#1440)', async () => {
    mockIsAuthenticated = false
    mockAuthLoading = false

    renderPage()

    expect(
      await screen.findByTestId('signed-out-invitation')
    ).toHaveTextContent('token-abc')
    expect(mockNavigate).not.toHaveBeenCalled()
    // The signed-out view stashes the token only when the person chooses to
    // sign in; the signed-in API is never called.
    expect(mockSessionStoreSet).not.toHaveBeenCalled()
    expect(mockGetInvitationByToken).not.toHaveBeenCalled()
  })

  it('keeps a stashed token while signed out, so a sign-in round trip can resume it (#1440)', async () => {
    mockIsAuthenticated = false
    mockAuthLoading = false
    mockTokenParam = undefined
    mockSessionStoreGet.mockReturnValue('stashed-token')

    const { rerender } = renderPage()
    expect(
      await screen.findByTestId('signed-out-invitation')
    ).toHaveTextContent('stashed-token')

    // Starting a provider sign-in flips the auth loading flag and runs the
    // page's effect again: the stash must survive it.
    mockAuthLoading = true
    rerender(pageElement())
    // Still mounted while the sign-in starts, so a failure to start can show.
    expect(screen.getByTestId('signed-out-invitation')).toBeInTheDocument()
    mockAuthLoading = false
    rerender(pageElement())
    await screen.findByTestId('signed-out-invitation')
    expect(mockCheckPendingInvitation).not.toHaveBeenCalled()
    expect(mockSessionStoreRemove).not.toHaveBeenCalled()
  })

  it('shows "Invalid invitation link" when signed out with no token anywhere', async () => {
    mockIsAuthenticated = false
    mockAuthLoading = false
    mockTokenParam = undefined
    mockSessionStoreGet.mockReturnValue(null)

    renderPage()

    expect(await screen.findByText('Invalid invitation')).toBeInTheDocument()
  })

  it('shows "Invalid invitation link" when no token is present in URL or session', async () => {
    mockTokenParam = undefined
    mockCheckPendingInvitation.mockReturnValue(null)

    renderPage()

    expect(await screen.findByText('Invalid invitation')).toBeInTheDocument()
    expect(screen.getByText('Invalid invitation link')).toBeInTheDocument()
  })

  it('stashes the just-accepted handoff and navigates to the team page after accept', async () => {
    const user = userEvent.setup()
    mockGetInvitationByToken.mockResolvedValueOnce({
      invitation: buildInvitation(),
    })
    mockAcceptInvitation.mockResolvedValueOnce({
      team_id: 'team-123',
      team_name: 'Engineering',
      message: 'Successfully joined team Engineering',
    })

    renderPage()

    const acceptButton = await screen.findByRole('button', {
      name: /accept invitation/i,
    })
    await user.click(acceptButton)

    await waitFor(() => {
      expect(mockAcceptInvitation).toHaveBeenCalledWith('token-abc')
    })
    expect(mockSessionStoreRemove).toHaveBeenCalledWith(
      'vx_pending_invitation_token'
    )
    expect(mockSessionStoreSet).toHaveBeenCalledWith(
      'vx_invitation_just_accepted',
      {
        team_id: 'team-123',
        team_name: 'Engineering',
        welcome_name: 'Engineering',
      }
    )
    expect(mockNavigate).toHaveBeenCalledWith('/teams/team-123')
  })

  it('shows the "couldn\'t accept" alert when accept fails with a non-ApiError', async () => {
    const user = userEvent.setup()
    mockGetInvitationByToken.mockResolvedValueOnce({
      invitation: buildInvitation(),
    })
    mockAcceptInvitation.mockRejectedValueOnce(new Error('boom'))

    renderPage()

    const acceptButton = await screen.findByRole('button', {
      name: /accept invitation/i,
    })
    await user.click(acceptButton)

    expect(
      await screen.findByText('Failed to accept invitation. Please try again.')
    ).toBeInTheDocument()
  })

  it('surfaces a wrong-account message when accept fails with email mismatch', async () => {
    const user = userEvent.setup()
    mockGetInvitationByToken.mockResolvedValueOnce({
      invitation: buildInvitation(),
    })
    mockAcceptInvitation.mockRejectedValueOnce(
      buildApiError(403, {
        code: 'INVITATION_EMAIL_MISMATCH',
        metadata: {
          invitee_email: 'invited@example.com',
          actor_email: 'someone@example.com',
        },
      })
    )

    renderPage()

    const acceptButton = await screen.findByRole('button', {
      name: /accept invitation/i,
    })
    await user.click(acceptButton)

    expect(await screen.findByText('Wrong account')).toBeInTheDocument()
    expect(screen.getByText(/invited@example\.com/)).toBeInTheDocument()
  })

  it('navigates home with rejected message after a successful reject', async () => {
    const user = userEvent.setup()
    mockGetInvitationByToken.mockResolvedValueOnce({
      invitation: buildInvitation(),
    })
    mockRejectInvitation.mockResolvedValueOnce(undefined)

    renderPage()

    const rejectButton = await screen.findByRole('button', {
      name: /^reject$/i,
    })
    await user.click(rejectButton)

    await waitFor(() => {
      expect(mockRejectInvitation).toHaveBeenCalledWith('token-abc')
    })
    expect(mockSessionStoreRemove).toHaveBeenCalled()
    expect(mockNavigate).toHaveBeenCalledWith('/', {
      state: { message: 'Invitation rejected' },
    })
  })

  it('shows the "couldn\'t reject" alert when reject fails', async () => {
    const user = userEvent.setup()
    mockGetInvitationByToken.mockResolvedValueOnce({
      invitation: buildInvitation(),
    })
    mockRejectInvitation.mockRejectedValueOnce(new Error('boom'))

    renderPage()

    const rejectButton = await screen.findByRole('button', {
      name: /^reject$/i,
    })
    await user.click(rejectButton)

    expect(
      await screen.findByText('Failed to reject invitation. Please try again.')
    ).toBeInTheDocument()
  })

  it('navigates home from the error state when "Go to dashboard" is clicked', async () => {
    const user = userEvent.setup()
    mockGetInvitationByToken.mockRejectedValueOnce(
      buildApiError(404, { code: 'RESOURCE_NOT_FOUND' })
    )

    renderPage()

    const goButton = await screen.findByRole('button', {
      name: /go to dashboard/i,
    })
    await user.click(goButton)

    expect(mockNavigate).toHaveBeenCalledWith('/')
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
        <AcceptInvitation />
      </MemoryRouter>
    </SiteInfoContext.Provider>
  )
}

describe('AcceptInvitation — site info branding', () => {
  let consoleErrorSpy: MockInstance

  beforeEach(() => {
    vi.clearAllMocks()
    mockIsAuthenticated = true
    mockAuthLoading = false
    mockTokenParam = 'token-abc'
    mockCheckPendingInvitation.mockReturnValue(null)
    consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  afterEach(() => {
    consoleErrorSpy.mockRestore()
  })

  it('shows no lockup and no credit, and names VibeXP, when nothing is configured', async () => {
    mockGetInvitationByToken.mockResolvedValueOnce({
      invitation: buildInvitation(),
    })

    renderPage()

    expect(
      await screen.findByText("You've been invited to join a team on VibeXP.")
    ).toBeInTheDocument()
    expect(screen.queryByTestId('public-page-brand')).not.toBeInTheDocument()
    expect(screen.queryByText(/powered by/i)).not.toBeInTheDocument()
  })

  it('shows the company lockup, names the company and credits VibeXP when branded', async () => {
    mockGetInvitationByToken.mockResolvedValueOnce({
      invitation: buildInvitation(),
    })

    renderBranded({
      company_name: 'Acme Inc.',
      logo_url: 'https://cdn.acme.test/logo.svg',
    })

    expect(
      await screen.findByText(
        "You've been invited to join a team on Acme Inc.."
      )
    ).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'Acme Inc.' })).toHaveAttribute(
      'src',
      'https://cdn.acme.test/logo.svg'
    )
    expect(
      screen.getByRole('link', { name: /powered by vibexp/i })
    ).toHaveAttribute('href', 'https://vibexp.io')
  })

  it('keeps the branding on the error state', async () => {
    mockGetInvitationByToken.mockRejectedValueOnce(
      buildApiError(410, { title: 'Invitation Expired' })
    )

    renderBranded({ company_name: 'Acme Inc.' })

    expect(await screen.findByText(/invitation expired/i)).toBeInTheDocument()
    expect(screen.getByTestId('public-page-brand')).toHaveTextContent(
      'Acme Inc.'
    )
    expect(
      screen.getByRole('link', { name: /powered by vibexp/i })
    ).toBeInTheDocument()
  })
})
