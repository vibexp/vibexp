import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'

import type { OrganizationTeam } from '../organizationMembersService'
import { OrganizationTeams } from '../OrganizationTeams'
import { organizationTeamSharingService } from '../organizationTeamSharingService'
import type { OrganizationTeamList } from '../organizationTeamsService'
import { organizationTeamsService } from '../organizationTeamsService'
import { ORG_ID, organization, team } from './fixtures'

vi.mock('../organizationTeamsService', () => ({
  organizationTeamsService: { list: vi.fn() },
}))
vi.mock('../organizationTeamSharingService', async () => {
  const actual = await vi.importActual<
    typeof import('../organizationTeamSharingService')
  >('../organizationTeamSharingService')
  return {
    ...actual,
    organizationTeamSharingService: { get: vi.fn() },
  }
})
const refreshTeams = vi.hoisted(() => vi.fn(() => Promise.resolve([])))
vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => ({ refreshTeams }),
}))
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: 'user-me', organizations: [] } }),
}))
// The dialogs have suites of their own: probe them so this one asserts the
// page's wiring only.
vi.mock('../CreateOrganizationTeamDialog', () => ({
  CreateOrganizationTeamDialog: ({
    open,
    onCreated,
  }: {
    open: boolean
    onCreated: () => void
  }) =>
    open ? (
      <button type="button" onClick={onCreated}>
        probe-created
      </button>
    ) : null,
}))
vi.mock('@/pages/teams/EditTeamModal', () => ({
  EditTeamModal: ({
    team: t,
    onSuccess,
  }: {
    team: { id: string; name: string }
    onSuccess: () => void
  }) => (
    <button type="button" data-testid="edit-modal" onClick={onSuccess}>
      rename {t.name}
    </button>
  ),
}))
vi.mock('@/pages/teams/DeleteTeamModal', () => ({
  DeleteTeamModal: ({
    team: t,
    onSuccess,
  }: {
    team: { id: string; name: string }
    onSuccess: () => void
  }) => (
    <button type="button" data-testid="delete-modal" onClick={onSuccess}>
      delete {t.name}
    </button>
  ),
}))

const list = vi.mocked(organizationTeamsService.list)
const getSharing = vi.mocked(organizationTeamSharingService.get)

beforeAll(() => {
  // Radix DropdownMenu relies on pointer APIs jsdom does not implement.
  Element.prototype.scrollIntoView = vi.fn()
  Element.prototype.hasPointerCapture = vi.fn()
  Element.prototype.releasePointerCapture = vi.fn()
})

/** What the server grants a team owner, or a manager who is not in the team. */
const OWNER_PERMISSIONS: OrganizationTeam['permissions'] = [
  'team.update',
  'team.delete',
  'member.add',
]

const PLATFORM = team({ permissions: OWNER_PERMISSIONS })
const DESIGN = team({
  id: 'team-2',
  name: 'Design',
  slug: 'design',
  description: 'Brand and product design',
  owner: { user_id: 'user-grace', name: 'Grace', email: 'grace@example.com' },
  member_count: 1,
  permissions: OWNER_PERMISSIONS,
})

function page(
  teams = [PLATFORM, DESIGN],
  overrides: Partial<OrganizationTeamList> = {}
): OrganizationTeamList {
  return {
    teams,
    total_count: teams.length,
    page: 1,
    per_page: 20,
    total_pages: 1,
    ...overrides,
  }
}

/** An org admin by permissions, with a deliberately mismatched role. */
const MANAGER: CurrentUserOrganization['permissions'] = [
  'org.team.manage',
  'org.team.create',
]

function LocationProbe() {
  return <div data-testid="location">{useLocation().search}</div>
}

function renderPage(
  org: CurrentUserOrganization = organization({ permissions: MANAGER }),
  initial = '/organization/teams'
) {
  render(
    <MemoryRouter initialEntries={[initial]}>
      <Routes>
        <Route
          path="/organization/teams"
          element={
            <>
              <OrganizationTeams organization={org} />
              <LocationProbe />
            </>
          }
        />
        <Route
          path="/teams/:id"
          element={<div data-testid="team-scope-probe" />}
        />
      </Routes>
    </MemoryRouter>
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  list.mockResolvedValue(page())
  getSharing.mockImplementation((_orgId, teamId) =>
    Promise.resolve({ team_id: teamId, mode: 'off', target_team_ids: [] })
  )
})

