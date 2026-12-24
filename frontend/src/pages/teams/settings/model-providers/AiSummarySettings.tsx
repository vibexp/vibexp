import { useMemo } from 'react'

import { usePermissions } from '@/hooks/usePermissions'
import { teamAISummarySettingsApi } from '@/services/aiSummarySettingsApi'
import type { ModelProviderResponse } from '@/services/modelProviderService'
import type { Team } from '@/services/teamService'

import { AiSummaryCard, type AiSummaryTexts } from './AiSummaryCard'

const TEXTS: AiSummaryTexts = {
  description:
    "Let search summarize its top results with one of this team's model providers.",
  enableHint: "Summarize the top search results with this team's model.",
  customized: 'Customized for this team',
  defaultProvider: 'Team default',
}

interface AiSummarySettingsProps {
  team: Team
  providers: ModelProviderResponse[]
  /** Bumped by the page after a provider is added, updated or deleted. */
  reloadKey: number
  unavailableHint?: string
}

/**
 * The team's AI Summary profile (#1077), shown on the Model Providers page
 * because a provider is what makes the feature work.
 *
 * Every read/write keys on the URL-resolved `team` prop, never the ambient
 * team (#584). Editing is gated on `team.settings.update` — the permission the
 * PUT/DELETE ops authorize — and never on `role`.
 */
export function AiSummarySettings({
  team,
  providers,
  reloadKey,
  unavailableHint,
}: Readonly<AiSummarySettingsProps>) {
  const { can } = usePermissions(team)
  const api = useMemo(() => teamAISummarySettingsApi(team.id), [team.id])

  return (
    <AiSummaryCard
      api={api}
      ownSource="team"
      canEdit={can('team.settings.update')}
      providers={providers}
      reloadKey={reloadKey}
      unavailableHint={unavailableHint}
      texts={TEXTS}
    />
  )
}
