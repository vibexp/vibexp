import { act, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import type { MockInstance } from 'vitest'

import type { Team } from '@/services/teamService'

// ---------------------------------------------------------------------------
// Mocks (set up before importing the hook under test)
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

const mockAcceptInvitation = vi.hoisted(() => vi.fn())
const mockGetTeamDetails = vi.hoisted(() => vi.fn())

vi.mock('@/services/teamService', () => ({
  teamService: {
    acceptInvitation: (...args: unknown[]) => mockAcceptInvitation(...args),
    getTeamDetails: (...args: unknown[]) => mockGetTeamDetails(...args),
  },
}))

const mockToastSuccess = vi.hoisted(() => vi.fn())
const mockToastError = vi.hoisted(() => vi.fn())

vi.mock('@/lib/toast', () => ({
  toast: {
    success: (...args: unknown[]) => mockToastSuccess(...args),
    error: (...args: unknown[]) => mockToastError(...args),
  },
}))

const organization = vi.hoisted(() => ({
  switchOrganization: vi.fn(),
  refreshUser: vi.fn(),
}))
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ refreshUser: organization.refreshUser }),
}))
vi.mock('@/contexts/OrganizationContext', () => ({
  useOrganization: () => ({
    currentOrganization: { id: 'org-1' },
    switchOrganization: organization.switchOrganization,
  }),
}))

const mockRefreshTeams = vi.hoisted(() => vi.fn())
const mockSetCurrentTeam = vi.hoisted(() => vi.fn())

vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => ({
    refreshTeams: mockRefreshTeams,
    setCurrentTeam: mockSetCurrentTeam,
    currentTeam: null,
    teams: [],
    isLoading: false,
  }),
}))

const mockSessionStoreRemove = vi.hoisted(() => vi.fn())
const mockSessionStoreSet = vi.hoisted(() => vi.fn())

vi.mock('@/utils/storage', () => ({
  sessionStore: {
    set: (...args: unknown[]) => mockSessionStoreSet(...args),
    remove: (...args: unknown[]) => mockSessionStoreRemove(...args),
  },
}))

// ---------------------------------------------------------------------------
// Imports after mocks
// ---------------------------------------------------------------------------

import { useAcceptAndEnterTeam } from '../useAcceptAndEnterTeam'

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

const buildTeam = (overrides: Partial<Team> = {}): Team => ({
  id: 'team-123',
  organization_id: 'org-1',
  owner_id: 'owner-1',
  name: 'Engineering',
  slug: 'engineering',
  description: '',
  role: 'member',
  access: 'member',
  // Required since #224; not exercised here.
  permissions: [],
  member_count: 3,
  is_personal: false,
  created_at: '2024-01-01T00:00:00Z',
  updated_at: '2024-01-01T00:00:00Z',
  ...overrides,
})

const wrapper = ({ children }: { children: ReactNode }) => (
  <MemoryRouter>{children}</MemoryRouter>
)

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

