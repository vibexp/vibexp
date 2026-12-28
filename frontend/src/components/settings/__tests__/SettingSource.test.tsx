import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'

import { SettingSourceBadge, TeamLegacySettingsNotice } from '../SettingSource'

const mockCan = vi.hoisted(() => vi.fn(() => false))
vi.mock('@/hooks/useOrganizationPermissions', () => ({
  useOrganizationPermissions: () => ({ can: mockCan }),
}))

describe('SettingSourceBadge', () => {
  it('labels a team own setting as Legacy (team)', () => {
    render(<SettingSourceBadge source="team" ownSource="team" />)
    expect(screen.getByText('Legacy (team)')).toBeInTheDocument()
  })

  it('labels an inherited organization setting as From organization', () => {
    render(<SettingSourceBadge source="organization" ownSource="team" />)
    expect(screen.getByText('From organization')).toBeInTheDocument()
  })

  it('labels instance fallback as Using instance defaults', () => {
    render(<SettingSourceBadge source="instance" ownSource="team" />)
    expect(screen.getByText('Using instance defaults')).toBeInTheDocument()
  })

  it('renders nothing for an organization setting on the organization page', () => {
    const { container } = render(
      <SettingSourceBadge source="organization" ownSource="organization" />
    )
    expect(container).toBeEmptyDOMElement()
  })
})

describe('TeamLegacySettingsNotice', () => {
  beforeEach(() => {
    mockCan.mockReturnValue(false)
  })

  it('shows the legacy warning only when the team has its own value still in use', () => {
    render(
      <MemoryRouter>
        <TeamLegacySettingsNotice
          hasOwnValue
          inUse
          organizationPath="/organization/settings/search"
          organizationLabel="organization search settings"
        />
      </MemoryRouter>
    )

    expect(screen.getByTestId('team-legacy-warning')).toBeInTheDocument()
    expect(
      screen.getByText(/Legacy team setting — read-only/i)
    ).toBeInTheDocument()
    expect(
      screen.getByText(/Ask an organization owner or admin/i)
    ).toBeInTheDocument()
    expect(screen.queryByRole('link')).toBeNull()
  })

  it('links organization admins straight to the matching organization page', () => {
    mockCan.mockReturnValue(true)

    render(
      <MemoryRouter>
        <TeamLegacySettingsNotice
          hasOwnValue
          inUse
          organizationPath="/organization/settings/search"
          organizationLabel="organization search settings"
        />
      </MemoryRouter>
    )

    const link = screen.getByRole('link', {
      name: /Manage in organization search settings/i,
    })
    expect(link).toHaveAttribute('href', '/organization/settings/search')
  })

  it('shows the informational managed-by-org notice once switched or with no own value', () => {
    render(
      <MemoryRouter>
        <TeamLegacySettingsNotice
          hasOwnValue
          inUse={false}
          organizationPath="/organization/settings/search"
          organizationLabel="organization search settings"
        />
      </MemoryRouter>
    )

    expect(screen.queryByTestId('team-legacy-warning')).toBeNull()
    expect(screen.getByTestId('team-managed-by-org-notice')).toHaveTextContent(
      /no longer in use and can be removed/i
    )
  })

  it('warns a private workspace with a legacy GitHub App that GitHub stops at the switch', () => {
    render(
      <MemoryRouter>
        <TeamLegacySettingsNotice
          hasOwnValue
          inUse
          organizationPath="/organization/settings/github"
          organizationLabel="organization GitHub App settings"
          privateWorkspaceGitHub
        />
      </MemoryRouter>
    )

    expect(screen.getByTestId('team-legacy-warning')).toHaveTextContent(
      /Private workspaces never use the organization’s GitHub App, so GitHub will stop working here once your organization switches/i
    )
  })
})
