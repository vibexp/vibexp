import { act, renderHook, waitFor } from '@testing-library/react'

import type { Team } from '@/services/teamService'

const mockUseTeam = vi.hoisted(() => vi.fn())
vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => mockUseTeam(),
}))

import { isPlainLeftClick, useOpenSharedTeam } from '../useOpenSharedTeam'

const memberTeam = {
  id: 'team-1',
  name: 'Engineering',
  access: 'member',
} as Team

const sharedTeam = {
  id: 'team-shared',
  name: 'Company Handbook',
  access: 'shared',
} as Team

describe('isPlainLeftClick', () => {
  const baseEvent = {
    defaultPrevented: false,
    button: 0,
    metaKey: false,
    ctrlKey: false,
    shiftKey: false,
    altKey: false,
  }

  it('returns true for an unmodified left click', () => {
    expect(isPlainLeftClick(baseEvent)).toBe(true)
  })

  it.each([
    ['defaultPrevented', { defaultPrevented: true }],
    ['middle button', { button: 1 }],
    ['right button', { button: 2 }],
    ['metaKey', { metaKey: true }],
    ['ctrlKey', { ctrlKey: true }],
    ['shiftKey', { shiftKey: true }],
    ['altKey', { altKey: true }],
  ])('returns false when %s is set', (_, override) => {
    expect(isPlainLeftClick({ ...baseEvent, ...override })).toBe(false)
  })
})

describe('useOpenSharedTeam', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('switches synchronously when the shared team is already loaded', () => {
    const setCurrentTeam = vi.fn()
    const refreshTeams = vi.fn()
    mockUseTeam.mockReturnValue({
      currentTeam: memberTeam,
      teams: [memberTeam, sharedTeam],
      setCurrentTeam,
      refreshTeams,
    })

    const { result } = renderHook(() => useOpenSharedTeam())
    act(() => {
      result.current('team-shared')
    })

    expect(setCurrentTeam).toHaveBeenCalledTimes(1)
    expect(setCurrentTeam).toHaveBeenCalledWith(sharedTeam)
    expect(refreshTeams).not.toHaveBeenCalled()
  })

  it('does nothing when targeting the already-active team or an empty id', () => {
    const setCurrentTeam = vi.fn()
    const refreshTeams = vi.fn()
    mockUseTeam.mockReturnValue({
      currentTeam: memberTeam,
      teams: [memberTeam, sharedTeam],
      setCurrentTeam,
      refreshTeams,
    })

    const { result } = renderHook(() => useOpenSharedTeam())
    act(() => {
      result.current('team-1')
      result.current('')
    })

    expect(setCurrentTeam).not.toHaveBeenCalled()
    expect(refreshTeams).not.toHaveBeenCalled()
  })

  it('falls back to refreshTeams when the shared team is not yet in teams', async () => {
    const setCurrentTeam = vi.fn()
    const refreshTeams = vi.fn().mockResolvedValue([memberTeam, sharedTeam])
    mockUseTeam.mockReturnValue({
      currentTeam: memberTeam,
      teams: [memberTeam],
      setCurrentTeam,
      refreshTeams,
    })

    const { result } = renderHook(() => useOpenSharedTeam())
    act(() => {
      result.current('team-shared')
    })

    await waitFor(() => {
      expect(setCurrentTeam).toHaveBeenCalledWith(sharedTeam)
    })
    expect(refreshTeams).toHaveBeenCalledTimes(1)
  })

  it('handles refreshTeams errors without throwing', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined)
    const setCurrentTeam = vi.fn()
    const refreshTeams = vi.fn().mockRejectedValue(new Error('network'))
    mockUseTeam.mockReturnValue({
      currentTeam: memberTeam,
      teams: [memberTeam],
      setCurrentTeam,
      refreshTeams,
    })

    const { result } = renderHook(() => useOpenSharedTeam())
    act(() => {
      result.current('team-shared')
    })

    await waitFor(() => {
      expect(warn).toHaveBeenCalled()
    })
    expect(setCurrentTeam).not.toHaveBeenCalled()
    warn.mockRestore()
  })
})
