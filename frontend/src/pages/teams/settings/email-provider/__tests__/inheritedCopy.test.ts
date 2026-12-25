import { describe, expect, it } from 'vitest'

import type { EmailProviderView } from '@/services/emailProviderApi'

import { inheritedCopy, revertMessage } from '../inheritedCopy'

const texts = { inheriting: 'TEXT_INHERITING', none: 'TEXT_NONE' }

const view = (
  overrides: Partial<EmailProviderView> = {}
): EmailProviderView => ({
  configured: false,
  source: 'instance',
  effective_from_address: 'noreply@instance.test',
  provider_type: null,
  has_credential: false,
  team_override_allowed: true,
  organization_defaults: null,
  ...overrides,
})

describe('inheritedCopy', () => {
  it("names the organization's provider, whatever the override setting", () => {
    for (const team_override_allowed of [true, false]) {
      expect(
        inheritedCopy(
          view({ source: 'organization', team_override_allowed }),
          texts
        )
      ).toEqual({
        title: "Using the organization's provider",
        description:
          "This team's mail is sent by the email provider of its organization.",
      })
    }
  })

  it('says no level has a provider when nothing sends', () => {
    expect(inheritedCopy(view({ effective_from_address: '' }), texts)).toEqual({
      title: 'No email provider',
      description: 'TEXT_NONE',
    })
  })

  it('blames the organization when nothing sends and teams may not override', () => {
    expect(
      inheritedCopy(
        view({ effective_from_address: '', team_override_allowed: false }),
        texts
      )
    ).toEqual({
      title: 'No email provider',
      description: 'Your organization has no email provider.',
    })
  })

  it('uses the instance default copy when the instance sends', () => {
    expect(inheritedCopy(view(), texts)).toEqual({
      title: 'Using the instance default',
      description: 'TEXT_INHERITING',
    })
  })

  it('names the instance operator when teams may not override', () => {
    expect(
      inheritedCopy(view({ team_override_allowed: false }), texts)
    ).toEqual({
      title: 'Using the instance default',
      description:
        "This team's mail is sent by the provider the instance operator configured.",
    })
  })
})

describe('revertMessage', () => {
  it("names the organization's provider when the organization has one", () => {
    expect(
      revertMessage(
        view({
          organization_defaults: {
            from_address: 'hello@acme.test',
            from_name: null,
            reply_to: null,
          },
        })
      )
    ).toBe("Reverted to the organization's provider")
  })

  it('names the instance default when the organization has none', () => {
    expect(revertMessage(view())).toBe('Reverted to the instance default')
  })

  it('names the instance default before a provider has loaded', () => {
    expect(revertMessage(null)).toBe('Reverted to the instance default')
  })

  it('says the provider was removed when teams may not override', () => {
    expect(revertMessage(view({ team_override_allowed: false }))).toBe(
      'Provider removed'
    )
  })
})
