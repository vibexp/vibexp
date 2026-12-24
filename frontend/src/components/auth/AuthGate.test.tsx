import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { AuthGate } from './AuthGate'

const mockAuth = vi.hoisted(() => ({
  isAuthenticated: false,
  isLoading: false,
}))

vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => mockAuth,
}))
vi.mock('@/components/auth/SignInPage', () => ({
  SignInPage: ({ returnTo }: { returnTo?: string }) => (
    <p>sign in, then {returnTo}</p>
  ),
}))

function renderGate(address = '/') {
  return render(
    <MemoryRouter initialEntries={[address]}>
      <AuthGate>
        <p>signed-in content</p>
      </AuthGate>
    </MemoryRouter>
  )
}

beforeEach(() => {
  mockAuth.isAuthenticated = false
  mockAuth.isLoading = false
})

describe('AuthGate', () => {
  it('shows a loading line while the session is checked', () => {
    mockAuth.isLoading = true
    renderGate()
    expect(screen.getByText('Loading…')).toBeInTheDocument()
    expect(screen.queryByText('signed-in content')).toBeNull()
  })

  it('shows the sign-in page without a session', () => {
    renderGate()
    expect(screen.getByText('sign in, then /')).toBeInTheDocument()
    expect(screen.queryByText('signed-in content')).toBeNull()
  })

  it('leads back to the opened page, query string included', () => {
    const address =
      '/teams/t1/settings/integrations/github?installation_id=7&code=c&state=s'
    renderGate(address)
    expect(screen.getByText(`sign in, then ${address}`)).toBeInTheDocument()
  })

  it('renders its children for a signed-in user', () => {
    mockAuth.isAuthenticated = true
    renderGate()
    expect(screen.getByText('signed-in content')).toBeInTheDocument()
  })
})