describe('OrganizationTeams', () => {
  it('lists every team with its owner, member count and a link to it', async () => {
    renderPage()

    const row = (await screen.findByText('Design')).closest('tr') as HTMLElement
    expect(within(row).getByText('Brand and product design')).toBeVisible()
    expect(within(row).getByText('Grace')).toBeInTheDocument()
    expect(within(row).getByText('grace@example.com')).toBeInTheDocument()
    expect(within(row).getByText('1')).toBeInTheDocument()
    expect(within(row).getByRole('link', { name: 'Design' })).toHaveAttribute(
      'href',
      '/teams/team-2'
    )
    expect(list).toHaveBeenCalledWith(ORG_ID, { page: 1, search: '' })
    expect(screen.getByText(/2 teams/)).toBeInTheDocument()
  })

  it('searches on the server once typing pauses, and pages from the URL', async () => {
    renderPage(undefined, '/organization/teams?page=2')
    await screen.findByText('Design')
    expect(list).toHaveBeenLastCalledWith(ORG_ID, { page: 2, search: '' })

    await userEvent.type(screen.getByLabelText('Search teams'), 'plat')

    await waitFor(() => {
      expect(list).toHaveBeenLastCalledWith(ORG_ID, {
        page: 1,
        search: 'plat',
      })
    })
    expect(screen.getByTestId('location')).toHaveTextContent('?search=plat')
  })

  it('shows the error when the list fails', async () => {
    list.mockRejectedValue(new Error('teams down'))
    renderPage()
    expect(await screen.findByText('teams down')).toBeInTheDocument()
  })

  it('says when nothing matches the search', async () => {
    list.mockResolvedValue(page([]))
    renderPage(undefined, '/organization/teams?search=zzz')
    expect(await screen.findByText('No teams found')).toBeInTheDocument()
  })

  it('offers Create team with org.team.create and refetches after one is created', async () => {
    renderPage()
    await screen.findByText('Design')
    const calls = list.mock.calls.length

    await userEvent.click(screen.getByTestId('org-create-team-button'))
    await userEvent.click(screen.getByRole('button', { name: 'probe-created' }))

    await waitFor(() => {
      expect(list.mock.calls.length).toBeGreaterThan(calls)
    })
  })

  it('offers no Create team without org.team.create, even for an owner role', async () => {
    renderPage(
      organization({ role: 'owner', permissions: ['org.team.manage'] })
    )
    await screen.findByText('Design')
    expect(
      screen.queryByTestId('org-create-team-button')
    ).not.toBeInTheDocument()
  })

  it('renames a team from its row menu, then refetches and refreshes the switcher', async () => {
    renderPage()
    await screen.findByText('Design')
    const calls = list.mock.calls.length

    await userEvent.click(
      screen.getByRole('button', { name: 'Actions for Design' })
    )
    await userEvent.click(screen.getByRole('menuitem', { name: 'Rename' }))
    const modal = screen.getByTestId('edit-modal')
    expect(modal).toHaveTextContent('rename Design')

    await userEvent.click(modal)
    await waitFor(() => {
      expect(list.mock.calls.length).toBeGreaterThan(calls)
    })
    expect(refreshTeams).toHaveBeenCalled()
  })

  it('deletes a team from its row menu', async () => {
    renderPage()
    await screen.findByText('Platform')

    await userEvent.click(
      screen.getByRole('button', { name: 'Actions for Platform' })
    )
    await userEvent.click(screen.getByRole('menuitem', { name: 'Delete' }))
    expect(screen.getByTestId('delete-modal')).toHaveTextContent(
      'delete Platform'
    )
  })

  it('opens a team from its row menu', async () => {
    renderPage()
    await screen.findByText('Platform')

    await userEvent.click(
      screen.getByRole('button', { name: 'Actions for Platform' })
    )
    await userEvent.click(screen.getByRole('menuitem', { name: 'Open' }))
    expect(screen.getByTestId('team-scope-probe')).toBeInTheDocument()
  })

  // #1830: the organization permission opens the page, but what the caller may
  // do in a team is that team's own answer. An organization admin who is a
  // plain member of a team is only a member there.
  it.each<{
    who: string
    permissions: OrganizationTeam['permissions']
    items: string[]
  }>([
    {
      who: 'the team owner, or a manager who is not in the team',
      permissions: OWNER_PERMISSIONS,
      items: ['Open', 'View configuration', 'Rename', 'Delete'],
    },
    {
      who: 'a team admin',
      permissions: ['team.update', 'member.add'],
      items: ['Open', 'View configuration', 'Rename'],
    },
    {
      who: 'a plain team member',
      permissions: ['resource.create'],
      items: ['Open', 'View configuration'],
    },
  ])(
    'offers $who only the row actions they may take',
    async ({ permissions, items }) => {
      // The other row grants everything: each row must follow its own team.
      list.mockResolvedValue(page([team({ permissions }), DESIGN]))
      renderPage()
      await screen.findByText('Platform')

      await userEvent.click(
        screen.getByRole('button', { name: 'Actions for Platform' })
      )

      expect(
        screen.getAllByRole('menuitem').map(item => item.textContent)
      ).toEqual(items)
    }
  )

  it('follows the team, not the organization, permissions for the row actions', async () => {
    renderPage(organization({ role: 'member', permissions: [] }))
    await screen.findByText('Platform')

    await userEvent.click(
      screen.getByRole('button', { name: 'Actions for Platform' })
    )
    expect(screen.getByRole('menuitem', { name: 'Rename' })).toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: 'Delete' })).toBeInTheDocument()
  })

  it('marks shared teams clearly in the list and links to their sharing tab', async () => {
    getSharing.mockImplementation((_orgId, teamId) => {
      if (teamId === PLATFORM.id) {
        return Promise.resolve({
          team_id: teamId,
          mode: 'all',
          target_team_ids: [],
        })
      }
      return Promise.resolve({
        team_id: teamId,
        mode: 'selected',
        target_team_ids: [PLATFORM.id],
      })
    })
    renderPage()

    const platformRow = (await screen.findByText('Platform')).closest(
      'tr'
    ) as HTMLElement
    const designRow = (await screen.findByText('Design')).closest(
      'tr'
    ) as HTMLElement

    expect(
      await within(platformRow).findByText('Shared · All teams')
    ).toBeInTheDocument()
    expect(
      within(platformRow).getByRole('link', { name: /Shared · All teams/ })
    ).toHaveAttribute('href', `/organization/teams/${PLATFORM.id}?tab=sharing`)

    expect(
      await within(designRow).findByText('Shared · 1 team')
    ).toBeInTheDocument()
    expect(
      within(designRow).getByRole('link', { name: /Shared · 1 team/ })
    ).toHaveAttribute('href', `/organization/teams/${DESIGN.id}?tab=sharing`)
  })

  it('keeps rendering the teams list if a sharing lookup fails', async () => {
    getSharing.mockRejectedValue(new Error('sharing unavailable'))
    renderPage()

    const row = (await screen.findByText('Design')).closest('tr') as HTMLElement
    expect(within(row).getByText('Grace')).toBeInTheDocument()
    expect(
      within(row).queryByTestId('org-team-sharing-badge')
    ).not.toBeInTheDocument()
  })

  it('gives the row menu trigger a real element as its box (#891)', async () => {
    renderPage()
    await screen.findByText('Platform')
    const trigger = screen.getByRole('button', {
      name: 'Actions for Platform',
    })
    // Radix stamps its state on the element it measures: it must be the
    // button itself, not a `display: contents` wrapper.
    expect(trigger).toHaveAttribute('data-state', 'closed')
    expect(trigger.tagName).toBe('BUTTON')
  })
})
