import { render, screen, within } from '@testing-library/react'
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
vi.mock('../teams/OrganizationTeamDetail', () => ({
  OrganizationTeamDetail: () => <div data-testid="team-page" />,
}))
vi.mock('../projects/OrganizationProjects', () => ({
  OrganizationProjects: () => <div data-testid="projects-page" />,
}))
vi.mock('../projects/OrganizationProjectDetail', () => ({
  OrganizationProjectDetail: () => <div data-testid="project-page" />,
}))
vi.mock('../members/OrganizationMemberDetail', () => ({
  OrganizationMemberDetail: () => <div data-testid="member-page" />,
}))
vi.mock('../OrganizationAudit', () => ({
  OrganizationAudit: () => <div data-testid="audit-page" />,
}))
vi.mock('../settings/OrganizationModelProviders', () => ({
  OrganizationModelProviders: () => <div data-testid="model-providers" />,
}))
vi.mock('../settings/OrganizationEmbeddingProvider', () => ({
  OrganizationEmbeddingProvider: () => <div data-testid="embedding-provider" />,
}))
vi.mock('../settings/OrganizationSearchSettings', () => ({
  OrganizationSearchSettings: () => <div data-testid="search" />,
}))
vi.mock('../settings/OrganizationAiSummary', () => ({
  OrganizationAiSummary: () => <div data-testid="ai-summary" />,
}))
vi.mock('../settings/OrganizationEmailProvider', () => ({
  OrganizationEmailProvider: () => <div data-testid="email-provider" />,
}))
vi.mock('../settings/OrganizationFreshness', () => ({
  OrganizationFreshness: () => <div data-testid="freshness" />,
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

  it('lists every tab in a fixed order for a holder of all permissions', () => {
    auth.organizations = [
      organization({
        permissions: [
          'org.team.manage',
          'org.audit.read',
          'org.settings.update',
        ],
      }),
    ]
    renderAt('/organization/members')
    const nav = screen.getByRole('navigation', {
      name: 'Organization sections',
    })
    expect(
      within(nav)
        .getAllByRole('link')
        .map(link => link.textContent)
    ).toEqual(['Members', 'Teams', 'Projects', 'Audit log', 'Settings'])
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

  describe('the record pages (#1777)', () => {
    const PAGES = [
      ['/organization/teams/t1', 'team-page', 'Teams'],
      ['/organization/projects', 'projects-page', 'Projects'],
      ['/organization/projects/p1', 'project-page', 'Projects'],
    ] as const

    it.each(PAGES)(
      'serves %s to a holder of org.team.manage',
      (path, page, tab) => {
        auth.organizations = [
          organization({ permissions: ['org.team.manage'] }),
        ]
        renderAt(path)
        expect(screen.getByTestId(page)).toBeInTheDocument()
        expect(screen.getByRole('link', { name: tab })).toHaveAttribute(
          'aria-current',
          'page'
        )
      }
    )

    it.each(PAGES)('hides %s without it, even from an owner role', path => {
      auth.organizations = [
        organization({ role: 'owner', permissions: ['org.audit.read'] }),
      ]
      renderAt(path)
      expect(screen.getByTestId('not-found')).toBeInTheDocument()
      expect(screen.queryByRole('link', { name: 'Projects' })).toBeNull()
    })

    it('leaves the member page to decide for itself', () => {
      renderAt('/organization/members/u1')
      expect(screen.getByTestId('member-page')).toBeInTheDocument()
    })
  })

  describe('the Audit log section', () => {
    it('is a tab and a page for a holder of org.audit.read', () => {
      auth.organizations = [organization({ permissions: ['org.audit.read'] })]
      renderAt('/organization/audit')
      expect(screen.getByTestId('audit-page')).toBeInTheDocument()
      expect(screen.getByRole('link', { name: 'Audit log' })).toHaveAttribute(
        'aria-current',
        'page'
      )
    })

    it('does not exist without it, even for a role that usually has it', () => {
      auth.organizations = [
        organization({ role: 'admin', permissions: ['org.team.manage'] }),
      ]
      renderAt('/organization/audit')
      expect(screen.getByTestId('not-found')).toBeInTheDocument()
      expect(
        screen.queryByRole('link', { name: 'Audit log' })
      ).not.toBeInTheDocument()
    })
  })

  describe('the Settings section', () => {
    it.each([
      ['/organization/settings/model-providers', 'model-providers'],
      ['/organization/settings/embedding-provider', 'embedding-provider'],
      ['/organization/settings/search', 'search'],
      ['/organization/settings/ai-summary', 'ai-summary'],
      ['/organization/settings/email-provider', 'email-provider'],
      ['/organization/settings/freshness', 'freshness'],
    ])('serves %s to a holder of org.settings.update', (path, page) => {
      auth.organizations = [
        organization({ permissions: ['org.settings.update'] }),
      ]
      renderAt(path)
      expect(screen.getByTestId(page)).toBeInTheDocument()
      expect(screen.getByRole('link', { name: 'Settings' })).toHaveAttribute(
        'aria-current',
        'page'
      )
    })

    it('lists its pages on the hub', () => {
      auth.organizations = [
        organization({ permissions: ['org.settings.update'] }),
      ]
      renderAt('/organization/settings')
      expect(screen.getByText('Model Providers')).toBeInTheDocument()
      expect(screen.getByText('Embedding Provider')).toBeInTheDocument()
      expect(screen.queryByText('Team Overrides')).not.toBeInTheDocument()
    })

    it('redirects the legacy /organization/settings/overrides route to the settings hub', () => {
      auth.organizations = [
        organization({ permissions: ['org.settings.update'] }),
      ]
      renderAt('/organization/settings/overrides')
      expect(screen.getByText('Organization settings')).toBeInTheDocument()
      expect(screen.queryByText('Team Overrides')).not.toBeInTheDocument()
    })

    it.each([
      '/organization/settings',
      '/organization/settings/model-providers',
      '/organization/settings/embedding-provider',
      '/organization/settings/search',
      '/organization/settings/ai-summary',
      '/organization/settings/email-provider',
      '/organization/settings/freshness',
      '/organization/settings/overrides',
    ])(
      'hides %s without org.settings.update, even from an owner role',
      path => {
        auth.organizations = [
          organization({ role: 'owner', permissions: ['org.team.manage'] }),
        ]
        renderAt(path)
        expect(screen.getByTestId('not-found')).toBeInTheDocument()
        expect(
          screen.queryByRole('link', { name: 'Settings' })
        ).not.toBeInTheDocument()
      }
    )
  })

  // GitHub has installed the App by then: do not hide that it is not connected.
  it.each([
    ['without org.settings.update', () => [organization()]],
    ['without an organization', () => []],
  ])('says that GitHub is not connected on the way back %s', (_name, orgs) => {
    auth.organizations = orgs()
    renderAt(
      '/organization/settings/github?installation_id=5&setup_action=install&code=c&state=s'
    )
    expect(screen.getByText('GitHub is not connected')).toBeInTheDocument()
    expect(screen.queryByTestId('not-found')).toBeNull()
  })

  it.each([
    '/organization/settings/github',
    // Changing the repositories of an App that is connected already.
    '/organization/settings/github?installation_id=5&setup_action=update',
  ])('is not found without org.settings.update: %s', path => {
    renderAt(path)
    expect(screen.getByTestId('not-found')).toBeInTheDocument()
  })
})
