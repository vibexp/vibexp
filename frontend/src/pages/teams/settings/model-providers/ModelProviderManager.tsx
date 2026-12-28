import type { ColumnDef } from '@tanstack/react-table'
import { Bot, Pencil, Plus, Trash2 } from 'lucide-react'
import type { ReactNode } from 'react'
import { useCallback, useEffect, useMemo, useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { EmptyState } from '@/components/EmptyState'
import { PageHeader } from '@/components/PageHeader'
import { ListTable } from '@/components/patterns/list-page'
import { StatusBadge } from '@/components/StatusBadge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { toast } from '@/lib/toast'
import { ModelProviderDialog } from '@/pages/teams/settings/model-providers/ModelProviderDialog'
import type { ModelProviderApi } from '@/services/modelProviderApi'
import type {
  CreateModelProviderRequest,
  ModelProviderResponse,
  UpdateModelProviderRequest,
} from '@/services/modelProviderService'

function formatDate(value: string) {
  return new Date(value).toLocaleString('en-US', {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

/** What the viewer may do with the owner's own providers. */
export interface ModelProviderAccess {
  /** Adding and editing. */
  canChange: boolean
  canDelete: boolean
  /** False while the organization does not let the team use its own providers. */
  /** Null while it is not known. */
  ownInUse: boolean | null
}

const FULL_ACCESS: ModelProviderAccess = {
  canChange: true,
  canDelete: true,
  ownInUse: true,
}

/** Whether the provider is the one used where none is named. */
function isEffectiveDefault(
  provider: ModelProviderResponse,
  providers: ModelProviderResponse[],
  ownInUse: boolean | null
): boolean {
  if (!provider.is_default) return false
  if (ownInUse === null) return false
  if (!provider.inherited) return ownInUse
  return !(ownInUse && providers.some(p => !p.inherited && p.is_default))
}

function buildProviderColumns(
  providers: ModelProviderResponse[],
  access: ModelProviderAccess,
  onEdit: (provider: ModelProviderResponse) => void,
  onDelete: (provider: ModelProviderResponse) => void
): ColumnDef<ModelProviderResponse>[] {
  return [
    {
      accessorKey: 'name',
      header: 'Name',
      cell: ({ row }) => (
        <div className="flex items-center gap-2">
          <span className="text-sm font-medium">{row.original.name}</span>
          {isEffectiveDefault(row.original, providers, access.ownInUse) && (
            <StatusBadge tone="success">Default</StatusBadge>
          )}
          {row.original.inherited && (
            <StatusBadge tone="neutral">From organization</StatusBadge>
          )}
          {!row.original.inherited &&
            access.ownInUse === true &&
            !access.canChange && (
              <StatusBadge tone="warning">Legacy</StatusBadge>
            )}
          {!row.original.inherited && access.ownInUse === false && (
            <StatusBadge tone="warning">Not in use</StatusBadge>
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
      accessorKey: 'model',
      header: 'Model',
      cell: ({ row }) => <span className="text-sm">{row.original.model}</span>,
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
    {
      id: 'actions',
      // A team cannot change a provider it inherits.
      cell: ({ row }) =>
        row.original.inherited ? null : (
          <div className="flex justify-end gap-1">
            {access.canChange && (
              <Button
                variant="ghost"
                size="icon"
                aria-label="Edit"
                onClick={() => {
                  onEdit(row.original)
                }}
              >
                <Pencil className="size-4" />
              </Button>
            )}
            {access.canDelete && (
              <Button
                variant="ghost"
                size="icon"
                aria-label="Delete"
                onClick={() => {
                  onDelete(row.original)
                }}
              >
                <Trash2 className="size-4" />
              </Button>
            )}
          </div>
        ),
    },
  ]
}

interface ModelProviderManagerProps {
  /** Keep it stable between renders: a new one loads the list again. */
  api: ModelProviderApi
  description: string
  emptyDescription: string
  /** What deleting a provider means for whoever uses it. */
  deleteConsequence: string
  /** Keep it stable between renders. Everything is allowed without it. */
  access?: ModelProviderAccess
  /** Shown above the list, e.g. why nothing can be added. */
  notice?: ReactNode | ((providers: ModelProviderResponse[]) => ReactNode)
  /**
   * Shown under the list. `reloadKey` changes after every create, update and
   * delete, for content that depends on the providers.
   */
  children?: (
    providers: ModelProviderResponse[],
    reloadKey: number
  ) => ReactNode
}

/**
 * The model providers of a team or of an organization (#1763): the list, the
 * form and deleting. Whose they are is up to `api`.
 */
export function ModelProviderManager({
  api,
  description,
  emptyDescription,
  deleteConsequence,
  access = FULL_ACCESS,
  notice,
  children,
}: Readonly<ModelProviderManagerProps>) {
  const { handleError } = useErrorHandler()

  const [providers, setProviders] = useState<ModelProviderResponse[]>([])
  const [loading, setLoading] = useState(true)
  const [dialogOpen, setDialogOpen] = useState(false)
  const [editing, setEditing] = useState<ModelProviderResponse | undefined>()
  const [submitting, setSubmitting] = useState(false)
  const [toDelete, setToDelete] = useState<ModelProviderResponse | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [reloadKey, setReloadKey] = useState(0)

  const loadProviders = useCallback(async () => {
    try {
      setLoading(true)
      const data = await api.list()
      setProviders(data)
    } catch (error) {
      handleError(error, 'Failed to load model providers')
      setProviders([])
    } finally {
      setLoading(false)
    }
  }, [handleError, api])

  useEffect(() => {
    void loadProviders()
  }, [loadProviders])

  const refreshAfterProviderChange = async () => {
    await loadProviders()
    setReloadKey(key => key + 1)
  }

  const handleSubmit = async (
    data: CreateModelProviderRequest | UpdateModelProviderRequest
  ) => {
    try {
      setSubmitting(true)
      if (editing) {
        await api.update(editing.id, data as UpdateModelProviderRequest)
        toast.success('Provider updated')
      } else {
        await api.create(data as CreateModelProviderRequest)
        toast.success('Provider created')
      }
      setDialogOpen(false)
      setEditing(undefined)
      await refreshAfterProviderChange()
    } catch (error) {
      handleError(
        error,
        editing ? 'Failed to update provider' : 'Failed to create provider'
      )
    } finally {
      setSubmitting(false)
    }
  }

  const handleDelete = async () => {
    if (!toDelete) return
    try {
      setDeleting(true)
      await api.remove(toDelete.id)
      toast.success('Provider deleted')
      await refreshAfterProviderChange()
    } catch (error) {
      handleError(error, 'Failed to delete provider')
    } finally {
      setDeleting(false)
      setToDelete(null)
    }
  }

  const columns = useMemo<ColumnDef<ModelProviderResponse>[]>(
    () =>
      buildProviderColumns(
        providers,
        access,
        provider => {
          setEditing(provider)
          setDialogOpen(true)
        },
        provider => {
          setToDelete(provider)
        }
      ),
    [providers, access]
  )

  const addButton = access.canChange ? (
    <Button
      onClick={() => {
        setEditing(undefined)
        setDialogOpen(true)
      }}
    >
      <Plus className="mr-2 size-4" />
      Add provider
    </Button>
  ) : undefined

  return (
    <div className="space-y-6">
      <PageHeader
        title="Model Providers"
        description={description}
        actions={addButton}
      />

      {typeof notice === 'function' ? !loading && notice(providers) : notice}

      {loading && (
        <Card>
          <CardContent className="space-y-3 p-6">
            {Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} className="h-10 w-full" />
            ))}
          </CardContent>
        </Card>
      )}
      {!loading && providers.length === 0 && (
        <EmptyState
          icon={Bot}
          title="No model providers yet"
          description={emptyDescription}
          actions={addButton}
        />
      )}
      {!loading && providers.length > 0 && (
        <Card>
          <CardContent className="p-4">
            <ListTable rows={providers} columns={columns} />
          </CardContent>
        </Card>
      )}

      {children?.(providers, reloadKey)}

      <ModelProviderDialog
        api={api}
        open={dialogOpen}
        onOpenChange={open => {
          setDialogOpen(open)
          if (!open) setEditing(undefined)
        }}
        provider={editing}
        submitting={submitting}
        onSubmit={handleSubmit}
      />

      <ConfirmDialog
        open={!!toDelete}
        onOpenChange={open => {
          if (!open) setToDelete(null)
        }}
        title="Delete provider?"
        description={
          <>
            This will permanently delete{' '}
            <span className="font-medium">
              {toDelete?.name ?? 'this provider'}
            </span>
            {'. '}
            {deleteConsequence}
          </>
        }
        confirmLabel="Delete"
        variant="destructive"
        loading={deleting}
        onConfirm={handleDelete}
      />
    </div>
  )
}