describe('useAcceptAndEnterTeam', () => {
  let consoleErrorSpy: MockInstance

  beforeEach(() => {
    vi.clearAllMocks()
    mockGetTeamDetails.mockReset()
    consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  afterEach(() => {
    consoleErrorSpy.mockRestore()
  })

  it('accepts the invitation, switches team, navigates, and toasts', async () => {
    const joinedTeam = buildTeam()
    mockAcceptInvitation.mockResolvedValueOnce({
      team_id: 'team-123',
      team_name: 'Engineering',
      message: 'ok',
    })
    mockRefreshTeams.mockResolvedValueOnce([joinedTeam])

    const { result } = renderHook(() => useAcceptAndEnterTeam(), { wrapper })

    let outcome: Awaited<ReturnType<typeof result.current>> | undefined
    await act(async () => {
      outcome = await result.current('token-abc')
    })

    expect(mockAcceptInvitation).toHaveBeenCalledWith('token-abc')
    expect(mockRefreshTeams).toHaveBeenCalled()
    expect(mockSetCurrentTeam).toHaveBeenCalledWith(joinedTeam)
    expect(mockNavigate).toHaveBeenCalledWith('/teams/team-123')
    expect(mockToastSuccess).toHaveBeenCalledWith('Welcome to Engineering!')
    expect(mockSessionStoreRemove).toHaveBeenCalled()

    expect(outcome).toEqual({
      ok: true,
      team: joinedTeam,
      teamId: 'team-123',
      teamName: 'Engineering',
    })
  })

  it('welcomes to the organization after accepting an organization invitation', async () => {
    const joinedTeam = buildTeam()
    mockAcceptInvitation.mockResolvedValueOnce({
      team_id: 'team-123',
      team_name: 'Engineering',
      message: 'Successfully joined Acme',
      organization_id: 'org-1',
      organization_name: 'Acme',
      teams: [{ id: 'team-123', name: 'Engineering' }],
    })
    mockRefreshTeams.mockResolvedValueOnce([joinedTeam])

    const { result } = renderHook(() => useAcceptAndEnterTeam(), { wrapper })
    await act(async () => {
      await result.current('token-abc')
    })

    expect(mockNavigate).toHaveBeenCalledWith('/teams/team-123')
    expect(mockToastSuccess).toHaveBeenCalledWith('Welcome to Acme!')
  })

  // Also when only the joined team tells the organization: the answer to a team
  // invitation does not name it.
  it.each([{ organization_id: 'org-2' }, {}])(
    'switches to the organization of the invitation %j and leaves the welcome to it',
    async answer => {
      mockAcceptInvitation.mockResolvedValueOnce({
        team_id: 'team-123',
        team_name: 'Engineering',
        message: 'ok',
        ...answer,
      })
      mockGetTeamDetails.mockResolvedValueOnce(
        buildTeam({ organization_id: 'org-2' })
      )

      const { result } = renderHook(() => useAcceptAndEnterTeam(), { wrapper })
      await act(async () => {
        await result.current('token-abc')
      })

      expect(organization.refreshUser).toHaveBeenCalledBefore(
        organization.switchOrganization
      )
      expect(organization.switchOrganization).toHaveBeenCalledExactlyOnceWith(
        'org-2',
        '/teams/team-123'
      )
      expect(mockSessionStoreSet).toHaveBeenCalledWith(
        'vx_invitation_just_accepted',
        {
          team_id: 'team-123',
          team_name: 'Engineering',
          welcome_name: 'Engineering',
        }
      )
      expect(mockRefreshTeams).not.toHaveBeenCalled()
      expect(mockNavigate).not.toHaveBeenCalled()
      expect(mockToastSuccess).not.toHaveBeenCalled()
    }
  )

  it('falls back to getTeamDetails when refreshed list is missing the team', async () => {
    const joinedTeam = buildTeam({ id: 'team-999', name: 'Late Team' })
    mockAcceptInvitation.mockResolvedValueOnce({
      team_id: 'team-999',
      team_name: 'Late Team',
      message: 'ok',
      organization_id: 'org-1',
    })
    mockRefreshTeams.mockResolvedValueOnce([buildTeam({ id: 'other' })])
    mockGetTeamDetails.mockResolvedValueOnce(joinedTeam)

    const { result } = renderHook(() => useAcceptAndEnterTeam(), { wrapper })

    await act(async () => {
      await result.current('token-xyz')
    })

    expect(mockGetTeamDetails).toHaveBeenCalledWith('team-999')
    expect(mockSetCurrentTeam).toHaveBeenCalledWith(joinedTeam)
    expect(mockNavigate).toHaveBeenCalledWith('/teams/team-999')
  })

  it('still navigates and toasts when the team lookup fails', async () => {
    mockAcceptInvitation.mockResolvedValueOnce({
      team_id: 'team-555',
      team_name: 'Lost Team',
      message: 'ok',
    })
    mockRefreshTeams.mockResolvedValueOnce([])
    mockGetTeamDetails.mockRejectedValue(new Error('404'))

    const { result } = renderHook(() => useAcceptAndEnterTeam(), { wrapper })

    let outcome: Awaited<ReturnType<typeof result.current>> | undefined
    await act(async () => {
      outcome = await result.current('token-555')
    })

    expect(mockSetCurrentTeam).not.toHaveBeenCalled()
    expect(mockNavigate).toHaveBeenCalledWith('/teams/team-555')
    expect(mockToastSuccess).toHaveBeenCalledWith('Welcome to Lost Team!')
    expect(outcome).toEqual({
      ok: true,
      team: null,
      teamId: 'team-555',
      teamName: 'Lost Team',
    })
  })

  it('returns ok:false and shows an error toast when accept fails', async () => {
    const failure = new Error('boom')
    mockAcceptInvitation.mockRejectedValueOnce(failure)

    const { result } = renderHook(() => useAcceptAndEnterTeam(), { wrapper })

    let outcome: Awaited<ReturnType<typeof result.current>> | undefined
    await act(async () => {
      outcome = await result.current('token-fail')
    })

    expect(mockToastError).toHaveBeenCalled()
    expect(mockNavigate).not.toHaveBeenCalled()
    expect(mockSetCurrentTeam).not.toHaveBeenCalled()
    expect(outcome).toEqual({ ok: false, error: failure })
  })
})
