import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import type { AdminUserDetail } from '@/services/adminService'
import { ApiError } from '@/types/errors'

const members = vi.hoisted(() => ({
  get: vi.fn(),
  emailSetupLink: vi.fn(),
  emailResetLink: vi.fn(),
}))
vi.mock('../organizationMemberDetailService', () => ({
  organizationMemberDetailService: members,
}))
const admin = vi.hoisted(() => ({ getUser: vi.fn() }))
vi.mock('@/services/adminService', () => ({ adminService: admin }))
const signInMethods = vi.hoisted(() => vi.fn())
vi.mock('@/services/authService', () => ({
  authService: { getSignInMethods: signInMethods },
}))
const auth = vi.hoisted(() => ({ user: {} }))
vi.mock('@/contexts/useAuth', () => ({ useAuth: () => auth }))
const handleError = vi.hoisted(() => vi.fn())
vi.mock('@/hooks/useErrorHandler', () => ({
  useErrorHandler: () => ({ handleError }),
}))
const toast = vi.hoisted(() => ({ success: vi.fn() }))
vi.mock('@/lib/toast', () => ({ toast }))
// Both fetch for themselves and have their own suites.
vi.mock('../MemberOverviewTab', () => ({
  MemberOverviewTab: ({ userId }: { userId: string }) => (
    <div data-testid="overview-tab">{userId}</div>
  ),
}))
vi.mock('../../account/UserNotifications', () => ({
  UserNotifications: () => null,
}))

import { member, organization } from '../../__tests__/fixtures'
import { OrganizationMemberDetail } from '../OrganizationMemberDetail'

const PROFILE = {
  member: member({ user_id: 'u1' }),
  teams: [{ id: 't1', name: 'Engineering', role: 'admin' }],
  needs_setup: false,
}
const ACCOUNT = {
  id: 'u1',
  email: 'ada@example.com',
  name: 'Ada',
  sign_in_methods: ['google'],
  has_password: false,
  password_disabled: false,
  pending_setup: false,
  idp_provider: 'google',
  status: 'active',
  created_at: '2026-01-01T00:00:00Z',
  memberships: [],
} as AdminUserDetail

const notFound = () =>
  new ApiError({
    type: 'about:blank',
    title: 'Not Found',
    status: 404,
    detail: 'Not found',
    code: 'RESOURCE_NOT_FOUND',
    request_id: 'r',
    timestamp: '2026-12-25T00:00:00Z',
  })

const ORG_ADMIN: CurrentUserOrganization['permissions'] = [
  'org.member.role.update',
  'org.team.manage',
]

function renderPage(
  permissions: CurrentUserOrganization['permissions'],
  search = ''
) {
  render(
    <MemoryRouter initialEntries={[`/organization/members/u1${search}`]}>
      <Routes>
        <Route
          path="/organization/members/:userId"
          element={
            <OrganizationMemberDetail
              organization={organization({ permissions })}
            />
          }
        />
      </Routes>
    </MemoryRouter>
  )
}

const accountSection = () => screen.queryByRole('region', { name: 'Account' })

beforeEach(() => {
  vi.clearAllMocks()
  auth.user = { id: 'me', is_instance_admin: false, organizations: [] }
  members.get.mockResolvedValue(PROFILE)
  admin.getUser.mockResolvedValue(ACCOUNT)
  signInMethods.mockResolvedValue({
    providers: [],
    password: { enabled: true, reset: 'email' },
  })
})

