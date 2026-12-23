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
})
