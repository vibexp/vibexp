import { render, screen } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router'

import type { Team } from '@/services/teamService'

// The three pages have their own suites; stub them so this file tests the
// routing table itself — which path renders what, and the in-shell 404.
vi.mock('@/pages/teams/TeamDetailsPage', () => ({
  TeamDetailsPage: () => <div data-testid="details" />,
}))
vi.mock('@/pages/teams/TeamAnalyticsPage', () => ({
  TeamAnalyticsPage: () => <div data-testid="analytics" />,
}))
// Content pages (#1817): stubbed so a test can prove a managed team never
// mounts them, and therefore never fires their requests.
vi.mock('@/pages/teams/projects/Projects', () => ({
  Projects: () => <div data-testid="projects" />,
}))
vi.mock('@/pages/teams/projects/ProjectDetails', () => ({
  ProjectDetails: () => <div data-testid="project-details" />,
}))
vi.mock('@/pages/teams/settings/TeamSettings', () => ({
  TeamSettings: ({ team }: { team: Team }) => (
    <div data-testid="settings">{team.name}</div>
  ),
}))
// The four configuration pages relocated in #540. Stubbed for the same reason:
// this file tests the routing table, not the pages.
vi.mock('@/pages/teams/settings/search/SearchSettings', () => ({
  SearchSettings: ({ team }: { team: Team }) => (
    <div data-testid="search">{team.name}</div>
  ),
}))
vi.mock('@/pages/teams/settings/model-providers/ModelProviders', () => ({
  ModelProviders: () => <div data-testid="model-providers" />,
}))
vi.mock(
  '@/pages/teams/settings/embedding-providers/EmbeddingProviders',
  () => ({
    EmbeddingProviders: () => <div data-testid="embedding-providers" />,
  })
)
vi.mock('@/pages/teams/settings/customization/Customization', () => ({
  Customization: () => <div data-testid="customization" />,
}))
vi.mock('@/pages/teams/settings/customization/Statuses', () => ({
  Statuses: ({ team }: { team: Team }) => (
    <div data-testid="statuses">{team.name}</div>
  ),
}))
// #506 — the email provider page, added to the same set.
vi.mock('@/pages/teams/settings/email-provider/EmailProvider', () => ({
  EmailProvider: ({ team }: { team: Team }) => (
    <div data-testid="email-provider">{team.name}</div>
  ),
}))
vi.mock('@/pages/teams/settings/integrations/github/GitHubIntegration', () => ({
  GitHubIntegration: () => <div data-testid="github-integration" />,
}))

import { TeamRoutes } from '../TeamRoutes'

const team: Team = {
  id: 'team-a',
  organization_id: 'org-1',
  owner_id: 'owner-1',
  name: 'Engineering',
  slug: 'engineering',
  description: '',
  is_personal: false,
  role: 'member',
  access: 'member',
  permissions: ['resource.create'],
  created_at: '2024-01-01T00:00:00Z',
  updated_at: '2024-01-01T00:00:00Z',
}

/** What the server returns to an organization admin not in the team (#1744). */
const managedTeam: Team = {
  ...team,
  role: 'manager',
  access: 'manager',
  permissions: ['team.update', 'team.delete', 'member.add'],
}

