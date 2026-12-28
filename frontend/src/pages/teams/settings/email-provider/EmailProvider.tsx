import { useMemo } from 'react'

import {
  type EmailProviderFormValues,
  secretError,
  type StoredEmailProvider,
} from '@/features/email-provider/emailProviderForm'
import { usePermissions } from '@/hooks/usePermissions'
import { teamEmailProviderApi } from '@/services/emailProviderApi'
import type { Team } from '@/services/teamService'

import { EmailProviderManager } from './EmailProviderManager'
import type { EmailProviderTexts } from './EmailProviderStatus'

const TEXTS: EmailProviderTexts = {
  description:
    'Email delivery settings for this team. Email providers are managed at the organization level.',
  inheriting:
    'This team has no email provider of its own, so its mail is sent by the provider the instance operator configured.',
  none: 'This team has no email provider of its own.',
  configureHint:
    "Configure a provider below to send the team's mail through your own instead.",
  ownTitle: 'Team provider',
  failureConsequence:
    'Team mail is not falling back to another provider — it stops until this is fixed.',
  revertDescription: inherited =>
    `This team's stored provider and its credential are deleted. Mail will be sent by ${inherited} instead.`,
}

const secretRule = (
  action: 'save' | 'test',
  stored: StoredEmailProvider,
  values: EmailProviderFormValues
) =>
  secretError(
    action,
    {
      configured: stored.configured,
      providerTypeChanged:
        stored.configured && stored.provider_type !== values.provider_type,
    },
    values.secret
  )

/**
 * Team email-provider settings (#506, epic #499).
 *
 * `team` is the team `TeamScopeLayout` resolved from the URL (#540/#584). Both
 * the permission gating and every read/write MUST key on it rather than on the
 * ambient `currentTeam`: React fires child effects before parent effects, so on
 * a cold deep-link this page's load effect runs BEFORE the layout's
 * `setCurrentTeam` sync and the ambient value is still the previously persisted
 * team. `usePermissions` fails closed on `null`, so a missing team permits
 * nothing.
 */
export function EmailProvider({ team }: Readonly<{ team: Team }>) {
  const { can } = usePermissions(team)
  const api = useMemo(() => teamEmailProviderApi(team.id), [team.id])

  return (
    <EmailProviderManager
      api={api}
      ownSource="team"
      canEdit={can('team.update')}
      readOnlyLegacy
      secretRule={secretRule}
      texts={TEXTS}
    />
  )
}
