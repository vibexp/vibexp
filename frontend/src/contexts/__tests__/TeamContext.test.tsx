import { act, render, screen, waitFor } from '@testing-library/react'
import { renderHook } from '@testing-library/react'
import type { Mocked } from 'vitest'

import type { Team } from '../../services/teamService'
import { TeamProvider, useTeam } from '../TeamContext'

// Mock the teamService
vi.mock('../../services/teamService', () => ({
  teamService: {
    getTeams: vi.fn(),
  },
}))

// Mock the centralized storage utilities
vi.mock('../../utils/storage', () => ({
  storage: {
    get: vi.fn(),
    set: vi.fn(),
    remove: vi.fn(),
    clear: vi.fn(),
  },
  sessionStore: {
    get: vi.fn(),
    set: vi.fn(),
    remove: vi.fn(),
    clear: vi.fn(),
  },
}))

const organization = vi.hoisted(() => ({
  current: null as { id: string; default_team_id: string | null } | null,
}))
vi.mock('@/hooks/useOrganizationPermissions', () => ({
  useCurrentOrganization: () => organization.current,
}))

// Import the mocked modules after the mock
import { teamService } from '../../services/teamService'
import { storage } from '../../utils/storage'

// Type the mocked modules properly
const mockTeamService = teamService as Mocked<typeof teamService>
const mockStorage = storage as Mocked<typeof storage>

