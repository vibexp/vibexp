/** One team of the organization (#1777, formerly the admin's #316, #1142). */
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createMemoryRouter, RouterProvider } from 'react-router'

import type { Team } from '@/services/teamService'
import { ApiError } from '@/types/errors'

const service = vi.hoisted(() => ({
  getTeamDetails: vi.fn(),
}))
const listMembers = vi.hoisted(() => vi.fn())
vi.mock('../organizationTeamConfigService', () => ({
  organizationTeamConfigService: { listMembers },
}))
vi.mock('@/services/teamService', () => ({ teamService: service }))

// The self-fetching configuration tabs are covered by their own suites; here
// they are stubbed so the shell's tab routing is observable without requests.
const stubTab = vi.hoisted(
  () => (testId: string) =>
    function StubTab({ teamId }: { teamId: string }) {
      return (
        <div data-testid={testId}>
          {testId} {teamId}
        </div>
      )
    }
)
vi.mock('@/pages/organization/teams/TeamSharingTab', () => ({
  TeamSharingTab: stubTab('sharing-tab'),
}))
vi.mock('@/pages/organization/teams/TeamSearchConfigTab', () => ({
  TeamSearchConfigTab: stubTab('search-tab'),
}))
vi.mock('@/pages/organization/teams/TeamAISummaryConfigTab', () => ({
  TeamAISummaryConfigTab: stubTab('ai-summary-tab'),
}))
vi.mock('@/pages/organization/teams/TeamFreshnessConfigTab', () => ({
  TeamFreshnessConfigTab: stubTab('freshness-tab'),
}))
vi.mock('@/pages/organization/teams/TeamModelProvidersTab', () => ({
  TeamModelProvidersTab: stubTab('model-providers-tab'),
}))
vi.mock('@/pages/organization/teams/TeamEmbeddingProvidersTab', () => ({
  TeamEmbeddingProvidersTab: stubTab('embedding-providers-tab'),
}))
vi.mock('@/pages/organization/teams/TeamEmailConfigTab', () => ({
  TeamEmailConfigTab: stubTab('email-tab'),
}))
vi.mock('@/pages/organization/teams/TeamGitHubConfigTab', () => ({
  TeamGitHubConfigTab: stubTab('github-tab'),
}))
vi.mock('@/pages/organization/teams/TeamArtifactTypesTab', () => ({
  TeamArtifactTypesTab: stubTab('artifact-types-tab'),
}))
vi.mock('@/pages/organization/teams/TeamSettingsAuditTab', () => ({
  TeamSettingsAuditTab: stubTab('settings-audit-tab'),
}))

import { organization } from '../../__tests__/fixtures'
import { OrganizationTeamDetail } from '../OrganizationTeamDetail'

const TEAM = {
  id: 't1',
  organization_id: 'org-1',
  name: 'Engineering',
  slug: 'engineering',
  description: 'Builds things',
  is_personal: false,
} as Team

const notFound = () =>
  new ApiError({
    type: 'about:blank',
    title: 'Not Found',
    status: 404,
    detail: 'Team not found',
    code: 'RESOURCE_NOT_FOUND',
    request_id: 'r',
    timestamp: '2026-12-25T00:00:00Z',
  })

const CONFIG_TAB_IDS = [
  'sharing-tab',
  'search-tab',
  'ai-summary-tab',
  'freshness-tab',
  'model-providers-tab',
  'embedding-providers-tab',
  'email-tab',
  'github-tab',
  'artifact-types-tab',
  'settings-audit-tab',
]

function renderDetail(search = '') {
  const router = createMemoryRouter(
    [
      {
        path: '/organization/teams/:teamId',
        element: <OrganizationTeamDetail organization={organization()} />,
      },
    ],
    { initialEntries: [`/organization/teams/t1${search}`] }
  )
  render(<RouterProvider router={router} />)
  return router
}

beforeEach(() => {
  service.getTeamDetails.mockResolvedValue(TEAM)
  listMembers.mockResolvedValue([
    {
      user_id: 'u1',
      email: 'alice@example.com',
      name: 'Alice',
      role: 'owner',
      joined_at: '2026-01-02T00:00:00Z',
    },
  ])
})

