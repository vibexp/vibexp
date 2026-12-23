/**
 * RequireOrganization (#1748): the workspace only for a user with an
 * organization; the holding page for one with none, confirmed by
 * GET /api/v1/organizations because /auth/me reports [] on a failed lookup
 * too (#1736); an error with a retry, never the holding page, when the
 * confirmation fails.
 */
import { fireEvent, render, screen, waitFor } from '@testing-library/react'

import { RequireOrganization } from '../RequireOrganization'

const { mockUseAuth, mockList } = vi.hoisted(() => ({
  mockUseAuth: vi.fn(),
  mockList: vi.fn(),
}))
vi.mock('@/contexts/useAuth', () => ({ useAuth: () => mockUseAuth() }))
vi.mock('../organizations', () => ({ listMyOrganizations: () => mockList() }))
vi.mock('../NoOrganizationPage', () => ({
  NoOrganizationPage: () => <div>holding page</div>,
}))

const org = { id: 'o1', name: 'Acme', slug: 'acme', role: 'member' }

function renderGate() {
  return render(
    <RequireOrganization>
      <div>workspace</div>
    </RequireOrganization>
  )
}

afterEach(() => {
  vi.clearAllMocks()
})

it('renders the workspace for a member without asking again', () => {
  mockUseAuth.mockReturnValue({ user: { id: 'u1', organizations: [org] } })
  renderGate()

  expect(screen.getByText('workspace')).toBeInTheDocument()
  expect(mockList).not.toHaveBeenCalled()
})

it('shows the holding page, and no workspace, once an empty list is confirmed', async () => {
  mockUseAuth.mockReturnValue({ user: { id: 'u1', organizations: [] } })
  mockList.mockResolvedValue([])
  renderGate()

  expect(screen.getByText('Loading…')).toBeInTheDocument()
  expect(await screen.findByText('holding page')).toBeInTheDocument()
  expect(screen.queryByText('workspace')).not.toBeInTheDocument()
  expect(mockList).toHaveBeenCalledTimes(1)
})

it('lets the user through when the confirmation finds an organization', async () => {
  mockUseAuth.mockReturnValue({ user: { id: 'u1', organizations: [] } })
  mockList.mockResolvedValue([org])
  renderGate()

  expect(await screen.findByText('workspace')).toBeInTheDocument()
  expect(screen.queryByText('holding page')).not.toBeInTheDocument()
})

it('shows an error, not the holding page, when the confirmation fails, and retries', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
  mockUseAuth.mockReturnValue({ user: { id: 'u1', organizations: [] } })
  mockList.mockRejectedValueOnce(new Error('db down')).mockResolvedValueOnce([])
  renderGate()

  expect(
    await screen.findByText('We could not load your organizations.')
  ).toBeInTheDocument()
  expect(screen.queryByText('holding page')).not.toBeInTheDocument()
  expect(screen.queryByText('workspace')).not.toBeInTheDocument()

  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))

  expect(await screen.findByText('holding page')).toBeInTheDocument()
  await waitFor(() => {
    expect(mockList).toHaveBeenCalledTimes(2)
  })
})

it('leaves a signed-out state to the auth gate', () => {
  mockUseAuth.mockReturnValue({ user: null })
  renderGate()

  expect(screen.getByText('workspace')).toBeInTheDocument()
  expect(mockList).not.toHaveBeenCalled()
})
