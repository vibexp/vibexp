import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { toast } from '@/lib/toast'
import type { TeamEmailProviderResponse } from '@/services/emailProviderService'
import { emailProviderService } from '@/services/emailProviderService'
import type { Team } from '@/services/teamService'

const mockUseTeam = vi.hoisted(() => vi.fn())
const mockUseAuth = vi.hoisted(() => vi.fn())

vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => mockUseAuth(),
}))

vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => mockUseTeam(),
}))

vi.mock('@/hooks/useErrorHandler', () => {
  const handleError = vi.fn()
  return { useErrorHandler: () => ({ handleError }) }
})

vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

vi.mock('@/services/emailProviderService', () => ({
  emailProviderService: {
    getEmailProvider: vi.fn(),
    upsertEmailProvider: vi.fn(),
    deleteEmailProvider: vi.fn(),
    testEmailProvider: vi.fn(),
  },
}))

import { EmailProvider } from '../EmailProvider'

const service = vi.mocked(emailProviderService)
const mockedToast = vi.mocked(toast)

const inheriting: TeamEmailProviderResponse = {
  configured: false,
  source: 'instance',
  effective_from_address: 'noreply@instance.test',
  provider_type: null,
  has_credential: false,
  team_override_allowed: true,
  organization_defaults: null,
}

const configured = (
  overrides: Partial<TeamEmailProviderResponse> = {}
): TeamEmailProviderResponse => ({
  configured: true,
  source: 'team',
  effective_from_address: 'hello@acme.test',
  provider_type: 'mailgun',
  has_credential: true,
  team_override_allowed: true,
  organization_defaults: null,
  from_address: 'hello@acme.test',
  from_name: 'Acme Team',
  settings: { mailgun: { domain: 'mg.acme.test' } },
  is_healthy: true,
  last_success_at: '2026-07-20T10:00:00Z',
  ...overrides,
})

const adminTeam = {
  currentTeam: {
    id: 'team-1',
    name: 'Test Team',
    permissions: ['team.update'],
  },
  teams: [{ id: 'team-1', name: 'Test Team' }],
  isLoading: false,
  setCurrentTeam: vi.fn(),
  refreshTeams: vi.fn() as () => Promise<void>,
}

const memberTeam = {
  ...adminTeam,
  currentTeam: {
    id: 'team-1',
    name: 'Test Team',
    permissions: ['resource.create'],
  },
}

const asTeam = (ctx: typeof adminTeam) => ctx.currentTeam as unknown as Team

const renderPage = (team: Team = asTeam(adminTeam)) =>
  render(
    <MemoryRouter>
      <EmailProvider team={team} />
    </MemoryRouter>
  )

beforeEach(() => {
  vi.clearAllMocks()
  mockUseTeam.mockReturnValue(adminTeam)
  mockUseAuth.mockReturnValue({ user: { id: 'user-1', organizations: [] } })
  service.getEmailProvider.mockResolvedValue(inheriting)
})

describe('EmailProvider — read-only legacy (#2003)', () => {
  it('shows inherited instance provider read-only with managed-by-org notice and no form', async () => {
    renderPage()

    expect(
      await screen.findByText(/using the instance default/i)
    ).toBeInTheDocument()
    expect(screen.getAllByText('noreply@instance.test').length).toBeGreaterThan(
      0
    )
    expect(screen.getByTestId('team-managed-by-org-notice')).toBeInTheDocument()
    expect(screen.queryByTestId('team-legacy-warning')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /save changes/i })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /send test email/i })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /revert/i })
    ).not.toBeInTheDocument()
  })

  it('shows legacy warning, non-secret summary, org link, and revert for configured team provider', async () => {
    const user = userEvent.setup()
    mockUseAuth.mockReturnValue({
      user: {
        id: 'user-1',
        organizations: [
          { id: 'org-1', name: 'Acme', permissions: ['org.settings.update'] },
        ],
      },
    })
    service.getEmailProvider
      .mockResolvedValueOnce(configured())
      .mockResolvedValueOnce(inheriting)
    service.deleteEmailProvider.mockResolvedValue(undefined)
    renderPage()

    expect(
      await screen.findByText(/last delivered successfully/i)
    ).toBeInTheDocument()
    expect(screen.getByTestId('team-legacy-warning')).toBeInTheDocument()
    expect(
      screen.getByRole('link', {
        name: /Manage in organization email provider settings/i,
      })
    ).toHaveAttribute('href', '/organization/settings/email-provider')
    expect(screen.getByText('hello@acme.test')).toBeInTheDocument()
    expect(screen.getByText('Stored')).toBeInTheDocument()
    expect(screen.getByText('Legacy (team)')).toBeInTheDocument()
    expect(screen.queryByText(/Send test email/i)).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /save changes/i })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /send test email/i })
    ).not.toBeInTheDocument()

    await user.click(
      screen.getByRole('button', { name: /revert to the instance default/i })
    )
    const dialog = await screen.findByRole('alertdialog')
    const confirmButton = dialog.querySelector('button:last-child')
    expect(confirmButton).not.toBeNull()
    await user.click(confirmButton!)

    await waitFor(() => {
      expect(service.deleteEmailProvider).toHaveBeenCalledWith('team-1')
    })
    expect(mockedToast.success).toHaveBeenCalled()
  })

  it('surfaces health error when delivery is failing', async () => {
    service.getEmailProvider.mockResolvedValue(
      configured({
        is_healthy: false,
        last_error: 'smtp: connection refused',
        last_error_at: '2026-07-21T09:00:00Z',
      })
    )
    renderPage()

    expect(
      await screen.findByText(/smtp: connection refused/i)
    ).toBeInTheDocument()
    expect(screen.getByText('Delivery failing')).toBeInTheDocument()
  })

  it('hides remove action for members while keeping metadata readable', async () => {
    service.getEmailProvider.mockResolvedValue(configured())
    renderPage(asTeam(memberTeam))

    expect(await screen.findByText('hello@acme.test')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /revert|remove/i })
    ).not.toBeInTheDocument()
    expect(
      screen.getByText(/Ask an organization owner or admin/i)
    ).toBeInTheDocument()
  })

  it('loads the email provider for the URL team (#584)', async () => {
    const urlTeamB = {
      id: 'team-b',
      name: 'Team B',
      permissions: ['team.update'],
    } as unknown as Team
    renderPage(urlTeamB)

    await waitFor(() => {
      expect(service.getEmailProvider).toHaveBeenCalledWith('team-b')
    })
  })

  it('shows an error alert if loading fails', async () => {
    service.getEmailProvider.mockRejectedValueOnce(new Error('email load boom'))
    renderPage()

    expect(await screen.findByText('email load boom')).toBeInTheDocument()
  })
})
