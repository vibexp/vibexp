import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { Header } from '@/components/layout/Header'
import { ShellProvider } from '@/components/layout/ShellContext'
import { RequireMemberTeam } from '@/components/SharedTeamReadOnlyGuard'
import { mockViewportWidth } from '@/lib/testing/matchMedia'
import type { Team } from '@/services/teamService'

const mockTeamCtx = vi.hoisted(() => ({
  currentTeam: null as Team | null,
  isLoading: false,
}))

vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => ({
    currentTeam: mockTeamCtx.currentTeam,
    teams: mockTeamCtx.currentTeam ? [mockTeamCtx.currentTeam] : [],
    isLoading: mockTeamCtx.isLoading,
    setCurrentTeam: vi.fn(),
    refreshTeams: vi.fn(),
  }),
}))

vi.mock('@/components/layout/ProjectSwitcher', () => ({
  ProjectSwitcher: () => <div data-testid="project-switcher" />,
}))
vi.mock('@/components/layout/CommandPalette', () => ({
  CommandPalette: () => <button type="button">Search</button>,
}))
vi.mock('@/components/layout/NotificationBell', () => ({
  NotificationBell: () => <button type="button">Notifications</button>,
}))
vi.mock('@/components/layout/UserMenu', () => ({
  UserMenu: () => <button type="button">User menu</button>,
}))
vi.mock('@/components/layout/MobileSidebar', () => ({
  MobileSidebar: () => <div data-testid="mobile-sidebar" />,
}))

const SHARED_TEAM: Team = {
  id: 'team-shared',
  organization_id: 'org-1',
  owner_id: 'owner-1',
  name: 'Org Brain',
  slug: 'org-brain',
  description: '',
  is_personal: false,
  role: '',
  access: 'shared',
  permissions: [],
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
}

const MEMBER_TEAM: Team = {
  ...SHARED_TEAM,
  id: 'team-member',
  name: 'Engineering',
  slug: 'engineering',
  role: 'member',
  access: 'member',
  permissions: ['resource.create', 'resource.update.any'],
}

beforeEach(() => {
  mockTeamCtx.currentTeam = MEMBER_TEAM
  mockTeamCtx.isLoading = false
})

describe('RequireMemberTeam (#1714)', () => {
  it('renders children for a member team', () => {
    render(
      <MemoryRouter>
        <RequireMemberTeam section="AI Feeds">
          <div data-testid="feeds-page">Feeds</div>
        </RequireMemberTeam>
      </MemoryRouter>
    )

    expect(screen.getByTestId('feeds-page')).toBeInTheDocument()
    expect(
      screen.queryByTestId('shared-team-readonly-guard')
    ).not.toBeInTheDocument()
  })

  it('guards direct URL access to member-only pages in a shared team', () => {
    mockTeamCtx.currentTeam = SHARED_TEAM

    render(
      <MemoryRouter>
        <RequireMemberTeam section="AI Feeds">
          <div data-testid="feeds-page">Feeds</div>
        </RequireMemberTeam>
      </MemoryRouter>
    )

    expect(screen.queryByTestId('feeds-page')).not.toBeInTheDocument()
    expect(screen.getByTestId('shared-team-readonly-guard')).toHaveTextContent(
      'AI Feeds is not available in a shared team'
    )
    expect(screen.getByTestId('shared-team-readonly-guard')).toHaveTextContent(
      '"Org Brain"'
    )
  })

  it('renders nothing while the team is still loading', () => {
    mockTeamCtx.isLoading = true
    mockTeamCtx.currentTeam = null

    const { container } = render(
      <MemoryRouter>
        <RequireMemberTeam section="Agents">
          <div data-testid="agents-page">Agents</div>
        </RequireMemberTeam>
      </MemoryRouter>
    )

    expect(container).toBeEmptyDOMElement()
  })
})

describe('Header shared-team indicator (#1714)', () => {
  it('shows "Read-only · Shared team" on team-scoped paths for a shared team', () => {
    const viewport = mockViewportWidth(1280)
    mockTeamCtx.currentTeam = SHARED_TEAM

    render(
      <MemoryRouter initialEntries={['/prompts']}>
        <ShellProvider>
          <Header />
        </ShellProvider>
      </MemoryRouter>
    )

    expect(screen.getByTestId('shared-team-readonly-badge')).toHaveTextContent(
      'Read-only · Shared team'
    )
    viewport.restore()
  })

  it('hides the shared-team indicator on personal/organization pages and for member teams', () => {
    const viewport = mockViewportWidth(1280)
    mockTeamCtx.currentTeam = SHARED_TEAM

    const first = render(
      <MemoryRouter initialEntries={['/organization/teams']}>
        <ShellProvider>
          <Header />
        </ShellProvider>
      </MemoryRouter>
    )
    expect(
      screen.queryByTestId('shared-team-readonly-badge')
    ).not.toBeInTheDocument()
    first.unmount()

    mockTeamCtx.currentTeam = MEMBER_TEAM
    render(
      <MemoryRouter initialEntries={['/prompts']}>
        <ShellProvider>
          <Header />
        </ShellProvider>
      </MemoryRouter>
    )
    expect(
      screen.queryByTestId('shared-team-readonly-badge')
    ).not.toBeInTheDocument()
    viewport.restore()
  })

  it('hides the ambient shared-team indicator on /teams/:id/** routes where TeamScopeHeader owns it', () => {
    const viewport = mockViewportWidth(1280)
    mockTeamCtx.currentTeam = SHARED_TEAM

    render(
      <MemoryRouter initialEntries={['/teams/team-other']}>
        <ShellProvider>
          <Header />
        </ShellProvider>
      </MemoryRouter>
    )

    expect(
      screen.queryByTestId('shared-team-readonly-badge')
    ).not.toBeInTheDocument()
    viewport.restore()
  })
})
