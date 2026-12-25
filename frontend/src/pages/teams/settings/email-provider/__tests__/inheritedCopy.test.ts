import { describe, expect, it } from 'vitest'

import type { EmailProviderView } from '@/services/emailProviderApi'

import { inheritedCopy } from '../inheritedCopy'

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
