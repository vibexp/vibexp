import { render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'

import { OrganizationLinkSwitch } from '../OrganizationLinkSwitch'

const mockSwitchOrganization = vi.hoisted(() => vi.fn())
const mockOrganizations = vi.hoisted(() => ({
  current: null as CurrentUserOrganization | null,
  list: [] as CurrentUserOrganization[],
}))

vi.mock('@/contexts/OrganizationContext', () => ({
  useOrganization: () => ({
    currentOrganization: mockOrganizations.current,
    organizations: mockOrganizations.list,
    switchOrganization: mockSwitchOrganization,
  }),
}))

const ORG_A: CurrentUserOrganization = {
  id: 'org-a',
  name: 'Org Alpha',
  slug: 'org-alpha',
  role: 'member',
  status: 'active',
  default_team_id: null,
  permissions: [],
}

const ORG_B: CurrentUserOrganization = {
  id: 'org-b',
  name: 'Org Beta',
  slug: 'org-beta',
  role: 'member',
  status: 'active',
  default_team_id: null,
  permissions: [],
}

function LocationEcho() {
  const { pathname, search, hash } = useLocation()
  return (
    <div data-testid="child-location">
      {pathname}
      {search}
      {hash}
    </div>
  )
}

function renderAt(initialEntry: string) {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <OrganizationLinkSwitch>
        <Routes>
          <Route path="*" element={<LocationEcho />} />
        </Routes>
      </OrganizationLinkSwitch>
    </MemoryRouter>
  )
}

describe('OrganizationLinkSwitch', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockOrganizations.current = ORG_A
    mockOrganizations.list = [ORG_A, ORG_B]
  })

  it('switches to another organization named in the URL and withholds children until switched', async () => {
    renderAt('/feed-items/item-42?organization=org-b')

    expect(screen.queryByTestId('child-location')).not.toBeInTheDocument()

    await waitFor(() => {
      expect(mockSwitchOrganization).toHaveBeenCalledExactlyOnceWith(
        'org-b',
        '/feed-items/item-42',
        { replace: true }
      )
    })
  })

  it('preserves other query parameters and hash when switching', async () => {
    renderAt('/teams/t-1?tab=members&organization=org-b#section')

    await waitFor(() => {
      expect(mockSwitchOrganization).toHaveBeenCalledExactlyOnceWith(
        'org-b',
        '/teams/t-1?tab=members#section',
        { replace: true }
      )
    })
  })

  it('strips the query param without switching when already in the target organization', async () => {
    renderAt('/feed-items/item-42?organization=org-a')

    await waitFor(() => {
      expect(screen.getByTestId('child-location')).toHaveTextContent(
        '/feed-items/item-42'
      )
    })
    expect(mockSwitchOrganization).not.toHaveBeenCalled()
  })

  it('does not switch when the requested organization is not one of the user organizations', async () => {
    renderAt('/feed-items/item-42?organization=org-removed')

    await waitFor(() => {
      expect(screen.getByTestId('child-location')).toHaveTextContent(
        '/feed-items/item-42'
      )
    })
    expect(mockSwitchOrganization).not.toHaveBeenCalled()
  })

  it('renders children directly when no organization parameter is present', () => {
    renderAt('/feeds/items/item-42')

    expect(screen.getByTestId('child-location')).toHaveTextContent(
      '/feeds/items/item-42'
    )
    expect(mockSwitchOrganization).not.toHaveBeenCalled()
  })
})
