import { render, screen } from '@testing-library/react'

import type { EmailProviderView } from '@/services/emailProviderApi'

import { type EmailProviderTexts, StatusCard } from '../EmailProviderStatus'

const texts: EmailProviderTexts = {
  description: 'description',
  inheriting: 'inheriting',
  configureHint: 'configure',
  none: 'none',
  ownTitle: 'Team provider',
  failureConsequence: 'failure',
  revertDescription: inherited => `revert to ${inherited}`,
}

const healthy = (
  overrides: Partial<EmailProviderView> = {}
): EmailProviderView => ({
  configured: true,
  source: 'team',
  effective_from_address: 'hello@acme.test',
  provider_type: 'mailgun',
  has_credential: true,
  from_address: 'hello@acme.test',
  from_name: 'Acme Team',
  is_healthy: true,
  last_success_at: '2026-07-20T10:00:00Z',
  ...overrides,
})

// Pins each branch of the healthy card's description (#2022).
describe('StatusCard healthy own provider description', () => {
  it('mentions an earlier failure the provider recovered from', () => {
    render(
      <StatusCard
        provider={healthy({ last_error: 'connection refused' })}
        ownSource="team"
        canEdit
        readOnlyLegacy
        texts={texts}
      />
    )
    expect(
      screen.getByText(
        'An earlier send failed (connection refused), but the provider has since recovered.'
      )
    ).toBeInTheDocument()
  })

  it('says status updates automatically on a read-only legacy provider', () => {
    render(
      <StatusCard
        provider={healthy()}
        ownSource="team"
        canEdit
        readOnlyLegacy
        texts={texts}
      />
    )
    expect(
      screen.getByText(
        'Delivery status is updated automatically when mail is sent.'
      )
    ).toBeInTheDocument()
  })

  it('points at the test email otherwise', () => {
    render(
      <StatusCard provider={healthy()} ownSource="team" canEdit texts={texts} />
    )
    expect(
      screen.getByText('Use “Send test email” below to confirm delivery works.')
    ).toBeInTheDocument()
  })
})
