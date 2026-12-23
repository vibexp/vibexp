import { render, screen, waitFor } from '@testing-library/react'
import { userEvent } from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import type { MockInstance } from 'vitest'

import type { TeamInvitation } from '@/services/teamService'

// ---------------------------------------------------------------------------
// Mocks
// ---------------------------------------------------------------------------

const mockNavigate = vi.hoisted(() => vi.fn())

vi.mock('react-router', async () => {
  const actual =
    await vi.importActual<typeof import('react-router')>('react-router')
  return {
    ...actual,
    useNavigate: () => mockNavigate,
  }
})

const mockGetPendingInvitations = vi.hoisted(() => vi.fn())

vi.mock('@/services/teamService', () => ({
  teamService: {
    getPendingInvitations: (...args: unknown[]) =>
      mockGetPendingInvitations(...args),
  },
}))

const mockAcceptAndEnterTeam = vi.hoisted(() => vi.fn())

vi.mock('@/hooks/useAcceptAndEnterTeam', () => ({
  useAcceptAndEnterTeam: () => mockAcceptAndEnterTeam,
}))

const sessionStoreState = new Map<string, string>()
const mockSessionStore = vi.hoisted(() => ({
  get: vi.fn((key: string) => sessionStoreState.get(key) ?? null),
  getJSON: vi.fn((key: string): unknown => {
    const raw = sessionStoreState.get(key)
    if (raw === undefined) return null
    try {
      return JSON.parse(raw) as unknown
    } catch {
      return null
    }
  }),
  set: vi.fn((key: string, value: unknown) => {
    sessionStoreState.set(
      key,
      typeof value === 'string' ? value : JSON.stringify(value)
    )
  }),
  remove: vi.fn((key: string) => {
    sessionStoreState.delete(key)
  }),
}))

vi.mock('@/utils/storage', () => ({
  sessionStore: mockSessionStore,
}))

// ---------------------------------------------------------------------------
// Imports after mocks
// ---------------------------------------------------------------------------

import { emitInvitationsChanged } from './invitationEvents'
import { PendingInvitationsBanner } from './PendingInvitationsBanner'

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

