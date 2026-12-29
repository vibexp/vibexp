import { render, screen } from '@testing-library/react'

import type { AccountLinkSettings } from '../../account/useAccountLinkSettings'
import { MemberLinkActions } from '../MemberLinkActions'
import type { OrganizationMemberProfile } from '../organizationMemberDetailService'

const mockSettings = vi.hoisted(() => vi.fn<() => AccountLinkSettings>())

vi.mock('../../account/useAccountLinkSettings', () => ({
  useAccountLinkSettings: () => mockSettings(),
}))

vi.mock('@/hooks/useErrorHandler', () => {
  const handleError = vi.fn()
  return { useErrorHandler: () => ({ handleError }) }
})

vi.mock('../organizationMemberDetailService', () => ({
  organizationMemberDetailService: {
    emailSetupLink: vi.fn(),
    emailResetLink: vi.fn(),
  },
}))

const profile = {
  member: { user_id: 'u-1', email: 'ana@acme.test' },
  needs_setup: true,
} as unknown as OrganizationMemberProfile

const PASSWORD_OFF =
  'Links need password sign-in, which is switched off on this instance.'
const NO_EMAIL =
  'Links are sent by email, and this instance has no email provider.'

// Pins each branch of the disabled reason (#2022).
describe('MemberLinkActions disabled reason', () => {
  it('names switched-off password sign-in first', () => {
    mockSettings.mockReturnValue({ passwordLogin: false, emailLinks: false })
    render(<MemberLinkActions organizationId="org-1" profile={profile} />)
    expect(screen.getByText(PASSWORD_OFF)).toBeInTheDocument()
    expect(screen.queryByText(NO_EMAIL)).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /email a setup link/i })
    ).toBeDisabled()
  })

  it('names the missing email provider when password sign-in is on', () => {
    mockSettings.mockReturnValue({ passwordLogin: true, emailLinks: false })
    render(<MemberLinkActions organizationId="org-1" profile={profile} />)
    expect(screen.getByText(NO_EMAIL)).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /email a setup link/i })
    ).toBeDisabled()
  })

  it('says nothing and enables the action while nothing known blocks it', () => {
    mockSettings.mockReturnValue({ passwordLogin: null, emailLinks: null })
    render(<MemberLinkActions organizationId="org-1" profile={profile} />)
    expect(screen.queryByText(PASSWORD_OFF)).not.toBeInTheDocument()
    expect(screen.queryByText(NO_EMAIL)).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /email a setup link/i })
    ).toBeEnabled()
  })
})
