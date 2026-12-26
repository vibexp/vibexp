/**
 * "New user" on the members page (#1443, moved by #1777), and who gets it and
 * the links to a member's page.
 */
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import type { AdminUserCreated } from '@/services/adminService'
import { ApiError } from '@/types/errors'

const mockNavigate = vi.hoisted(() => vi.fn())
vi.mock('react-router', async () => ({
  ...(await vi.importActual<typeof import('react-router')>('react-router')),
  useNavigate: () => mockNavigate,
}))
const createUser = vi.hoisted(() => vi.fn())
vi.mock('@/services/adminService', () => ({ adminService: { createUser } }))
const listTeams = vi.hoisted(() => vi.fn())
vi.mock('../organizationTeamsService', () => ({
  organizationTeamsService: { list: listTeams },
}))
const listMembers = vi.hoisted(() => vi.fn())
vi.mock('../organizationMembersService', async importActual => ({
  ...(await importActual<typeof import('../organizationMembersService')>()),
  organizationMembersService: { listMembers, listTeams: vi.fn() },
}))
const auth = vi.hoisted(() => ({ user: {} }))
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ ...auth, refreshUser: vi.fn() }),
}))
vi.mock('@/hooks/useErrorHandler', () => ({
  useErrorHandler: () => ({ handleError: vi.fn() }),
}))

import { OrganizationMembers } from '../OrganizationMembers'
import { ME, member, memberList, organization } from './fixtures'

function signIn(isInstanceAdmin: boolean) {
  auth.user = { id: ME, organizations: [], is_instance_admin: isInstanceAdmin }
}

function renderPage(permissions: CurrentUserOrganization['permissions'] = []) {
  render(
    <MemoryRouter>
      <OrganizationMembers
        // The role must grant nothing by itself.
        organization={organization({ role: 'owner', permissions })}
      />
    </MemoryRouter>
  )
}

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn()
})

beforeEach(() => {
  vi.clearAllMocks()
  signIn(true)
  listMembers.mockResolvedValue(memberList([member()]))
})

describe('who gets what', () => {
  it.each([
    ['an instance admin', true, [], true, true],
    ['an organization admin', false, ['org.member.role.update'], false, true],
    ['a plain member', false, [], false, false],
  ] as const)(
    '%s',
    async (_name, isInstanceAdmin, permissions, newUser, link) => {
      signIn(isInstanceAdmin)
      renderPage([...permissions])
      await screen.findByText('Ada')

      expect(screen.queryByRole('button', { name: /New user/ }) !== null).toBe(
        newUser
      )
      expect(
        screen.queryByRole('link', { name: 'Ada' })?.getAttribute('href') ??
          null
      ).toBe(link ? '/organization/members/user-ada' : null)
    }
  )
})