const buildInvitation = (
  overrides: Partial<TeamInvitation> = {}
): TeamInvitation => ({
  id: 'inv-1',
  token: 'token-1',
  team_id: 'team-1',
  team_name: 'Engineering',
  invitee_email: 'invited@example.com',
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

function renderBanner() {
  return render(
    <MemoryRouter>
      <PendingInvitationsBanner />
    </MemoryRouter>
  )
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe('PendingInvitationsBanner', () => {
  let consoleErrorSpy: MockInstance

  beforeEach(() => {
    vi.clearAllMocks()
    sessionStoreState.clear()
    consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  afterEach(() => {
    consoleErrorSpy.mockRestore()
  })

  it('renders nothing when the user has no pending invitations', async () => {
    mockGetPendingInvitations.mockResolvedValueOnce([])

    const { container } = renderBanner()

    await waitFor(() => {
      expect(mockGetPendingInvitations).toHaveBeenCalled()
    })
    expect(container.firstChild).toBeNull()
  })

  it('renders single invitation with inviter and team names', async () => {
    mockGetPendingInvitations.mockResolvedValueOnce([buildInvitation()])

    renderBanner()

    expect(await screen.findByText('Jane Inviter')).toBeInTheDocument()
    expect(screen.getByText('Engineering')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /accept/i })).toBeInTheDocument()
  })

  it('shows the organization, the role and every assigned team of an organization invitation', async () => {
    mockGetPendingInvitations.mockResolvedValueOnce([
      buildInvitation({
        team_name: 'Platform',
        role: 'admin',
        organization_id: 'org-1',
        organization_name: 'Acme',
        teams: [
          { id: 'team-1', name: 'Platform' },
          { id: 'team-2', name: 'Design' },
        ],
      }),
    ])

    renderBanner()

    expect(await screen.findByText('Acme')).toBeInTheDocument()
    expect(screen.getByTestId('invitation-banner-details')).toHaveTextContent(
      'Admin in the organization · Teams: Platform, Design'
    )
  })

  it('says an organization invitation with no teams assigns none', async () => {
    mockGetPendingInvitations.mockResolvedValueOnce([
      buildInvitation({
        team_name: 'Acme',
        role: 'member',
        organization_id: 'org-1',
        organization_name: 'Acme',
        teams: [],
      }),
    ])

    renderBanner()

    expect(await screen.findByText('Acme')).toBeInTheDocument()
    expect(screen.getByTestId('invitation-banner-details')).toHaveTextContent(
      'Member in the organization · No teams yet'
    )
  })

  it('shows no organization details on a team invitation', async () => {
    mockGetPendingInvitations.mockResolvedValueOnce([buildInvitation()])

    renderBanner()

    expect(await screen.findByText('Engineering')).toBeInTheDocument()
    expect(
      screen.queryByTestId('invitation-banner-details')
    ).not.toBeInTheDocument()
  })

  it('renders count and Review button when there are multiple invitations', async () => {
    mockGetPendingInvitations.mockResolvedValueOnce([
      buildInvitation({ id: 'inv-1' }),
      buildInvitation({ id: 'inv-2', team_name: 'Marketing' }),
    ])

    renderBanner()

    expect(
      await screen.findByText(/2 pending invitations/i)
    ).toBeInTheDocument()
    const review = screen.getByRole('button', { name: /^review$/i })
    expect(review).toBeInTheDocument()
  })

  it('navigates to /teams when "Review" is clicked', async () => {
    const user = userEvent.setup()
    mockGetPendingInvitations.mockResolvedValueOnce([
      buildInvitation({ id: 'inv-1' }),
      buildInvitation({ id: 'inv-2' }),
    ])

    renderBanner()

    const review = await screen.findByRole('button', { name: /^review$/i })
    await user.click(review)

    expect(mockNavigate).toHaveBeenCalledWith('/teams')
  })

  it('calls useAcceptAndEnterTeam with the invitation token on Accept', async () => {
    const user = userEvent.setup()
    mockGetPendingInvitations.mockResolvedValueOnce([buildInvitation()])
    mockAcceptAndEnterTeam.mockResolvedValueOnce({
      ok: true,
      team: null,
      teamId: 'team-1',
      teamName: 'Engineering',
    })

    renderBanner()

    const accept = await screen.findByRole('button', { name: /accept/i })
    await user.click(accept)

    await waitFor(() => {
      expect(mockAcceptAndEnterTeam).toHaveBeenCalledWith('token-1')
    })
  })

  it('hides the dismissed invitation and persists ID for the session', async () => {
    const user = userEvent.setup()
    mockGetPendingInvitations.mockResolvedValueOnce([
      buildInvitation({ id: 'inv-1' }),
    ])

    renderBanner()

    const dismiss = await screen.findByRole('button', {
      name: /dismiss invitation/i,
    })
    await user.click(dismiss)

    await waitFor(() => {
      expect(screen.queryByText('Engineering')).not.toBeInTheDocument()
    })
    expect(mockSessionStore.set).toHaveBeenCalled()
    const persisted = mockSessionStore.set.mock.calls.at(-1)?.[1]
    expect(persisted).toEqual(['inv-1'])
  })

  it('keeps an undismissed invitation visible when others are dismissed', async () => {
    sessionStoreState.set(
      'vx_invitation_banner_dismissed',
      JSON.stringify(['inv-1', 'inv-2'])
    )
    mockGetPendingInvitations.mockResolvedValueOnce([
      buildInvitation({ id: 'inv-1' }),
      buildInvitation({ id: 'inv-2' }),
      buildInvitation({ id: 'inv-3', team_name: 'New Team' }),
    ])

    renderBanner()

    expect(await screen.findByText('New Team')).toBeInTheDocument()
    expect(screen.queryByText('Engineering')).not.toBeInTheDocument()
  })

  it('refetches pending invitations on emitInvitationsChanged()', async () => {
    mockGetPendingInvitations.mockResolvedValueOnce([])

    renderBanner()
    await waitFor(() => {
      expect(mockGetPendingInvitations).toHaveBeenCalledTimes(1)
    })

    mockGetPendingInvitations.mockResolvedValueOnce([buildInvitation()])
    emitInvitationsChanged()

    await waitFor(() => {
      expect(mockGetPendingInvitations).toHaveBeenCalledTimes(2)
    })
    expect(await screen.findByText('Engineering')).toBeInTheDocument()
  })

  it('survives a fetch failure without crashing', async () => {
    mockGetPendingInvitations.mockRejectedValueOnce(new Error('boom'))

    const { container } = renderBanner()

    await waitFor(() => {
      expect(mockGetPendingInvitations).toHaveBeenCalled()
    })
    expect(container.firstChild).toBeNull()
  })

  it('"Dismiss all" persists every visible invitation id', async () => {
    const user = userEvent.setup()
    mockGetPendingInvitations.mockResolvedValueOnce([
      buildInvitation({ id: 'a' }),
      buildInvitation({ id: 'b' }),
    ])

    renderBanner()

    const dismissAll = await screen.findByRole('button', {
      name: /dismiss all invitations/i,
    })
    await user.click(dismissAll)

    await waitFor(() => {
      expect(screen.queryByText(/pending invitations/i)).not.toBeInTheDocument()
    })
    const lastSet = mockSessionStore.set.mock.calls.at(-1)?.[1]
    expect(lastSet).toEqual(expect.arrayContaining(['a', 'b']))
  })
})