/** Mounted exactly as `routes.tsx` mounts it: a splat route. */
function renderAt(path: string, routeTeam: Team = team) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/teams/:id/*" element={<TeamRoutes team={routeTeam} />} />
      </Routes>
    </MemoryRouter>
  )
}

describe('TeamRoutes', () => {
  it('renders the details page at the team index', () => {
    renderAt('/teams/team-a')
    expect(screen.getByTestId('details')).toBeInTheDocument()
  })

  it('renders the analytics page at /analytics', () => {
    renderAt('/teams/team-a/analytics')
    expect(screen.getByTestId('analytics')).toBeInTheDocument()
  })

  it('renders the settings hub at /settings, passing the resolved team', () => {
    renderAt('/teams/team-a/settings')
    expect(screen.getByTestId('settings')).toHaveTextContent('Engineering')
  })

  // #540 replaced the `settings/*` splat with explicit children, so a nested
  // settings path now renders its own page rather than the hub. That is the
  // #539 tripwire firing by design, not a regression.
  it.each([
    ['/teams/team-a/settings/search', 'search'],
    ['/teams/team-a/settings/model-providers', 'model-providers'],
    ['/teams/team-a/settings/embedding-providers', 'embedding-providers'],
    ['/teams/team-a/settings/customization', 'customization'],
    ['/teams/team-a/settings/statuses', 'statuses'],
    ['/teams/team-a/settings/email-provider', 'email-provider'],
    // #541 - note the nested path, which a non-splat sibling route still matches.
    ['/teams/team-a/settings/integrations/github', 'github-integration'],
  ])('renders the relocated page at %s', (path, testId) => {
    renderAt(path)
    expect(screen.getByTestId(testId)).toBeInTheDocument()
    expect(screen.queryByTestId('settings')).not.toBeInTheDocument()
  })

  it('passes the resolved team to SearchSettings for permission gating', () => {
    // SearchSettings gates on the URL's team, so the route must hand it over
    // rather than leaving it to read the ambient context.
    renderAt('/teams/team-a/settings/search')
    expect(screen.getByTestId('search')).toHaveTextContent('Engineering')
  })

  it('passes the resolved team to EmailProvider for permission gating', () => {
    // Same reason as SearchSettings: #506 gates save/test/revert on
    // `team.update` read off the URL's team, never the ambient one (#584).
    renderAt('/teams/team-a/settings/email-provider')
    expect(screen.getByTestId('email-provider')).toHaveTextContent(
      'Engineering'
    )
  })

  it('still 404s an unknown path under settings', () => {
    renderAt('/teams/team-a/settings/nonsense')
    expect(
      screen.getByRole('heading', { level: 1, name: /page not found/i })
    ).toBeInTheDocument()
  })

  it('renders an in-shell not-found for an unknown path under the scope', () => {
    // The acceptance criterion: /teams/:id/nonsense must NOT fall through to
    // the app-level NotFound, which would drop the team chrome and tab bar.
    renderAt('/teams/team-a/nonsense')

    expect(
      screen.getByRole('heading', { level: 1, name: /page not found/i })
    ).toBeInTheDocument()
    expect(
      screen.getByText(/that team page does not exist/i)
    ).toBeInTheDocument()
    expect(screen.queryByTestId('details')).not.toBeInTheDocument()
  })

  describe('a team the user only manages (#1817)', () => {
    it.each([
      ['/teams/team-a/projects', 'projects'],
      ['/teams/team-a/projects/p1', 'project-details'],
      ['/teams/team-a/analytics', 'analytics'],
    ])('renders the no-content panel at %s, never the page', (path, testId) => {
      renderAt(path, managedTeam)

      expect(screen.getByTestId('team-content-unavailable')).toHaveTextContent(
        /you manage this team but are not a member of it/i
      )
      expect(screen.queryByTestId(testId)).not.toBeInTheDocument()
    })

    it('still renders the overview', () => {
      renderAt('/teams/team-a', managedTeam)
      expect(screen.getByTestId('details')).toBeInTheDocument()
    })

    it('still renders the settings hub', () => {
      renderAt('/teams/team-a/settings', managedTeam)
      expect(screen.getByTestId('settings')).toBeInTheDocument()
    })

    it('gates on access, never role', () => {
      // A `member` role with `manager` access gets the no-content panel ...
      renderAt('/teams/team-a/projects', {
        ...team,
        role: 'member',
        access: 'manager',
        permissions: [],
      })
      expect(screen.getByTestId('team-content-unavailable')).toBeInTheDocument()
    })

    it('... and a `manager` role with shared content access gets the page', () => {
      renderAt('/teams/team-a/projects', {
        ...managedTeam,
        access: 'manager_shared',
      })
      expect(screen.getByTestId('projects')).toBeInTheDocument()
    })
  })

  describe('a shared team (#1714)', () => {
    const sharedTeam: Team = {
      ...team,
      role: '',
      access: 'shared',
      permissions: [],
    }

    it('allows reading projects and team overview', () => {
      renderAt('/teams/team-a', sharedTeam)
      expect(screen.getByTestId('details')).toBeInTheDocument()
    })

    it('renders the projects list and detail pages', () => {
      renderAt('/teams/team-a/projects', sharedTeam)
      expect(screen.getByTestId('projects')).toBeInTheDocument()
    })

    it.each([
      ['/teams/team-a/analytics', /analytics is not available/i],
      ['/teams/team-a/settings', /team settings is not available/i],
      ['/teams/team-a/settings/search', /team settings is not available/i],
      ['/teams/team-a/projects/create', /project editing is not available/i],
      ['/teams/team-a/projects/p1/edit', /project editing is not available/i],
    ])('guards %s with a clear read-only notice', (path, heading) => {
      renderAt(path, sharedTeam)
      expect(
        screen.getByTestId('shared-team-readonly-guard')
      ).toHaveTextContent(heading)
    })
  })

  it('renders the projects page for a member', () => {
    renderAt('/teams/team-a/projects')
    expect(screen.getByTestId('projects')).toBeInTheDocument()
  })
})