describe('creating a user', () => {
  const created: AdminUserCreated = {
    id: 'new-1',
    email: 'new.user@example.com',
    name: 'New User',
    idp_provider: null,
    status: 'active',
    created_at: '2026-07-25T00:00:00Z',
    organizations: [],
    sign_in_methods: [],
    has_password: false,
    password_disabled: false,
    pending_setup: true,
    setup: { delivery: 'email', expires_at: '2026-08-01T00:00:00Z' },
  }

  const openDialog = async () => {
    await userEvent.click(screen.getByRole('button', { name: /New user/ }))
    return screen.findByRole('dialog')
  }

  it('creates the account and opens it', async () => {
    createUser.mockResolvedValue(created)
    renderPage(['org.team.manage'])
    await screen.findByText('Ada')

    await openDialog()
    await userEvent.type(screen.getByLabelText('Email'), 'new.user@example.com')
    await userEvent.type(screen.getByLabelText('Name (optional)'), 'New User')
    await userEvent.click(screen.getByRole('button', { name: 'Create user' }))

    await waitFor(() => {
      expect(createUser).toHaveBeenCalledWith({
        email: 'new.user@example.com',
        name: 'New User',
      })
    })
    // The dialog says how the person gets in, then opens the user on request.
    const outcome = await screen.findByTestId('user-created')
    expect(outcome).toHaveTextContent('Setup link emailed')
    expect(outcome).toHaveTextContent('emailed to new.user@example.com')
    expect(mockNavigate).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Open user' }))
    expect(mockNavigate).toHaveBeenCalledWith(
      '/organization/members/new-1?tab=account'
    )
  })

  it('omits the provider when none is chosen', async () => {
    createUser.mockResolvedValue(created)
    renderPage(['org.team.manage'])
    await screen.findByText('Ada')

    await openDialog()
    await userEvent.type(screen.getByLabelText('Email'), 'a@example.com')
    await userEvent.type(screen.getByLabelText('Name (optional)'), 'A')
    await userEvent.click(screen.getByRole('button', { name: 'Create user' }))

    await waitFor(() => {
      expect(createUser).toHaveBeenCalled()
    })
    // Absent rather than an empty string: the field is optional and the API
    // records whatever it is given verbatim.
    expect(createUser.mock.calls[0][0]).not.toHaveProperty('idp_provider')
  })

  it('includes the provider when one is chosen', async () => {
    createUser.mockResolvedValue(created)
    renderPage(['org.team.manage'])
    await screen.findByText('Ada')

    await openDialog()
    await userEvent.type(screen.getByLabelText('Email'), 'a@example.com')
    await userEvent.type(screen.getByLabelText('Name (optional)'), 'A')
    await userEvent.type(
      screen.getByLabelText('Expected identity provider (optional)'),
      'oidc'
    )
    await userEvent.click(screen.getByRole('button', { name: 'Create user' }))

    await waitFor(() => {
      expect(createUser).toHaveBeenCalledWith(
        expect.objectContaining({ idp_provider: 'oidc' })
      )
    })
  })

  it('needs only an email; the name is optional and not sent when empty', async () => {
    createUser.mockResolvedValue(created)
    renderPage(['org.team.manage'])
    await screen.findByText('Ada')
    await openDialog()

    expect(screen.getByRole('button', { name: 'Create user' })).toBeDisabled()
    await userEvent.type(screen.getByLabelText('Email'), 'a@example.com')
    expect(screen.getByRole('button', { name: 'Create user' })).toBeEnabled()
    await userEvent.click(screen.getByRole('button', { name: 'Create user' }))

    await waitFor(() => {
      expect(createUser).toHaveBeenCalledWith({
        email: 'a@example.com',
      })
    })
  })

  it('shows a link to hand over once, and drops it when the dialog closes', async () => {
    createUser.mockResolvedValue({
      ...created,
      setup: {
        delivery: 'link',
        link_url: 'http://localhost/account/setup#token=secret-1',
        expires_at: '2026-08-01T00:00:00Z',
      },
    })
    renderPage(['org.team.manage'])
    await screen.findByText('Ada')
    await openDialog()
    await userEvent.type(screen.getByLabelText('Email'), 'new.user@example.com')
    await userEvent.click(screen.getByRole('button', { name: 'Create user' }))

    expect(await screen.findByTestId('link-reveal-value')).toHaveTextContent(
      'http://localhost/account/setup#token=secret-1'
    )
    expect(screen.getByTestId('link-reveal')).toHaveTextContent(
      'will not be shown again'
    )
    await userEvent.click(screen.getByRole('button', { name: 'Done' }))
    await openDialog()
    expect(screen.queryByText(/secret-1/)).not.toBeInTheDocument()
    expect(screen.getByLabelText('Email')).toHaveValue('')
  })

  it('sends the chosen teams with their roles, and keeps a refusal on its own team', async () => {
    listTeams.mockResolvedValue({
      teams: [
        { id: 't-a', name: 'Alpha', slug: 'a' },
        { id: 't-b', name: 'Beta', slug: 'b' },
        { id: 't-c', name: 'Gamma', slug: 'c' },
      ],
      page: 1,
      total_pages: 1,
    })
    createUser.mockRejectedValueOnce(
      new ApiError({
        type: 'about:blank',
        title: 'Validation Failed',
        status: 400,
        detail: 'Invalid',
        code: 'VALIDATION_FAILED',
        request_id: 'r',
        timestamp: '2026-10-14T00:00:00Z',
        validation_errors: [
          {
            field: 'teams[1]',
            message: 'Beta cannot be used',
            code: 'team_invalid',
          },
        ],
      })
    )
    renderPage(['org.team.manage'])
    await screen.findByText('Ada')
    await openDialog()
    await userEvent.type(screen.getByLabelText('Email'), 'new.user@example.com')
    for (const name of ['Alpha', 'Beta', 'Gamma']) {
      await userEvent.click(screen.getByRole('button', { name: 'Add a team' }))
      await userEvent.click(await screen.findByRole('option', { name }))
    }
    await userEvent.click(
      within(
        screen.getByRole('radiogroup', { name: 'Role in Gamma' })
      ).getByRole('radio', { name: 'Admin' })
    )
    await userEvent.click(screen.getByRole('button', { name: 'Create user' }))

    await waitFor(() => {
      expect(createUser).toHaveBeenCalledWith({
        email: 'new.user@example.com',
        teams: [
          { team_id: 't-a', role: 'member' },
          { team_id: 't-b', role: 'member' },
          { team_id: 't-c', role: 'admin' },
        ],
      })
    })
    expect(await screen.findByText('Beta cannot be used')).toBeVisible()
    expect(
      screen.getByText('Some teams cannot be used. Nothing was created.')
    ).toBeVisible()

    // Removing ANOTHER row keeps the message on Beta.
    await userEvent.click(screen.getByRole('button', { name: 'Remove Alpha' }))
    const rows = within(screen.getByTestId('team-assignments')).getAllByRole(
      'listitem'
    )
    expect(rows[0]).toHaveTextContent('Beta')
    expect(rows[0]).toHaveTextContent('Beta cannot be used')
    expect(rows[1]).not.toHaveTextContent('cannot be used')
  })

  it.each([
    ['password_login_disabled', 'Password sign-in is switched off'],
    ['root_admin_link_refused', 'root admin'],
    ['email_failed', 'could not be sent'],
    ['setup_failed', 'could not be made'],
  ])('explains why there is no link (%s)', async (reason, text) => {
    createUser.mockResolvedValue({
      ...created,
      setup: {
        delivery: 'none',
        reason: reason as AdminUserCreated['setup']['reason'],
      },
    })
    renderPage(['org.team.manage'])
    await screen.findByText('Ada')
    await openDialog()
    await userEvent.type(screen.getByLabelText('Email'), 'new.user@example.com')
    await userEvent.click(screen.getByRole('button', { name: 'Create user' }))

    const setup = await screen.findByTestId('user-created-setup')
    expect(setup).toHaveTextContent('No setup link')
    expect(setup).toHaveTextContent(text)
  })

  it('shows a duplicate-email failure inline and keeps the form open', async () => {
    createUser.mockRejectedValue(
      new Error('a user with that email already exists')
    )
    renderPage(['org.team.manage'])
    await screen.findByText('Ada')

    await openDialog()
    await userEvent.type(screen.getByLabelText('Email'), 'ada@example.com')
    await userEvent.type(screen.getByLabelText('Name (optional)'), 'Ada')
    await userEvent.click(screen.getByRole('button', { name: 'Create user' }))

    expect(
      await screen.findByText('a user with that email already exists')
    ).toBeInTheDocument()
    // The email is the thing to correct, so the form stays put.
    expect(screen.getByLabelText('Email')).toBeInTheDocument()
    expect(mockNavigate).not.toHaveBeenCalled()
  })

  it('does not carry a failed attempt into the next one', async () => {
    createUser.mockRejectedValue(new Error('boom'))
    renderPage(['org.team.manage'])
    await screen.findByText('Ada')
    await openDialog()
    await userEvent.type(screen.getByLabelText('Email'), 'a@example.com')
    await userEvent.type(screen.getByLabelText('Name (optional)'), 'A')
    await userEvent.click(screen.getByRole('button', { name: 'Create user' }))
    await screen.findByText('boom')

    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await openDialog()

    expect(screen.getByLabelText('Email')).toHaveValue('')
    expect(screen.queryByText('boom')).not.toBeInTheDocument()
  })
})
