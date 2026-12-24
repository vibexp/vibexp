import type { ColumnDef } from '@tanstack/react-table'
import { Cpu } from 'lucide-react'
import type { ReactNode } from 'react'
import { useCallback, useEffect, useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { EmptyState } from '@/components/EmptyState'
import { PageHeader } from '@/components/PageHeader'
import { ListTable } from '@/components/patterns/list-page'
import { StatusBadge } from '@/components/StatusBadge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { toast } from '@/lib/toast'
import { CoverageSection } from '@/pages/teams/settings/embedding-providers/EmbeddingCoverageSection'
import { SwitchOverNotice } from '@/pages/teams/settings/embedding-providers/SwitchOverNotice'
import { useSwitchOverRefresh } from '@/pages/teams/settings/embedding-providers/useSwitchOverRefresh'
import type {
  EmbeddingCoverageResponse,
  EmbeddingProviderResponse,
} from '@/services/embeddingProviderService'
import { embeddingProviderService } from '@/services/embeddingProviderService'
import type { Team } from '@/services/teamService'
import { getErrorMessage } from '@/utils/errorHandling'

function formatDate(value: string) {
  return new Date(value).toLocaleString('en-US', {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

const COLUMNS: ColumnDef<EmbeddingProviderResponse>[] = [
  {
    accessorKey: 'name',
    header: 'Name',
    cell: ({ row }) => (
      <div className="flex items-center gap-2">
        <span className="text-sm font-medium">{row.original.name}</span>
        {row.original.is_default && (
          <StatusBadge tone="success">Default</StatusBadge>
        )}
      </div>
    ),
  },
  {
    accessorKey: 'provider_type',
    header: 'Type',
    cell: ({ row }) => (
      <span className="text-muted-foreground text-sm">
        {row.original.provider_type}
      </span>
    ),
  },
  {
    id: 'base_url',
    header: 'Base URL',
    cell: ({ row }) =>
      row.original.base_url ? (
        <code className="bg-muted rounded-sm px-2 py-0.5 font-mono text-xs">
          {row.original.base_url}
        </code>
      ) : (
        <span className="text-muted-foreground text-xs">—</span>
      ),
  },
  {
    id: 'api_key',
    header: 'API key',
    cell: ({ row }) =>
      row.original.has_api_key ? (
        <StatusBadge tone="success">Set</StatusBadge>
      ) : (
        <StatusBadge tone="warning">Not set</StatusBadge>
      ),
  },
  {
    accessorKey: 'updated_at',
    header: 'Updated',
    cell: ({ row }) => (
      <span className="text-muted-foreground text-sm">
        {formatDate(row.original.updated_at)}
      </span>
    ),
  },
]

/**
 * `team` is the team `TeamScopeLayout` resolved from the URL (#584). Do not
 * reach for `useTeam()` here: React fires child effects before parent effects,
 * so on a cold deep-link this page's load effects run BEFORE the layout's
 * `setCurrentTeam` sync and the ambient team is still the previously persisted
 * one — it would fetch and briefly render another team's providers and coverage
 * under this team's URL. The layout guarantees a team inside the scope, which
 * is why there are no `!team` guards below.
 */
export function EmbeddingProviders({ team }: Readonly<{ team: Team }>) {
  const { handleError } = useErrorHandler()
  const teamId = team.id

  const [providers, setProviders] = useState<EmbeddingProviderResponse[]>([])
  const [loading, setLoading] = useState(true)
  const [listError, setListError] = useState<string | null>(null)

  const [coverage, setCoverage] = useState<EmbeddingCoverageResponse | null>(
    null
  )
  const [coverageLoading, setCoverageLoading] = useState(true)
  const [coverageError, setCoverageError] = useState<string | null>(null)
  const [reprocessing, setReprocessing] = useState(false)
  const [clearOpen, setClearOpen] = useState(false)
  const [clearing, setClearing] = useState(false)

  const loadProviders = useCallback(async () => {
    try {
      setLoading(true)
      setListError(null)
      const data = await embeddingProviderService.getEmbeddingProviders(teamId)
      setProviders(data)
    } catch (error) {
      setListError(
        getErrorMessage(error, 'Failed to load the embedding provider')
      )
      setProviders([])
    } finally {
      setLoading(false)
    }
  }, [teamId])

  // Coverage failures surface inline (Alert) rather than as a toast so a status
  // hiccup never blanks the providers table below.
  const loadCoverage = useCallback(async () => {
    try {
      setCoverageLoading(true)
      setCoverageError(null)
      const data = await embeddingProviderService.getEmbeddingCoverage(teamId)
      setCoverage(data)
    } catch (error) {
      setCoverage(null)
      setCoverageError(getErrorMessage(error))
    } finally {
      setCoverageLoading(false)
    }
  }, [teamId])

  useEffect(() => {
    void loadProviders()
  }, [loadProviders])

  useEffect(() => {
    void loadCoverage()
  }, [loadCoverage])

  const switchOver = coverage?.switch_over
  useSwitchOverRefresh(teamId, switchOver, (newCoverage, newProviders) => {
    setCoverage(newCoverage)
    setProviders(newProviders)
    setListError(null)
  })

  const defaultProviderId = providers.find(p => p.is_default)?.id
  const canReprocess =
    !!coverage?.has_active_provider && !!defaultProviderId && !coverageLoading

  const handleReprocess = async () => {
    if (!defaultProviderId) return
    try {
      setReprocessing(true)
      await embeddingProviderService.reprocessEmbeddingProvider(
        teamId,
        defaultProviderId
      )
      toast.success('Reprocessing started', {
        description:
          'Missing embeddings are being regenerated in the background.',
      })
      await loadCoverage()
    } catch (error) {
      handleError(error, 'Failed to start reprocessing')
    } finally {
      setReprocessing(false)
    }
  }

  // Clearing is allowed whenever there is something embedded to remove; it is a
  // team-wide truncate, so it does not depend on an active provider.
  const embeddedTotal =
    coverage?.coverage.reduce((sum, item) => sum + item.embedded, 0) ?? 0
  const canClear = embeddedTotal > 0 && !coverageLoading

  const handleClearEmbeddings = async () => {
    try {
      setClearing(true)
      const { deleted_count } =
        await embeddingProviderService.clearEmbeddings(teamId)
      toast.success('Embeddings cleared', {
        description: `Removed ${deleted_count.toLocaleString()} embedding${
          deleted_count === 1 ? '' : 's'
        }. Content stays unembedded until you reprocess.`,
      })
      await loadCoverage()
    } catch (error) {
      handleError(error, 'Failed to clear embeddings')
    } finally {
      setClearing(false)
      setClearOpen(false)
    }
  }

  // A team on its organization's provider has none of its own to list; the
  // coverage is what tells it from a team without any.
  const usesOrganizationProvider =
    !listError && providers.length === 0 && !!coverage?.has_active_provider

  let providersContent: ReactNode = null
  if (listError) {
    providersContent = (
      <Alert variant="destructive">
        <AlertTitle>Couldn&rsquo;t load the embedding provider</AlertTitle>
        <AlertDescription className="space-y-2">
          <p>{listError}</p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void loadProviders()
            }}
          >
            Try again
          </Button>
        </AlertDescription>
      </Alert>
    )
  } else if (providers.length > 0) {
    providersContent = (
      <Card>
        <CardContent className="p-4">
          <ListTable rows={providers} columns={COLUMNS} />
        </CardContent>
      </Card>
    )
  } else if (usesOrganizationProvider) {
    providersContent = (
      <Card>
        <CardContent className="text-muted-foreground p-4 text-sm">
          <span className="mr-2">
            This team uses its organization&apos;s embedding provider
            {switchOver ? `, with the model ${switchOver.model}` : ''}.
          </span>
          <StatusBadge tone="neutral">From organization</StatusBadge>
        </CardContent>
      </Card>
    )
  } else if (coverage) {
    providersContent = (
      <EmptyState
        icon={Cpu}
        title="No embedding provider"
        description="Search matches keywords only. An owner or admin of your organization can set a provider up and switch this team to it."
      />
    )
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="Embedding Providers"
        description="The provider behind this team's semantic search. Your organization's owners and admins set it up."
      />

      {!loading && switchOver && <SwitchOverNotice switchOver={switchOver} />}

      {!loading &&
        (providers.length > 0 || usesOrganizationProvider || coverageError) && (
          <CoverageSection
            coverage={coverage}
            coverageLoading={coverageLoading}
            coverageError={coverageError}
            // Both need a provider of the team's own: the organization embeds
            // what is missing for the teams on its provider.
            showActions={providers.length > 0}
            canReprocess={canReprocess}
            reprocessing={reprocessing}
            onReprocess={() => {
              void handleReprocess()
            }}
            canClear={canClear}
            clearing={clearing}
            onClear={() => {
              setClearOpen(true)
            }}
          />
        )}

      {loading ||
      (!listError && providers.length === 0 && coverageLoading && !coverage) ? (
        <Card>
          <CardContent className="space-y-3 p-6">
            {Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} className="h-10 w-full" />
            ))}
          </CardContent>
        </Card>
      ) : (
        providersContent
      )}

      <ConfirmDialog
        open={clearOpen}
        onOpenChange={open => {
          if (!clearing) setClearOpen(open)
        }}
        title="Clear all embeddings?"
        description={
          <>
            This permanently deletes{' '}
            <span className="font-medium">every stored embedding</span> for this
            team. Semantic search will return nothing until you re-embed with
            &ldquo;Reprocess pending&rdquo;. This can&rsquo;t be undone.
          </>
        }
        confirmLabel="Clear all"
        variant="destructive"
        loading={clearing}
        onConfirm={handleClearEmbeddings}
      />
    </div>
  )
}
