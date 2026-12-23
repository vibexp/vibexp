/**
 * NoOrganizationPage (#1748): pending invitations with accept/decline, sign
 * out, and the admin portal link for instance admins only. Accepting loads the
 * workspace afresh, so /auth/me and the gate's check run again.
 */
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router'

import { STORAGE_KEYS } from '@/constants/storageKeys'
import { sessionStore } from '@/utils/storage'

import { NoOrganizationPage } from '../NoOrganizationPage'

const {
  mockUseAuth,
  mockTeamService,
  mockHandleError,
  mockToast,
  mockRedirect,
} = vi.hoisted(() => ({
  mockUseAuth: vi.fn(),
  mockTeamService: {
    getPendingInvitations: vi.fn(),
    acceptInvitation: vi.fn(),
    rejectInvitation: vi.fn(),
  },
  mockHandleError: vi.fn(),
  mockToast: { success: vi.fn(), info: vi.fn(), error: vi.fn() },
  mockRedirect: vi.fn(),
}))
vi.mock('@/contexts/useAuth', () => ({ useAuth: () => mockUseAuth() }))
vi.mock('@/services/teamService', () => ({ teamService: mockTeamService }))
vi.mock('@/hooks/useErrorHandler', () => ({
  useErrorHandler: () => ({ handleError: mockHandleError }),
}))
vi.mock('@/lib/toast', () => ({ toast: mockToast }))
vi.mock('@/utils/navigation', () => ({ hardRedirect: mockRedirect }))
vi.mock('@/features/site-info/PublicPageBrand', () => ({
  PublicPageBrand: () => null,
}))

const invitation = {
  id: 'inv-1',
  token: 'tok-1',
  team_id: '',
  team_name: 'Acme',
  organization_id: 'o1',
  organization_name: 'Acme',
  invitee_email: 'me@example.com',
  role: 'member',
  status: 'pending',
  created_at: '2026-12-01T10:00:00Z',
  expires_at: '2026-12-31T10:00:00Z',
  invited_by: { id: 'u2', name: 'Ada', email: 'ada@example.com' },
}

function setup({ admin = false, invitations = [invitation] } = {}) {
  const auth = {
    user: { id: 'u1', email: 'me@example.com', is_instance_admin: admin },
    logout: vi.fn(),
  }
  mockUseAuth.mockReturnValue(auth)
  mockTeamService.getPendingInvitations.mockResolvedValue(invitations)
  render(
    <MemoryRouter initialEntries={['/prompts']}>
      <Routes>
        <Route path="/" element={<div>workspace home</div>} />
        <Route path="/admin" element={<div>admin portal</div>} />
        <Route path="*" element={<NoOrganizationPage />} />
      </Routes>
    </MemoryRouter>
  )
  return auth
}

afterEach(() => {
  vi.clearAllMocks()
  sessionStore.remove(STORAGE_KEYS.INVITATION_JUST_ACCEPTED)
})

it('explains the state and lists the pending invitations', async () => {
  setup()

  expect(
    screen.getByText('You are not a member of any organization')
  ).toBeInTheDocument()
  expect(screen.getByText(/signed in as me@example.com/)).toBeInTheDocument()
  expect(await screen.findByText('Acme')).toBeInTheDocument()
})

it('accepting hands the joined team over and loads the workspace afresh', async () => {
  setup()
  mockTeamService.acceptInvitation.mockResolvedValue({
    message: 'ok',
    team_id: 't1',
    team_name: 'Platform',
  })

  fireEvent.click(await screen.findByRole('button', { name: /Accept/ }))

  await waitFor(() => {
    expect(mockRedirect).toHaveBeenCalledWith('/teams/t1')
  })
  expect(mockTeamService.acceptInvitation).toHaveBeenCalledWith('tok-1')
  expect(sessionStore.getJSON(STORAGE_KEYS.INVITATION_JUST_ACCEPTED)).toEqual({
    team_id: 't1',
    team_name: 'Platform',
  })
})

it('an organization invitation with no team lands on the workspace', async () => {
  setup()
  mockTeamService.acceptInvitation.mockResolvedValue({
    message: 'ok',
    team_id: '',
    team_name: 'Acme',
  })

  fireEvent.click(await screen.findByRole('button', { name: /Accept/ }))

  await waitFor(() => {
    expect(mockRedirect).toHaveBeenCalledWith('/')
  })
  expect(sessionStore.getJSON(STORAGE_KEYS.INVITATION_JUST_ACCEPTED)).toBeNull()
})

it('a failed accept says why and stays on the page', async () => {
  setup()
  mockTeamService.acceptInvitation.mockRejectedValue(new Error('network'))

  fireEvent.click(await screen.findByRole('button', { name: /Accept/ }))

  await waitFor(() => {
    expect(mockToast.error).toHaveBeenCalledTimes(1)
  })
  expect(mockRedirect).not.toHaveBeenCalled()
  expect(
    screen.getByText('You are not a member of any organization')
  ).toBeInTheDocument()
})

it('declining removes the invitation', async () => {
  setup()
  mockTeamService.rejectInvitation.mockResolvedValue(undefined)

  fireEvent.click(await screen.findByRole('button', { name: /Decline/ }))

  expect(
    await screen.findByText('You have no pending invitations.')
  ).toBeInTheDocument()
  expect(mockTeamService.rejectInvitation).toHaveBeenCalledWith('tok-1')
})

it('shows the admin portal link to an instance admin only', async () => {
  setup({ admin: true, invitations: [] })
  expect(
    await screen.findByRole('link', { name: /Admin portal/ })
  ).toHaveAttribute('href', '/admin')
})

it('hides the admin portal link from everyone else, and signs out', async () => {
  const auth = setup({ invitations: [] })
  expect(
    await screen.findByText('You have no pending invitations.')
  ).toBeInTheDocument()
  expect(
    screen.queryByRole('link', { name: /Admin portal/ })
  ).not.toBeInTheDocument()

  fireEvent.click(screen.getByRole('button', { name: /Sign out/ }))
  expect(auth.logout).toHaveBeenCalledTimes(1)
})

it('reports a failure to load the invitations', async () => {
  const failure = new Error('down')
  mockUseAuth.mockReturnValue({
    user: { id: 'u1', email: 'me@example.com', is_instance_admin: false },
    logout: vi.fn(),
  })
  mockTeamService.getPendingInvitations.mockRejectedValue(failure)
  render(
    <MemoryRouter>
      <NoOrganizationPage />
    </MemoryRouter>
  )

  await waitFor(() => {
    expect(mockHandleError).toHaveBeenCalledWith(
      failure,
      'Failed to load your invitations'
    )
  })
  expect(
    screen.getByText('You have no pending invitations.')
  ).toBeInTheDocument()
})
