import { useMemo, useState } from 'react'

import {
  type EmailProviderFormValues,
  organizationSecretError,
  type StoredEmailProvider,
} from '@/features/email-provider/emailProviderForm'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { EmailProviderManager } from '@/pages/teams/settings/email-provider/EmailProviderManager'
import type { EmailProviderTexts } from '@/pages/teams/settings/email-provider/EmailProviderStatus'
import { organizationEmailProviderApi } from '@/services/emailProviderApi'

import { OrganizationSettingMigrationBanner } from './migration/OrganizationSettingMigrationBanner'

const TEXTS: EmailProviderTexts = {
  description:
    "Send the organization's invitations, and the mail of teams that do not use their own provider, through your own email provider.",
  inheriting:
    'The organization has no email provider of its own, so its mail is sent by the provider the instance operator configured.',
  none: 'The organization has no email provider of its own.',
  configureHint:
    "Configure a provider below to send the organization's mail through your own instead.",
  providerDescription:
    "Choose where the organization's mail is sent from. Only the fields for the selected provider are sent.",
  storedCredentialHint:
    'A credential is stored. Leave this blank to keep it, also for a test. Another destination needs its own.',
  ownTitle: 'Organization provider',
  failureConsequence:
    'Mail of the organization, and of teams that do not use their own provider, is not falling back to the instance provider — it stops until this is fixed.',
  revertDescription: inherited =>
    `The organization's stored provider and its credential are deleted. Its mail, and that of teams that do not use their own provider, will be sent by ${inherited} instead.`,
}

const secretRule = (
  _action: 'save' | 'test',
  stored: StoredEmailProvider,
  values: EmailProviderFormValues
) => organizationSecretError(stored, values)

/** The email provider of the organization, which its teams inherit (#1764, #2001). */
export function OrganizationEmailProvider({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const [reloadKey, setReloadKey] = useState(0)
  const api = useMemo(
    () => organizationEmailProviderApi(organization.id),
    [organization.id]
  )

  return (
    <div className="space-y-6">
      <OrganizationSettingMigrationBanner
        organization={organization}
        group="email"
        onMigrated={() => {
          setReloadKey(k => k + 1)
        }}
      />
      <EmailProviderManager
        key={`${organization.id}-${String(reloadKey)}`}
        api={api}
        ownSource="organization"
        canEdit
        secretRule={secretRule}
        texts={TEXTS}
      />
    </div>
  )
}
