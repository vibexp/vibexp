import { canOverride } from '@/lib/settingInheritance'
import type { EmailProviderView } from '@/services/emailProviderApi'

import type { EmailProviderTexts } from './EmailProviderStatus'

/** The status card's title and description while the team has no own provider. */
export interface InheritedCopy {
  title: string
  description: string
}

/**
 * Which copy the inherited status card shows: the organization's provider, no
 * provider at any level, or the instance default. Kept pure (and out of the
 * component file, for react-refresh) so each branch is pinned by a unit test.
 */
export function inheritedCopy(
  provider: EmailProviderView,
  texts: Pick<EmailProviderTexts, 'inheriting' | 'none'>
): InheritedCopy {
  if (provider.source === 'organization') {
    return {
      title: "Using the organization's provider",
      description:
        "This team's mail is sent by the email provider of its organization.",
    }
  }
  const overridable = canOverride(provider)
  if (!provider.effective_from_address) {
    return {
      title: 'No email provider',
      description: overridable
        ? texts.none
        : 'Your organization has no email provider.',
    }
  }
  return {
    title: 'Using the instance default',
    description: overridable
      ? texts.inheriting
      : "This team's mail is sent by the provider the instance operator configured.",
  }
}

/**
 * The toast after the owner's own provider is deleted: what the owner falls
 * back to when it may override, or a plain "removed" when it may not (#1902).
 */
export function revertMessage(provider: EmailProviderView | null): string {
  if (provider && !canOverride(provider)) {
    return 'Provider removed'
  }
  const target = provider?.organization_defaults
    ? "the organization's provider"
    : 'the instance default'
  return `Reverted to ${target}`
}
