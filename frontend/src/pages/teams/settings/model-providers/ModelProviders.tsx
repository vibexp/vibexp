import { useMemo } from 'react'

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

  return (
    <ModelProviderManager
      api={api}
      description="Configure OpenAI-compatible LLM providers for your AI applications."
      emptyDescription="Add your first provider to point VibeXP at your own model backend."
      deleteConsequence="Anything using it as a model backend will stop working."
    >
      {(providers, reloadKey) => (
        // The key makes the card re-read `available` and a provider selection
        // the server may have nulled.
        <AiSummarySettings
          team={team}
          providers={providers}
          reloadKey={reloadKey}
        />
      )}
    </ModelProviderManager>
  )
}
