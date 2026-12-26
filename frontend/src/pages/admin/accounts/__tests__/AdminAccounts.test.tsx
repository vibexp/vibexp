import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { adminService, type AdminUserDetail } from '@/services/adminService'
import { ApiError } from '@/types/errors'

import { AdminAccounts } from '../AdminAccounts'

vi.mock('@/services/adminService', () => ({
  adminService: {
    lookupUser: vi.fn(),
    getUser: vi.fn(),
    updateUser: vi.fn(),
    suspendUser: vi.fn(),
    reactivateUser: vi.fn(),
    deleteUser: vi.fn(),
  },
}))

vi.mock('@/pages/organization/account/AccountSection', () => ({
  AccountSection: ({
    user,
    onRefresh,
    onDeleted,
  }: {
    user: AdminUserDetail
    onRefresh: () => void
    onDeleted: () => void
  }) => (
    <div data-testid="mock-account-section">
      <span>Account actions for {user.email}</span>
      <button type="button" onClick={onRefresh}>
        Trigger refresh
      </button>
      <button type="button" onClick={onDeleted}>
        Trigger deleted
      </button>
    </div>
  ),
}))

const mockAdminService = vi.mocked(adminService)

const sampleUser: AdminUserDetail = {
  id: 'u-1',
  email: 'ada@example.com',
  name: 'Ada Lovelace',
  idp_provider: 'google',
  status: 'active',
  created_at: '2026-01-01T00:00:00Z',
  organizations: [
    { id: 'org-1', name: 'Acme Corp' },
    { id: 'org-2', name: 'Beta Labs' },
  ],
  sign_in_methods: ['google'],
  has_password: false,
  password_disabled: false,
  pending_setup: false,
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('AdminAccounts', () => {
  it('looks up an account by exact email and shows its organizations and account actions', async () => {
    const user = userEvent.setup()
    mockAdminService.lookupUser.mockResolvedValue(sampleUser)

    render(<AdminAccounts />)

    await user.type(
      screen.getByLabelText('Email address'),
      '  ada@example.com  '
    )
    await user.click(screen.getByRole('button', { name: /look up/i }))

    expect(mockAdminService.lookupUser).toHaveBeenCalledWith('ada@example.com')

    const result = await screen.findByTestId('admin-account-result')
    expect(within(result).getByText('Ada Lovelace')).toBeInTheDocument()
    expect(within(result).getByText('ada@example.com')).toBeInTheDocument()

    const orgs = within(result).getByTestId('admin-account-organizations')
    expect(within(orgs).getByText('Acme Corp')).toBeInTheDocument()
    expect(within(orgs).getByText('Beta Labs')).toBeInTheDocument()

    expect(
      within(result).getByTestId('mock-account-section')
    ).toHaveTextContent('Account actions for ada@example.com')

    // Deleting clears the displayed account
    await user.click(screen.getByRole('button', { name: 'Trigger deleted' }))
    expect(screen.queryByTestId('admin-account-result')).toBeNull()
  })

  it('shows a not-found notice when no account matches the email', async () => {
    const user = userEvent.setup()
    mockAdminService.lookupUser.mockRejectedValue(
      new ApiError({
        type: 'about:blank',
        title: 'Not Found',
        status: 404,
        detail: 'Account not found',
        code: 'RESOURCE_NOT_FOUND',
        request_id: 'req-1',
        timestamp: '2026-01-01T00:00:00Z',
      })
    )

    render(<AdminAccounts />)

    await user.type(
      screen.getByLabelText('Email address'),
      'nobody@example.com'
    )
    await user.click(screen.getByRole('button', { name: /look up/i }))

    expect(
      await screen.findByTestId('admin-account-not-found')
    ).toHaveTextContent(/no account matches that exact email address/i)
    expect(screen.queryByTestId('admin-account-result')).toBeNull()
  })

  it('refreshes the account, handles empty organizations, and surfaces server errors', async () => {
    const user = userEvent.setup()
    mockAdminService.lookupUser.mockResolvedValueOnce({
      ...sampleUser,
      organizations: [],
    })
    mockAdminService.getUser.mockResolvedValueOnce({
      ...sampleUser,
      name: 'Ada Updated',
    })

    render(<AdminAccounts />)
    await user.type(screen.getByLabelText('Email address'), 'ada@example.com')
    await user.click(screen.getByRole('button', { name: /look up/i }))

    const result = await screen.findByTestId('admin-account-result')
    expect(within(result).getByText('None')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Trigger refresh' }))
    expect(await screen.findByText('Ada Updated')).toBeInTheDocument()

    // Non-404 error
    mockAdminService.lookupUser.mockRejectedValueOnce(new Error('server error'))
    await user.click(screen.getByRole('button', { name: /look up/i }))
    expect(await screen.findByText('server error')).toBeInTheDocument()
  })
})
