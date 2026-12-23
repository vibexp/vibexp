import { render, screen } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'

import { OrganizationRoutes } from '../OrganizationRoutes'
import { organization } from './fixtures'

const auth = vi.hoisted(() => ({
  organizations: [] as CurrentUserOrganization[],
}))
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: 'me', organizations: auth.organizations } }),
}))
vi.mock('../OrganizationMembers', () => ({
  OrganizationMembers: ({
    organization: org,
  }: {
    organization: CurrentUserOrganization
  }) => <div data-testid="members-page">{org.name}</div>,
}))
vi.mock('../OrganizationTeams', () => ({
  OrganizationTeams: () => <div data-testid="teams-page" />,
}))
vi.mock('@/pages/errors/NotFound', () => ({
  NotFound: () => <div data-testid="not-found" />,
}))

function renderAt(path: string) {
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="organization/*" element={<OrganizationRoutes />} />
      </Routes>
    </MemoryRouter>
  )
}

describe('OrganizationRoutes', () => {
  beforeEach(() => {
    auth.organizations = [organization()]
  })

  it('sends /organization to the Members page of the user’s organization', () => {
    renderAt('/organization')
    expect(screen.getByTestId('members-page')).toHaveTextContent('Acme')
  })

  it('is not found for an unknown page', () => {
    renderAt('/organization/elsewhere')
    expect(screen.getByTestId('not-found')).toBeInTheDocument()
  })

  it('is not found for a user with no organization', () => {
    auth.organizations = []
    renderAt('/organization/members')
    expect(screen.getByTestId('not-found')).toBeInTheDocument()
  })

  describe('the Teams section', () => {
    it('is a tab and a page for a holder of org.team.manage, whatever the role', () => {
      auth.organizations = [
        organization({ role: 'member', permissions: ['org.team.manage'] }),
      ]
      renderAt('/organization/teams')
      expect(screen.getByTestId('teams-page')).toBeInTheDocument()
      const nav = screen.getByRole('navigation', {
        name: 'Organization sections',
      })
      expect(screen.getByRole('link', { name: 'Teams' })).toHaveAttribute(
        'aria-current',
        'page'
      )
      expect(nav).toContainElement(
        screen.getByRole('link', { name: 'Members' })
      )
    })

    it('has no tab and is not found without org.team.manage, even for an owner role', () => {
      auth.organizations = [organization({ role: 'owner', permissions: [] })]
      renderAt('/organization/teams')
      expect(screen.getByTestId('not-found')).toBeInTheDocument()
      expect(screen.queryByTestId('teams-page')).not.toBeInTheDocument()
      expect(
        screen.queryByRole('navigation', { name: 'Organization sections' })
      ).not.toBeInTheDocument()
    })
  })
})