describe('for an organization admin', () => {
  it('shows the member and never asks for the account', async () => {
    renderPage(ORG_ADMIN)

    expect(
      await screen.findByRole('heading', { name: 'Ada' })
    ).toBeInTheDocument()
    expect(members.get).toHaveBeenCalledWith('org-1', 'u1')
    expect(screen.getByTestId('overview-tab')).toHaveTextContent('u1')
    expect(admin.getUser).not.toHaveBeenCalled()
    expect(
      screen.queryByRole('tab', { name: 'Account' })
    ).not.toBeInTheDocument()
  })

  it('links the teams the member is in', async () => {
    renderPage(ORG_ADMIN, '?tab=teams')
    expect(
      await screen.findByRole('link', { name: 'Engineering' })
    ).toHaveAttribute('href', '/organization/teams/t1')
  })

  it('names the teams without links for a caller who may not manage teams', async () => {
    renderPage(['org.member.role.update'], '?tab=teams')
    expect(await screen.findByText('Engineering')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Engineering' })).toBeNull()
  })

  it('opens Overview for ?tab=account, which is not theirs', async () => {
    renderPage(ORG_ADMIN, '?tab=account')
    expect(await screen.findByTestId('overview-tab')).toBeInTheDocument()
  })

  it('is not found for someone outside the organization', async () => {
    members.get.mockRejectedValue(notFound())
    renderPage(ORG_ADMIN)
    expect(
      await screen.findByRole('heading', { name: 'Page not found' })
    ).toBeInTheDocument()
  })

  it('shows a failed request as an error, not as not found', async () => {
    members.get.mockRejectedValue(new Error('down'))
    renderPage(ORG_ADMIN)
    expect(await screen.findByText('down')).toBeInTheDocument()
    expect(screen.queryByText('Page not found')).toBeNull()
  })
})

it('is not found, and asks the server nothing, for a plain member', async () => {
  renderPage([])
  expect(
    await screen.findByRole('heading', { name: 'Page not found' })
  ).toBeInTheDocument()
  expect(members.get).not.toHaveBeenCalled()
  expect(admin.getUser).not.toHaveBeenCalled()
})

describe('for an instance admin', () => {
  beforeEach(() => {
    auth.user = { id: 'me', is_instance_admin: true, organizations: [] }
  })

  it('adds the account beside the member', async () => {
    renderPage(ORG_ADMIN)
    expect(accountSection()).toBeNull()
    await userEvent.click(await screen.findByRole('tab', { name: 'Account' }))
    expect(accountSection()).toBeInTheDocument()
    // The Account tab has these with more choices.
    expect(screen.queryByRole('button', { name: /^Email a/ })).toBeNull()
  })

  it('shows only the account of someone outside the organization', async () => {
    members.get.mockRejectedValue(notFound())
    renderPage(ORG_ADMIN)
    await waitFor(() => {
      expect(accountSection()).toBeInTheDocument()
    })
    expect(
      screen.getByText('This person is not a member of Acme.')
    ).toBeInTheDocument()
    expect(screen.queryByRole('tab')).toBeNull()
  })

  it('shows only the account when they may not see members', async () => {
    renderPage([])
    await waitFor(() => {
      expect(accountSection()).toBeInTheDocument()
    })
    expect(members.get).not.toHaveBeenCalled()
    // Not asked, so nothing is claimed about the membership.
    expect(screen.queryByText(/is not a member of/)).toBeNull()
  })

  it('leaves the account out when the server refuses it', async () => {
    admin.getUser.mockRejectedValue(notFound())
    renderPage(ORG_ADMIN)
    expect(await screen.findByTestId('overview-tab')).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Account' })).toBeNull()
  })

  it('keeps the account usable when the member cannot be read', async () => {
    members.get.mockRejectedValue(new Error('member down'))
    renderPage(ORG_ADMIN)
    expect(await screen.findByText('member down')).toBeInTheDocument()
    expect(accountSection()).toBeInTheDocument()
    expect(screen.queryByText(/is not a member of/)).toBeNull()
  })

  it('is not found when there is neither', async () => {
    members.get.mockRejectedValue(notFound())
    admin.getUser.mockRejectedValue(notFound())
    renderPage(ORG_ADMIN)
    expect(
      await screen.findByRole('heading', { name: 'Page not found' })
    ).toBeInTheDocument()
  })
})

describe('emailed links', () => {
  it('emails a reset link after a confirmation', async () => {
    members.emailResetLink.mockResolvedValue({
      expires_at: '2026-12-26T10:00:00Z',
    })
    renderPage(ORG_ADMIN)
    await userEvent.click(
      await screen.findByRole('button', { name: 'Email a password reset link' })
    )
    expect(members.emailResetLink).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Send email' }))
    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith(
        expect.stringContaining('ada@example.com')
      )
    })
    expect(members.emailResetLink).toHaveBeenCalledWith('org-1', 'u1')
    expect(members.emailSetupLink).not.toHaveBeenCalled()
  })

  it('emails a setup link while the member cannot sign in yet', async () => {
    members.get.mockResolvedValue({ ...PROFILE, needs_setup: true })
    const refusal = new Error('A link was just sent')
    members.emailSetupLink.mockRejectedValue(refusal)
    renderPage(ORG_ADMIN)
    await userEvent.click(
      await screen.findByRole('button', { name: 'Email a setup link' })
    )
    await userEvent.click(screen.getByRole('button', { name: 'Send email' }))
    await waitFor(() => {
      expect(handleError).toHaveBeenCalledWith(refusal, expect.any(String))
    })
    expect(members.emailSetupLink).toHaveBeenCalledWith('org-1', 'u1')
  })

  it.each([
    [{ enabled: false, reset: 'email' }, /password sign-in/],
    [{ enabled: true, reset: 'admin' }, /no email provider/],
  ])('is off, saying why, when the instance has %o', async (password, why) => {
    signInMethods.mockResolvedValue({ providers: [], password })
    renderPage(ORG_ADMIN)
    expect(await screen.findByText(why)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^Email a/ })).toBeDisabled()
  })

  it('is not offered on your own page', async () => {
    auth.user = { id: 'u1', is_instance_admin: false, organizations: [] }
    renderPage(ORG_ADMIN)
    await screen.findByTestId('overview-tab')
    expect(screen.queryByRole('button', { name: /^Email a/ })).toBeNull()
  })
})
