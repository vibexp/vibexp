import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, useLocation } from 'react-router'

const list = vi.hoisted(() => vi.fn())
vi.mock('../organizationProjectsService', () => ({
  organizationProjectsService: { list },
}))
const listTeams = vi.hoisted(() => vi.fn())
vi.mock('../../organizationTeamsService', () => ({
  organizationTeamsService: { list: listTeams },
}))

import { organization, team } from '../../__tests__/fixtures'
import { OrganizationProjects } from '../OrganizationProjects'

const PROJECT = {
  id: 'p1',
  name: 'Platform',
  slug: 'platform',
  team: { id: 't1', name: 'Engineering', slug: 'engineering' },
  owner: { id: 'u1', email: 'creator@example.com', name: 'Creator' },
  resource_counts: {
    prompts: 1,
    artifacts: 2,
    memories: 0,
    blueprints: 0,
    feed_items: 0,
    total: 3,
  },
  last_resource_created_at: null,
  created_at: '2026-01-01T00:00:00Z',
}
const DEFAULT_QUERY = {
  page: 1,
  limit: 20,
  search: undefined,
  team_id: undefined,
  sort_by: 'created_at',
  sort_order: 'desc',
}

function Address() {
  return <div data-testid="address">{useLocation().search}</div>
}

function renderPage(search = '') {
  render(
    <MemoryRouter initialEntries={[`/organization/projects${search}`]}>
      <OrganizationProjects organization={organization()} />
      <Address />
    </MemoryRouter>
  )
}

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn()
})

beforeEach(() => {
  vi.clearAllMocks()
  list.mockResolvedValue({
    projects: [PROJECT],
    total_count: 1,
    page: 1,
    per_page: 20,
    total_pages: 1,
  })
  listTeams.mockResolvedValue({
    teams: [team({ id: 't1', name: 'Engineering' })],
    total_pages: 1,
  })
})

it('lists the projects with links to the project and its team', async () => {
  renderPage()
  expect(await screen.findByRole('link', { name: 'Platform' })).toHaveAttribute(
    'href',
    '/organization/projects/p1'
  )
  expect(screen.getByRole('link', { name: 'Engineering' })).toHaveAttribute(
    'href',
    '/organization/teams/t1'
  )
  expect(screen.getByText('creator@example.com')).toBeInTheDocument()
  expect(list).toHaveBeenCalledWith('org-1', DEFAULT_QUERY)
})

it('reads the view from the address', async () => {
  renderPage('?search=pla&team_id=t1&sort_by=name&sort_order=asc&page=2')
  await screen.findByRole('link', { name: 'Platform' })
  expect(list).toHaveBeenCalledWith('org-1', {
    page: 2,
    limit: 20,
    search: 'pla',
    team_id: 't1',
    sort_by: 'name',
    sort_order: 'asc',
  })
})

it('sends the defaults for values the API would refuse', async () => {
  renderPage('?sort_by=owner&sort_order=up&page=-1')
  await screen.findByRole('link', { name: 'Platform' })
  expect(list).toHaveBeenCalledWith('org-1', DEFAULT_QUERY)
})

it('sorts by a column, then flips it', async () => {
  renderPage('?page=3')
  await userEvent.click(
    await screen.findByRole('button', { name: 'Resources' })
  )
  await waitFor(() => {
    expect(list).toHaveBeenLastCalledWith('org-1', {
      ...DEFAULT_QUERY,
      sort_by: 'total_resource_count',
    })
  })
  await userEvent.click(
    await screen.findByRole('button', { name: 'Resources' })
  )
  await waitFor(() => {
    expect(list).toHaveBeenLastCalledWith('org-1', {
      ...DEFAULT_QUERY,
      sort_by: 'total_resource_count',
      sort_order: 'asc',
    })
  })
})

it('filters by team', async () => {
  renderPage()
  await userEvent.click(
    screen.getByRole('combobox', { name: 'Filter by team' })
  )
  await userEvent.click(
    await screen.findByRole('option', { name: 'Engineering' })
  )
  await waitFor(() => {
    expect(list).toHaveBeenLastCalledWith('org-1', {
      ...DEFAULT_QUERY,
      team_id: 't1',
    })
  })
})

it('offers to clear the filters when nothing matches', async () => {
  list.mockResolvedValue({
    projects: [],
    total_count: 0,
    page: 1,
    per_page: 20,
    total_pages: 0,
  })
  renderPage('?search=zzz')
  expect(await screen.findByText('No projects found')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Clear filters' }))
  expect(await screen.findByText('No projects yet')).toBeInTheDocument()
  expect(screen.getByTestId('address')).toBeEmptyDOMElement()
})

it('shows a failure', async () => {
  list.mockRejectedValue(new Error('down'))
  renderPage()
  expect(
    await screen.findByText('Failed to load the projects')
  ).toBeInTheDocument()
  expect(screen.getByText('down')).toBeInTheDocument()
})
