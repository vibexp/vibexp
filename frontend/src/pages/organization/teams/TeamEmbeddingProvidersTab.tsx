import { useCallback } from 'react'

import { Card } from '@/components/ui/card'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import type {
  AdminEmbeddingProvider,
  AdminTeamEmbeddingProvidersConfig,
} from '@/services/adminService'

import { ConfigField, ConfigGrid } from './ConfigField'
import { ConfigPanel, ConfigSection } from './ConfigPanel'
import type { TeamConfigTabProps } from './organizationTeamConfigService'
import { organizationTeamConfigService } from './organizationTeamConfigService'
import { ProviderTable } from './ProviderTable'
import { displayValue } from './teamConfigFormat'
import { useConfigSection } from './useConfigSection'

function EmbeddingDetails({
  provider,
}: Readonly<{ provider: AdminEmbeddingProvider }>) {
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-2 text-xs">
      <dt className="text-muted-foreground">Chunk</dt>
      <dd>
        {provider.chunk_size} / {provider.chunk_overlap} overlap
      </dd>
      <dt className="text-muted-foreground">Concurrency</dt>
      <dd>{provider.concurrency}</dd>
      <dt className="text-muted-foreground">Batch size</dt>
      <dd>{provider.batch_size}</dd>
      <dt className="text-muted-foreground">Request timeout</dt>
      <dd>{provider.request_timeout_seconds}s</dd>
      <dt className="text-muted-foreground">Query prefix</dt>
      <dd className="break-all">{displayValue(provider.query_prefix)}</dd>
      <dt className="text-muted-foreground">Document prefix</dt>
      <dd className="break-all">{displayValue(provider.document_prefix)}</dd>
    </dl>
  )
}

function Coverage({
  coverage,
}: Readonly<{ coverage: AdminTeamEmbeddingProvidersConfig['coverage'] }>) {
  return (
    <ConfigSection title="Embedding coverage">
      <ConfigGrid>
        <ConfigField label="Active model">
          {coverage.has_active_provider
            ? displayValue(coverage.active_model)
            : 'No active provider'}
        </ConfigField>
      </ConfigGrid>
      {coverage.items.length > 0 && (
        <Card className="overflow-hidden">
          <Table>
            <TableHeader>
              <TableRow className="bg-muted/40 hover:bg-muted/40">
                <TableHead className="h-9 text-xs font-medium">Type</TableHead>
                <TableHead className="h-9 text-right text-xs font-medium">
                  Total
                </TableHead>
                <TableHead className="h-9 text-right text-xs font-medium">
                  Embedded
                </TableHead>
                <TableHead className="h-9 text-right text-xs font-medium">
                  Pending
                </TableHead>
                <TableHead className="h-9 text-right text-xs font-medium">
                  Coverage
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {coverage.items.map(item => (
                <TableRow key={item.entity_type} data-testid="coverage-row">
                  <TableCell className="py-2 text-sm">
                    {item.entity_type}
                  </TableCell>
                  <TableCell className="py-2 text-right text-sm tabular-nums">
                    {item.total}
                  </TableCell>
                  <TableCell className="py-2 text-right text-sm tabular-nums">
                    {item.embedded}
                  </TableCell>
                  <TableCell className="py-2 text-right text-sm tabular-nums">
                    {item.pending}
                  </TableCell>
                  <TableCell className="py-2 text-right text-sm tabular-nums">
                    {item.embedded_percent}%
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
      )}
    </ConfigSection>
  )
}

/** The team's own embedding providers and its embedding coverage (read-only). */
export function TeamEmbeddingProvidersTab({
  organizationId,
  teamId,
}: Readonly<TeamConfigTabProps>) {
  const load = useCallback(
    () =>
      organizationTeamConfigService.getEmbeddingProviders(
        organizationId,
        teamId
      ),
    [organizationId, teamId]
  )
  const { data, loading, error } = useConfigSection(
    load,
    'Failed to load embedding providers'
  )

  return (
    <ConfigPanel
      loading={loading}
      error={error}
      errorTitle="Failed to load embedding providers"
    >
      {data && (
        <>
          {data.providers.length === 0 ? (
            <p
              className="text-muted-foreground text-sm"
              data-testid="config-empty"
            >
              No embedding providers configured for this team.
            </p>
          ) : (
            <ProviderTable
              providers={data.providers}
              extraHeader="Embedding"
              extra={p => <EmbeddingDetails provider={p} />}
            />
          )}
          <Coverage coverage={data.coverage} />
        </>
      )}
    </ConfigPanel>
  )
}
