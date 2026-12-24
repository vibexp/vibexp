import { render } from '@testing-library/react'
import { MemoryRouter } from 'react-router'

import { STORAGE_KEYS } from '@/constants/storageKeys'

// ---------------------------------------------------------------------------
// Mocks
// ---------------------------------------------------------------------------

const mockNavigate = vi.hoisted(() => vi.fn())
let mockPathname = '/'

vi.mock('react-router', async () => {
  const actual =
    await vi.importActual<typeof import('react-router')>('react-router')
  return {
    ...actual,
    useNavigate: () => mockNavigate,
    useLocation: () => ({
      pathname: mockPathname,
      search: '',
      hash: '',
      state: null,
      key: 'test',
    }),
  }
})

// ---------------------------------------------------------------------------
// Imports after mocks
// ---------------------------------------------------------------------------

import { ReturnToResumeAfterAuth } from './ReturnToResumeAfterAuth'

const renderHere = () =>
  render(
    <MemoryRouter>
      <ReturnToResumeAfterAuth />
    </MemoryRouter>
  )

describe('ReturnToResumeAfterAuth', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    window.sessionStorage.clear()
    mockPathname = '/'
  })

  it('does nothing when no return_to is stashed', () => {
    renderHere()
    expect(mockNavigate).not.toHaveBeenCalled()
  })

  it('navigates to the stashed return_to and clears it', () => {
    window.sessionStorage.setItem(
      STORAGE_KEYS.RETURN_TO,
      '/oauth/consent?login=abc'
    )

    renderHere()

    expect(mockNavigate).toHaveBeenCalledWith('/oauth/consent?login=abc', {
      replace: true,
    })
    // Single-use: consumed.
    expect(window.sessionStorage.getItem(STORAGE_KEYS.RETURN_TO)).toBeNull()
  })

  it('does nothing when return_to is "/"', () => {
    window.sessionStorage.setItem(STORAGE_KEYS.RETURN_TO, '/')

    renderHere()

    expect(mockNavigate).not.toHaveBeenCalled()
  })

  it('drops the address of an abandoned login on a page opened since', () => {
    mockPathname = '/memories/b'
    window.sessionStorage.setItem(
      STORAGE_KEYS.RETURN_TO,
      '/oauth/consent?login=abc'
    )

    renderHere()

    expect(mockNavigate).not.toHaveBeenCalled()
    expect(window.sessionStorage.getItem(STORAGE_KEYS.RETURN_TO)).toBeNull()
  })

  it('ignores an unsafe stashed value (open-redirect guard)', () => {
    window.sessionStorage.setItem(STORAGE_KEYS.RETURN_TO, '//evil.com')

    renderHere()

    expect(mockNavigate).not.toHaveBeenCalled()
  })
})
