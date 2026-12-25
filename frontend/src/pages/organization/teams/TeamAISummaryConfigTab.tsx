import { useCallback } from 'react'

import { AI_SUMMARY_STYLES } from '@/pages/teams/settings/model-providers/aiSummaryForm'
import type { AdminTeamAISummaryConfig } from '@/services/adminService'

import { ConfigField, ConfigGrid, OnOffBadge, SourceBadge } from './ConfigField'
import { ConfigPanel, ConfigSection } from './ConfigPanel'
import type { TeamConfigTabProps } from './organizationTeamConfigService'
import { organizationTeamConfigService } from './organizationTeamConfigService'
import { useConfigSection } from './useConfigSection'

/**
 * The provider name, or what stands in for it. A null id means the team's
 * default provider (when it has one); an id without a name means the selected
 * provider no longer exists.
 */
function providerLabel(config: AdminTeamAISummaryConfig): string {
  if (config.model_provider_name) return config.model_provider_name
  if (config.values.model_provider_id) return 'Provider removed'
  return config.available ? 'Team default' : 'No provider'
}

/** AI summary settings in effect for the team (read-only). */
export function TeamAISummaryConfigTab({
  organizationId,
  teamId,
}: Readonly<TeamConfigTabProps>) {
  const load = useCallback(
    () => organizationTeamConfigService.getAISummary(organizationId, teamId),
    [organizationId, teamId]
  )
  const { data, loading, error } = useConfigSection(
    load,
    'Failed to load AI summary settings'
  )

  return (
    <ConfigPanel
      loading={loading}
      error={error}
      errorTitle="Failed to load AI summary settings"
    >
      {data && (
        <ConfigSection
          title="AI summary"
          aside={<SourceBadge source={data.source} />}
        >
          <ConfigGrid>
            <ConfigField label="Enabled">
              <OnOffBadge on={data.values.enabled} />
            </ConfigField>
            <ConfigField label="Provider">{providerLabel(data)}</ConfigField>
            <ConfigField label="Availability">
              <OnOffBadge
                on={data.available}
                onLabel="Available"
                offLabel="No model provider"
              />
            </ConfigField>
            <ConfigField label="Top N">{data.values.top_n}</ConfigField>
            <ConfigField label="Style">
              {AI_SUMMARY_STYLES.find(s => s.id === data.values.style)?.label ??
                data.values.style}
            </ConfigField>
            <ConfigField label="Max output tokens">
              {data.values.max_output_tokens}
            </ConfigField>
          </ConfigGrid>
        </ConfigSection>
      )}
    </ConfigPanel>
  )
}
