import { useMemo } from 'react'

import { ReadOnlyReason } from '@/components/settings/SettingSource'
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

  const canEdit = can('team.update')
  // Null while the policy is not known: the page then claims nothing about it.
  const ownInUse = policy ? policy.model_providers : null
  const refused = ownInUse === false
  const canChange = canEdit && !refused && !loading
  const access = useMemo(
    () => ({ canChange, canDelete: canEdit, ownInUse }),
    [canChange, canEdit, ownInUse]
  )

  let unavailableHint = 'AI Summary needs a model provider. '
  if (refused) {
    unavailableHint += "Your organization sets this team's, and has none yet."
  } else if (canEdit && policy?.ai_summary === false) {
    unavailableHint +=
      'Add one above. Your organization decides whether the summary is on.'
  } else if (canEdit) {
    unavailableHint += 'Add one above, then come back here to turn it on.'
  } else {
    unavailableHint += 'An owner or admin of this team can add one.'
  }

  return (
    <ModelProviderManager
      api={api}
      access={access}
      notice={
        <>
          <ReadOnlyReason canEdit={canEdit} overrideAllowed={!refused} />
          {!policy && !loading && (
            <p role="status" className="text-muted-foreground text-sm">
              Could not check whether your organization lets this team use its
              own providers, so this page cannot tell which ones are in use.
            </p>
          )}
        </>
      }
      description="The LLM providers this team's AI features can use: its own, and those of its organization."
      emptyDescription={
        canChange
          ? 'Add your first provider to point VibeXP at your own model backend.'
          : 'Neither this team nor its organization has a provider it can use.'
      }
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
