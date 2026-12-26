import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useEffect, useState } from 'react'
import { MemoryRouter, useLocation } from 'react-router'

import { OrganizationSwitcher } from '@/components/layout/OrganizationSwitcher'
import { STORAGE_KEYS } from '@/constants/storageKeys'
import { useTeam } from '@/contexts/TeamContext'
import { OrganizationScope } from '@/features/organization-scope/OrganizationScope'
import { resetStatusCatalog } from '@/hooks/statusCatalogStore'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { reportTeamForbidden } from '@/lib/teamForbidden'
import { resetSearchSummaries } from '@/pages/search/searchSummaryStore'
import { storage } from '@/utils/storage'

import {
  FORBIDDEN_REFRESH_INTERVAL_MS,
  OrganizationProvider,
} from '../OrganizationContext'
import { initialOrganization } from '../organizationState'

vi.unmock('@/contexts/OrganizationContext')

const mocks = vi.hoisted(() => ({
  auth: {
    user: null as {
      organizations: CurrentUserOrganization[]
      last_organization_id: string | null
    } | null,
    refreshUser: vi.fn(() => Promise.resolve()),
    logout: vi.fn(),
  },
  remember: vi.fn(),
  getTeams: vi.fn(),
}))
vi.mock('@/contexts/useAuth', () => ({ useAuth: () => mocks.auth }))
vi.mock('@/services/organizationService', () => ({
  organizationService: { rememberLastOrganization: mocks.remember },
}))
vi.mock('@/services/teamService', () => ({
  teamService: { getTeams: mocks.getTeams },
}))
vi.mock('@/pages/search/searchSummaryStore', () => ({
  resetSearchSummaries: vi.fn(),
}))
vi.mock('@/hooks/statusCatalogStore', () => ({ resetStatusCatalog: vi.fn() }))

function org(
  id: string,
  status: CurrentUserOrganization['status'] = 'active'
): CurrentUserOrganization {
  return {
    id,
    name: `Org ${id}`,
    slug: id,
    status,
    role: 'member',
    permissions: [],
    default_team_id: `team-${id}`,
  }
}

const STORED = STORAGE_KEYS.CURRENT_ORGANIZATION_ID

describe('initialOrganization', () => {
  const [a, b, c] = [org('a'), org('b'), org('c')]
  const off = org('off', 'suspended')

  it.each([
    ['the stored one', [a, b, c], 'b', 'c', 'b'],
    ['the last used one without a stored one', [a, b, c], null, 'c', 'c'],
    ['the last used one when not in the stored one', [a, b, c], 'x', 'c', 'c'],
    ['the first one', [a, b], 'x', 'y', 'a'],
    [
      'an active one instead of a stored suspended one',
      [a, off],
      'off',
      null,
      'a',
    ],
    [
      'an active one instead of a first suspended one',
      [off, b],
      null,
      null,
      'b',
    ],
    ['a suspended one when there is no other', [off], null, null, 'off'],
  ])('is %s', (_, organizations, stored, last, expected) => {
    expect(initialOrganization(organizations, stored, last)?.id).toBe(expected)
  })

  it('is null without organizations', () => {
    expect(initialOrganization([], 'a', 'a')).toBeNull()
  })
})

/** A page that keeps what it loaded in its own state, as the pages do. */
function Page() {
  const { currentTeam } = useTeam()
  const [seen, setSeen] = useState<string[]>([])
  const name = currentTeam?.name
  useEffect(() => {
    if (name) setSeen(all => [...all, name])
  }, [name])
  return (
    <>
      <output data-testid="seen">{seen.join(',')}</output>
      <output data-testid="path">{useLocation().pathname}</output>
    </>
  )
}

function App() {
  return (
    <MemoryRouter initialEntries={['/prompts/secret']}>
      <OrganizationProvider>
        <OrganizationSwitcher />
        <OrganizationScope>
          <Page />
        </OrganizationScope>
      </OrganizationProvider>
    </MemoryRouter>
  )
}