describe('TeamContext', () => {
  const mockTeams: Team[] = [
    {
      id: 'team-1',
      organization_id: 'org-1',
      owner_id: 'owner-1',
      name: 'Team Alpha',
      slug: 'team-alpha',
      description: 'First team',
      role: 'owner',
      access: 'member',
      // Required since #224; not exercised here.
      permissions: [],
      member_count: 5,
      is_personal: false,
      created_at: '2023-01-01T00:00:00Z',
      updated_at: '2023-01-01T00:00:00Z',
    },
    {
      id: 'team-2',
      organization_id: 'org-1',
      owner_id: 'owner-1',
      name: 'Team Beta',
      slug: 'team-beta',
      description: 'Second team',
      role: 'member',
      access: 'member',
      // Required since #224; not exercised here.
      permissions: [],
      member_count: 3,
      is_personal: false,
      created_at: '2023-01-01T00:00:00Z',
      updated_at: '2023-01-01T00:00:00Z',
    },
  ]

  beforeEach(() => {
    organization.current = null
    vi.clearAllMocks()
    // Clear mocks
    mockStorage.clear.mockImplementation(() => {})
    mockStorage.get.mockReturnValue(null)
    mockStorage.set.mockImplementation(() => {})
  })

  describe('in an organization', () => {
    const start = async (stored: string | null, defaultTeam: string | null) => {
      organization.current = { id: 'org-1', default_team_id: defaultTeam }
      mockStorage.get.mockReturnValue(stored)
      mockTeamService.getTeams.mockResolvedValue(mockTeams)
      const view = renderHook(() => useTeam(), { wrapper: TeamProvider })
      await waitFor(() => {
        expect(view.result.current.isLoading).toBe(false)
      })
      return view
    }

    it.each([
      ['team-1', 'team-2', 'team-1'],
      [null, 'team-2', 'team-2'],
      ['of-another-organization', 'team-2', 'team-2'],
      [null, null, 'team-1'],
      [null, 'gone', 'team-1'],
    ])('stored %s, default %s: opens %s', async (stored, fallback, open) => {
      const { result } = await start(stored, fallback)
      expect(result.current.currentTeam?.id).toBe(open)
      expect(mockTeamService.getTeams).toHaveBeenCalledExactlyOnceWith('org-1')
    })

    it('does not open a team of another organization', async () => {
      const error = vi.spyOn(console, 'error').mockImplementation(() => {})
      const { result } = await start('team-1', null)
      act(() => {
        result.current.setCurrentTeam({
          ...mockTeams[1],
          organization_id: 'org-2',
        })
      })
      expect(result.current.currentTeam?.id).toBe('team-1')
      expect(mockStorage.set).not.toHaveBeenCalled()
      error.mockRestore()
    })

    it('stores nothing when the list arrives after the organization was left', async () => {
      let answer: (teams: Team[]) => void = () => {}
      mockTeamService.getTeams.mockReturnValue(
        new Promise(resolve => {
          answer = resolve
        })
      )
      const { unmount } = renderHook(() => useTeam(), { wrapper: TeamProvider })
      unmount()
      await act(async () => {
        answer(mockTeams)
        await Promise.resolve()
      })
      expect(mockStorage.set).not.toHaveBeenCalled()
    })
  })

  describe('Context Provider', () => {
    it('should fetch teams on mount and set first team as current', async () => {
      mockTeamService.getTeams.mockResolvedValue(mockTeams)

      const TestComponent = () => {
        const { currentTeam, teams, isLoading } = useTeam()
        return (
          <div>
            <div data-testid="current-team">
              {currentTeam ? currentTeam.name : 'null'}
            </div>
            <div data-testid="teams-count">{teams.length}</div>
            <div data-testid="loading">{String(isLoading)}</div>
          </div>
        )
      }

      render(
        <TeamProvider>
          <TestComponent />
        </TeamProvider>
      )

      // Wait for loading to complete
      await waitFor(() => {
        expect(screen.getByTestId('loading')).toHaveTextContent('false')
      })

      expect(screen.getByTestId('current-team')).toHaveTextContent('Team Alpha')
      expect(screen.getByTestId('teams-count')).toHaveTextContent('2')
      expect(mockTeamService.getTeams).toHaveBeenCalledTimes(1)
    })

    it('should load team from storage if available', async () => {
      mockTeamService.getTeams.mockResolvedValue(mockTeams)
      // Simulate stored team ID
      mockStorage.get.mockReturnValueOnce('team-2')

      const TestComponent = () => {
        const { currentTeam, isLoading } = useTeam()
        return (
          <div>
            <div data-testid="current-team">
              {currentTeam ? currentTeam.name : 'null'}
            </div>
            <div data-testid="loading">{String(isLoading)}</div>
          </div>
        )
      }

      render(
        <TeamProvider>
          <TestComponent />
        </TeamProvider>
      )

      // Wait for loading to complete
      await waitFor(() => {
        expect(screen.getByTestId('loading')).toHaveTextContent('false')
      })

      expect(screen.getByTestId('current-team')).toHaveTextContent('Team Beta')
    })

    it('should handle setCurrentTeam and update localStorage', async () => {
      mockTeamService.getTeams.mockResolvedValue(mockTeams)

      const TestComponent = () => {
        const { currentTeam, teams, setCurrentTeam, isLoading } = useTeam()
        return (
          <div>
            <div data-testid="current-team">
              {currentTeam ? currentTeam.name : 'null'}
            </div>
            <div data-testid="loading">{String(isLoading)}</div>
            <button
              onClick={() => {
                setCurrentTeam(teams[1])
              }}
              data-testid="switch-team"
            >
              Switch Team
            </button>
          </div>
        )
      }

      render(
        <TeamProvider>
          <TestComponent />
        </TeamProvider>
      )

      // Wait for loading to complete
      await waitFor(() => {
        expect(screen.getByTestId('loading')).toHaveTextContent('false')
      })

      expect(screen.getByTestId('current-team')).toHaveTextContent('Team Alpha')

      // Switch team
      const switchBtn = screen.getByTestId('switch-team')
      act(() => {
        switchBtn.click()
      })

      expect(screen.getByTestId('current-team')).toHaveTextContent('Team Beta')
      expect(mockStorage.set).toHaveBeenCalledWith(
        expect.any(String), // STORAGE_KEYS.CURRENT_TEAM_ID
        'team-2'
      )
    })

    it('should throw error when useTeam is used outside TeamProvider', () => {
      const consoleErrorSpy = vi
        .spyOn(console, 'error')
        .mockImplementation(() => {})

      expect(() => {
        renderHook(() => useTeam())
      }).toThrow('useTeam must be used within TeamProvider')

      consoleErrorSpy.mockRestore()
    })

    it('should handle empty teams list', async () => {
      mockTeamService.getTeams.mockResolvedValue([])

      const TestComponent = () => {
        const { currentTeam, teams, isLoading } = useTeam()
        return (
          <div>
            <div data-testid="current-team">
              {currentTeam ? currentTeam.name : 'null'}
            </div>
            <div data-testid="teams-count">{teams.length}</div>
            <div data-testid="loading">{String(isLoading)}</div>
          </div>
        )
      }

      render(
        <TeamProvider>
          <TestComponent />
        </TeamProvider>
      )

      // Wait for loading to complete
      await waitFor(() => {
        expect(screen.getByTestId('loading')).toHaveTextContent('false')
      })

      expect(screen.getByTestId('current-team')).toHaveTextContent('null')
      expect(screen.getByTestId('teams-count')).toHaveTextContent('0')
    })

    it('should handle team fetch error', async () => {
      mockTeamService.getTeams.mockRejectedValue(
        new Error('Failed to fetch teams')
      )

      const consoleErrorSpy = vi
        .spyOn(console, 'error')
        .mockImplementation(() => {})

      const TestComponent = () => {
        const { currentTeam, isLoading } = useTeam()
        return (
          <div>
            <div data-testid="current-team">
              {currentTeam ? currentTeam.name : 'null'}
            </div>
            <div data-testid="loading">{String(isLoading)}</div>
          </div>
        )
      }

      render(
        <TeamProvider>
          <TestComponent />
        </TeamProvider>
      )

      // Wait for loading to complete
      await waitFor(() => {
        expect(screen.getByTestId('loading')).toHaveTextContent('false')
      })

      expect(screen.getByTestId('current-team')).toHaveTextContent('null')
      expect(consoleErrorSpy).toHaveBeenCalled()

      consoleErrorSpy.mockRestore()
    })

    it('prefers stored team, then default_team_id, then a member team before falling back to a shared team (#1714)', async () => {
      const sharedTeam: Team = {
        ...mockTeams[0],
        id: 'team-shared',
        name: 'Shared Org Brain',
        slug: 'shared-org-brain',
        role: '',
        access: 'shared',
        permissions: [],
      }
      const memberTeam: Team = {
        ...mockTeams[1],
        id: 'team-member',
        name: 'Member Team',
        slug: 'member-team',
        access: 'member',
      }
      // Put the shared team FIRST in the list to prove preference isn't just index 0.
      mockTeamService.getTeams.mockResolvedValue([sharedTeam, memberTeam])

      const Probe = () => {
        const { currentTeam, isLoading } = useTeam()
        return (
          <div>
            <div data-testid="loading">{String(isLoading)}</div>
            <div data-testid="picked">{currentTeam?.id ?? 'none'}</div>
          </div>
        )
      }

      const first = render(
        <TeamProvider>
          <Probe />
        </TeamProvider>
      )
      await waitFor(() => {
        expect(screen.getByTestId('loading')).toHaveTextContent('false')
      })
      expect(screen.getByTestId('picked')).toHaveTextContent('team-member')
      first.unmount()

      // When only shared teams exist, fall back to the shared team.
      mockTeamService.getTeams.mockResolvedValue([sharedTeam])
      mockStorage.get.mockReturnValue(null)
      render(
        <TeamProvider>
          <Probe />
        </TeamProvider>
      )
      await waitFor(() => {
        expect(screen.getByTestId('loading')).toHaveTextContent('false')
      })
      expect(screen.getByTestId('picked')).toHaveTextContent('team-shared')
    })
  })
})
