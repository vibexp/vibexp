import { useMemo } from 'react'

import { TeamLegacySettingsNotice } from '@/components/settings/SettingSource'
import { usePermissions } from '@/hooks/usePermissions'
import { useTeamOverridePolicy } from '@/hooks/useTeamOverridePolicy'
import { AiSummarySettings } from '@/pages/teams/settings/model-providers/AiSummarySettings'
import { ModelProviderManager } from '@/pages/teams/settings/model-providers/ModelProviderManager'
import { teamModelProviderApi } from '@/services/modelProviderApi'
import type { Team } from '@/services/teamService'

/**
 * `team` is the team `TeamScopeLayout` resolved from the URL (#584). Do not
 * reach for `useTeam()` here: React fires child effects before parent effects,
 * so on a cold deep-link this page's load effect runs BEFORE the layout's
 * `setCurrentTeam` sync and the ambient team is still the previously persisted
 * one — it would fetch and briefly render another team's providers under this
 * team's URL. The layout guarantees a team inside the scope, which is why there
 * are no `!team` guards below.
 */
export function ModelProviders({ team }: Readonly<{ team: Team }>) {
  const api = useMemo(() => teamModelProviderApi(team.id), [team.id])
  const { can } = usePermissions(team)
  const { policy, loading } = useTeamOverridePolicy(team.id)

  const canDelete = can('team.update')
  // Null while the policy is not known: the page then claims nothing about it.
  const ownInUse = policy ? policy.model_providers : null
  const refused = ownInUse === false
  // Team-level model providers are legacy and read-only (#2003): creating and
  // editing are disabled, while deleting a stored team provider stays possible.
  const access = useMemo(
    () => ({ canChange: false, canDelete, ownInUse }),
    [canDelete, ownInUse]
  )

  const unavailableHint = refused
    ? "AI Summary needs a model provider. Your organization sets this team's, and has none yet."
    : 'AI Summary needs a model provider. Configure one in your organization settings.'

  return (
    <ModelProviderManager
      api={api}
      access={access}
      notice={providers => (
        <div className="space-y-3">
          {!loading && policy !== null && (
            <TeamLegacySettingsNotice
              hasOwnValue={providers.some(p => !p.inherited)}
              inUse={ownInUse === true}
              organizationPath="/organization/settings/model-providers"
              organizationLabel="organization model providers"
            />
          )}
          {!policy && !loading && (
            <output className="block text-muted-foreground text-sm">
              Could not check whether your organization lets this team use its
              own providers, so this page cannot tell which ones are in use.
            </output>
          )}
        </div>
      )}
      description="The LLM providers this team's AI features can use. Model providers are managed at the organization level."
      emptyDescription="Neither this team nor its organization has a model provider configured."
      deleteConsequence={
        !refused
          ? 'Anything using it as a model backend will stop working.'
          : 'It is not in use while your organization sets the providers.'
      }
    >
      {(providers, reloadKey) => (
        // The key makes the card re-read `available` and a provider selection
        // the server may have nulled.
        <AiSummarySettings
          team={team}
          providers={refused ? providers.filter(p => p.inherited) : providers}
          organizationProvidersOnly={refused}
          reloadKey={reloadKey}
          unavailableHint={unavailableHint}
        />
      )}
    </ModelProviderManager>
  )
}