const seen = (names: string) =>
  waitFor(() => {
    expect(screen.getByTestId('seen')).toHaveTextContent(
      new RegExp(`^${names}$`)
    )
  })

describe('OrganizationProvider', () => {
  beforeEach(() => {
    // jsdom has none, and the open list calls it.
    Element.prototype.scrollIntoView = vi.fn()
    vi.clearAllMocks()
    storage.clear()
    mocks.auth.user = {
      organizations: [org('a'), org('b'), org('off', 'suspended')],
      last_organization_id: 'a',
    }
    mocks.remember.mockResolvedValue(undefined)
    mocks.getTeams.mockImplementation((id: string) =>
      Promise.resolve([
        { id: `team-${id}`, name: `Team ${id}`, organization_id: id },
      ])
    )
  })

  async function switchToB() {
    await userEvent.click(screen.getByTestId('organization-switcher'))
    await userEvent.click(screen.getByRole('option', { name: 'Org b' }))
  }

  it('switching drops everything held of the previous organization and goes home', async () => {
    storage.set(STORAGE_KEYS.CURRENT_PROJECT_ID, 'project-a')
    render(<App />)
    await seen('Team a')
    vi.mocked(resetSearchSummaries).mockClear()

    await switchToB()

    // Only b: the page was mounted afresh, not updated.
    await seen('Team b')
    expect(screen.getByTestId('path')).toHaveTextContent(/^\/$/)
    expect(storage.get(STORED)).toBe('b')
    expect(storage.get(STORAGE_KEYS.CURRENT_TEAM_ID)).toBe('team-b')
    expect(storage.get(STORAGE_KEYS.CURRENT_PROJECT_ID)).toBeNull()
    expect(resetSearchSummaries).toHaveBeenCalledOnce()
    expect(resetStatusCatalog).toHaveBeenCalledOnce()
    expect(mocks.remember).toHaveBeenCalledExactlyOnceWith('b')
  })

  it('switches also when the server does not remember it', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    mocks.remember.mockRejectedValue(new Error('down'))
    render(<App />)
    await switchToB()
    await seen('Team b')
    expect(error).toHaveBeenCalled()
    error.mockRestore()
  })

  it('opens the stored organization after a reload', async () => {
    storage.set(STORED, 'b')
    render(<App />)
    await seen('Team b')
  })

  it('offers no switch to a suspended organization', async () => {
    render(<App />)
    await userEvent.click(screen.getByTestId('organization-switcher'))
    expect(screen.getByRole('option', { name: /Org off/ })).toHaveAttribute(
      'aria-disabled',
      'true'
    )
  })

  it('has no switcher for a user in one organization', async () => {
    mocks.auth.user = { organizations: [org('a')], last_organization_id: null }
    render(<App />)
    await seen('Team a')
    expect(
      screen.queryByTestId('organization-switcher')
    ).not.toBeInTheDocument()
  })

  it('shows that the open organization is suspended instead of leaving it', async () => {
    const { rerender } = render(<App />)
    await seen('Team a')
    mocks.auth.user = {
      organizations: [org('a', 'suspended'), org('b')],
      last_organization_id: 'a',
    }
    rerender(<App />)
    expect(screen.getByText('Org a is suspended')).toBeInTheDocument()
    expect(screen.queryByTestId('seen')).not.toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('button', { name: 'Switch to Org b' })
    )
    await seen('Team b')
  })

  it('reads the user again on a refused team request, once per interval', () => {
    vi.useFakeTimers()
    const refuse = () => {
      act(() => {
        reportTeamForbidden('https://app.example.com/api/v1/teams/x', 403)
      })
    }
    try {
      render(<App />)
      refuse()
      refuse()
      expect(mocks.auth.refreshUser).toHaveBeenCalledTimes(1)
      vi.advanceTimersByTime(FORBIDDEN_REFRESH_INTERVAL_MS)
      refuse()
      expect(mocks.auth.refreshUser).toHaveBeenCalledTimes(2)
    } finally {
      vi.useRealTimers()
    }
  })
})
