import { render, screen } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { Team } from '@/services/teamService'

const mockGetTeamDetails = vi.hoisted(() => vi.fn())
const mockGetTeamMembers = vi.hoisted(() => vi.fn())

vi.mock('@/services/teamService', () => ({
  teamService: {
    getTeamDetails: (...args: unknown[]) => mockGetTeamDetails(...args),
    getTeamMembers: (...args: unknown[]) => mockGetTeamMembers(...args),
    removeMember: vi.fn(),
    updateMemberRole: vi.fn(),
  },
}))
vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => ({
    currentTeam: null,
    teams: [],
    isLoading: false,
    setCurrentTeam: vi.fn(),
    refreshTeams: vi.fn(),
  }),
}))
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: 'user-1' } }),
}))

import { TeamDetailsPage } from '../TeamDetailsPage'

function makeTeam(overrides: Partial<Team> = {}): Team {
  return {
    id: 'team-1',
    organization_id: 'org-1',
    owner_id: 'user-1',
    name: 'Org Brain',
    slug: 'org-brain',
    description: 'Shared knowledge base',
    is_personal: false,
    role: 'member',
    access: 'member',
    permissions: ['resource.create', 'resource.update.any'],
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  }
}

function renderOverview() {
  return render(
    <MemoryRouter initialEntries={['/teams/team-1']}>
      <Routes>
        <Route path="/teams/:id" element={<TeamDetailsPage />} />
      </Routes>
    </MemoryRouter>
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  mockGetTeamMembers.mockResolvedValue([
    {
      user_id: 'user-1',
      email: 'alice@example.com',
      name: 'Alice',
      role: 'member',
      joined_at: '2026-01-01T00:00:00Z',
    },
  ])
})

describe('TeamDetailsPage sharing notice (#1714)', () => {
  it('shows the organization-wide sharing notice when mode is all', async () => {
    mockGetTeamDetails.mockResolvedValue(
      makeTeam({ sharing: { mode: 'all', target_count: 0 } })
    )
    renderOverview()

    const notice = await screen.findByTestId('team-sharing-notice')
    expect(notice).toHaveTextContent('Shared within your organization')
    expect(notice).toHaveTextContent(/all teams in your organization/i)
  })

  it('shows the selected team count notice when mode is selected', async () => {
    mockGetTeamDetails.mockResolvedValue(
      makeTeam({ sharing: { mode: 'selected', target_count: 3 } })
    )
    renderOverview()

    const notice = await screen.findByTestId('team-sharing-notice')
    expect(notice).toHaveTextContent(/3 selected teams in your organization/i)
  })

  it('hides the notice when sharing is off, omitted, or on a personal workspace', async () => {
    mockGetTeamDetails.mockResolvedValue(
      makeTeam({ sharing: { mode: 'off', target_count: 0 } })
    )
    const first = renderOverview()
    await screen.findByText('Total members')
    expect(screen.queryByTestId('team-sharing-notice')).not.toBeInTheDocument()
    first.unmount()

    mockGetTeamDetails.mockResolvedValue(
      makeTeam({ is_personal: true, sharing: { mode: 'all', target_count: 0 } })
    )
    renderOverview()
    await screen.findByText('Private workspace')
    expect(screen.queryByTestId('team-sharing-notice')).not.toBeInTheDocument()
  })
})