afterEach(() => {
  vi.clearAllMocks()
})

it('renders the team, its members and the way to its own page', async () => {
  renderDetail()

  expect(
    await screen.findByRole('heading', { name: 'Engineering' })
  ).toBeInTheDocument()
  expect(await screen.findByText('alice@example.com')).toBeInTheDocument()
  expect(service.getTeamDetails).toHaveBeenCalledWith('t1')
  expect(listMembers).toHaveBeenCalledWith('t1')
  expect(screen.getByRole('link', { name: 'Open team' })).toHaveAttribute(
    'href',
    '/teams/t1'
  )
  expect(screen.getByRole('link', { name: 'Back to teams' })).toHaveAttribute(
    'href',
    '/organization/teams'
  )
})

it('says so when the team has no members', async () => {
  listMembers.mockResolvedValue([])
  renderDetail()

  expect(
    await screen.findByText('This team has no members.')
  ).toBeInTheDocument()
})

it.each([
  ['an unknown team', () => Promise.reject(notFound())],
  [
    'a private workspace',
    () => Promise.resolve({ ...TEAM, is_personal: true }),
  ],
  [
    'a team of another organization',
    () => Promise.resolve({ ...TEAM, organization_id: 'org-2' }),
  ],
])('is not found for %s', async (_name, answer) => {
  service.getTeamDetails.mockImplementation(answer)
  renderDetail()

  expect(
    await screen.findByRole('heading', { name: 'Page not found' })
  ).toBeInTheDocument()
  expect(screen.queryByRole('tab')).not.toBeInTheDocument()
})

it('shows an error state when the request fails', async () => {
  service.getTeamDetails.mockRejectedValue(new Error('down'))
  renderDetail()

  expect(await screen.findByText('Failed to load the team')).toBeInTheDocument()
  expect(screen.getByText('down')).toBeInTheDocument()
})

describe('tabs (#1142)', () => {
  it('opens on Members and mounts no configuration tab', async () => {
    renderDetail()

    expect(
      await screen.findByRole('heading', { name: 'Members' })
    ).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Members' })).toHaveAttribute(
      'data-state',
      'active'
    )
    expect(screen.getAllByRole('tab')).toHaveLength(11)
    for (const testId of CONFIG_TAB_IDS) {
      expect(screen.queryByTestId(testId)).not.toBeInTheDocument()
    }
  })

  it('opens the tab named in ?tab=', async () => {
    renderDetail('?tab=sharing')

    expect(await screen.findByTestId('sharing-tab')).toHaveTextContent(
      'sharing-tab t1'
    )
    expect(screen.getByRole('tab', { name: 'Sharing' })).toHaveAttribute(
      'data-state',
      'active'
    )
    expect(
      screen.queryByRole('heading', { name: 'Members' })
    ).not.toBeInTheDocument()
  })

  it('falls back to Members for an unknown ?tab=', async () => {
    renderDetail('?tab=bogus')

    expect(
      await screen.findByRole('heading', { name: 'Members' })
    ).toBeInTheDocument()
  })

  it('mounts only the opened tab, keeps the header and replaces the URL', async () => {
    const router = renderDetail()
    await screen.findByRole('heading', { name: 'Members' })

    await userEvent.click(screen.getByRole('tab', { name: 'GitHub' }))
    expect(screen.getByTestId('github-tab')).toBeInTheDocument()
    expect(
      screen.queryByRole('heading', { name: 'Members' })
    ).not.toBeInTheDocument()
    for (const testId of CONFIG_TAB_IDS.filter(t => t !== 'github-tab')) {
      expect(screen.queryByTestId(testId)).not.toBeInTheDocument()
    }
    expect(router.state.location.search).toBe('?tab=github')
    expect(router.state.historyAction).toBe('REPLACE')
    expect(
      screen.getByRole('heading', { name: 'Engineering' })
    ).toBeInTheDocument()

    await userEvent.click(screen.getByRole('tab', { name: 'Settings audit' }))
    expect(screen.getByTestId('settings-audit-tab')).toBeInTheDocument()
    expect(screen.queryByTestId('github-tab')).not.toBeInTheDocument()
  })
})
