import { useCallback } from 'react'

import { ConfigPanel } from './ConfigPanel'
import type { TeamConfigTabProps } from './organizationTeamConfigService'
import { organizationTeamConfigService } from './organizationTeamConfigService'
import { ProviderTable } from './ProviderTable'
import { useConfigSection } from './useConfigSection'

/**
 * The team's own model providers (read-only). Team rows only: an instance
 * fallback never counts as configured, so an empty list says so plainly.
 */
export function TeamModelProvidersTab({
  organizationId,
  teamId,
}: Readonly<TeamConfigTabProps>) {
  const load = useCallback(
    () =>
      organizationTeamConfigService.getModelProviders(organizationId, teamId),
    [organizationId, teamId]
  )
  const { data, loading, error } = useConfigSection(
    load,
    'Failed to load model providers'
  )

  return (
    <ConfigPanel
      loading={loading}
      error={error}
      errorTitle="Failed to load model providers"
      empty={data?.providers.length === 0}
      emptyMessage="No model providers configured for this team."
    >
      {data && <ProviderTable providers={data.providers} />}
    </ConfigPanel>
  )
}
