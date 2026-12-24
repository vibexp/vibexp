import { Cpu, Pencil, Plus, Trash2 } from 'lucide-react'
import type { ReactNode } from 'react'
import { useCallback, useEffect, useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { EmptyState } from '@/components/EmptyState'
import { PageHeader } from '@/components/PageHeader'
import { StatusBadge } from '@/components/StatusBadge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { toast } from '@/lib/toast'
import { getErrorMessage } from '@/utils/errorHandling'

import type {
  OrganizationEmbeddingProvider as Provider,
  UpdateOrganizationEmbeddingProviderRequest,
} from './embeddingProviderService'
import { organizationEmbeddingService } from './embeddingProviderService'
import { EmbeddingSwitchOverCard } from './EmbeddingSwitchOverCard'
import { OrganizationEmbeddingDialog } from './OrganizationEmbeddingDialog'

type State =
  | { status: 'loading' }
  | { status: 'error'; message: string }
  | { status: 'ready'; provider: Provider | null }

function Detail({
  label,
  children,
}: Readonly<{ label: string; children: ReactNode }>) {
  return (
    <div className="space-y-1">
      <dt className="text-muted-foreground text-sm">{label}</dt>
      <dd className="text-sm">{children}</dd>
    </div>
  )
}

function ProviderCard({
  provider,
  onEdit,
  onDelete,
}: Readonly<{ provider: Provider; onEdit: () => void; onDelete: () => void }>) {
  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between gap-4 space-y-0">
        <CardTitle className="text-base">{provider.name}</CardTitle>
        <div className="flex gap-2">
          <Button variant="outline" size="sm" onClick={onEdit}>
            <Pencil className="mr-2 size-4" />
            Edit
          </Button>
          <Button variant="outline" size="sm" onClick={onDelete}>
            <Trash2 className="mr-2 size-4" />
            Delete
          </Button>
        </div>
      </CardHeader>
      <CardContent>
        <dl className="grid grid-cols-1 gap-4 sm:grid-cols-3">
          <Detail label="Model">{provider.model}</Detail>
          <Detail label="Base URL">
            <code className="bg-muted break-all rounded-sm px-2 py-0.5 font-mono text-xs">
              {provider.base_url}
            </code>
          </Detail>
          <Detail label="API key">
            {provider.has_api_key ? (
              <StatusBadge tone="success">Set</StatusBadge>
            ) : (
              <StatusBadge tone="neutral">None</StatusBadge>
            )}
          </Detail>
        </dl>
      </CardContent>
    </Card>
  )
}

/**
 * The organization's embedding provider and the switch of its teams onto it
 * (#1763). An organization has at most one, so this is a page about a thing and
 * not a list.
 */
export function OrganizationEmbeddingProvider({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const { handleError } = useErrorHandler()
  const [state, setState] = useState<State>({ status: 'loading' })
  const [dialogOpen, setDialogOpen] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [deleting, setDeleting] = useState(false)

  const load = useCallback(async () => {
    setState({ status: 'loading' })
    try {
      const provider = await organizationEmbeddingService.get(organization.id)
      setState({ status: 'ready', provider })
    } catch (error) {
      setState({
        status: 'error',
        message: getErrorMessage(
          error,
          'Failed to load the embedding provider'
        ),
      })
    }
  }, [organization.id])

  useEffect(() => {
    void load()
  }, [load])

  const provider = state.status === 'ready' ? state.provider : null

  const handleSubmit = async (
    request: UpdateOrganizationEmbeddingProviderRequest
  ) => {
    setSubmitting(true)
    try {
      const saved = await organizationEmbeddingService.save(
        organization.id,
        request
      )
      toast.success(provider ? 'Provider updated' : 'Provider added')
      setDialogOpen(false)
      setState({ status: 'ready', provider: saved })
    } catch (error) {
      handleError(error, 'Failed to save the embedding provider')
    } finally {
      setSubmitting(false)
    }
  }

  const handleDelete = async () => {
    setDeleting(true)
    try {
      await organizationEmbeddingService.remove(organization.id)
      toast.success('Provider deleted')
      setState({ status: 'ready', provider: null })
    } catch (error) {
      handleError(error, 'Failed to delete the embedding provider')
    } finally {
      setDeleting(false)
      setConfirmDelete(false)
    }
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="Embedding Provider"
        description="One provider for semantic search in every team of the organization."
      />

      {state.status === 'loading' && <Skeleton className="h-40 w-full" />}
      {state.status === 'error' && (
        <Alert variant="destructive">
          <AlertTitle>Couldn&rsquo;t load the embedding provider</AlertTitle>
          <AlertDescription className="space-y-2">
            <p>{state.message}</p>
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                void load()
              }}
            >
              Try again
            </Button>
          </AlertDescription>
        </Alert>
      )}
      {state.status === 'ready' && !provider && (
        <EmptyState
          icon={Cpu}
          title="No embedding provider yet"
          description="Teams without a provider of their own use keyword search. Adding one here embeds nothing yet: you choose when each team is switched."
          actions={
            <Button
              onClick={() => {
                setDialogOpen(true)
              }}
            >
              <Plus className="mr-2 size-4" />
              Add provider
            </Button>
          }
        />
      )}
      {provider && (
        <>
          <ProviderCard
            provider={provider}
            onEdit={() => {
              setDialogOpen(true)
            }}
            onDelete={() => {
              setConfirmDelete(true)
            }}
          />
          <EmbeddingSwitchOverCard
            key={`${provider.id} ${provider.updated_at}`}
            organizationId={organization.id}
          />
        </>
      )}

      <OrganizationEmbeddingDialog
        organizationId={organization.id}
        open={dialogOpen}
        onOpenChange={setDialogOpen}
        provider={provider ?? undefined}
        submitting={submitting}
        onSubmit={handleSubmit}
      />

      <ConfirmDialog
        open={confirmDelete}
        onOpenChange={open => {
          if (!deleting) setConfirmDelete(open)
        }}
        title="Delete the embedding provider?"
        description="Teams without a provider of their own fall back to keyword search, and a switch that is running stops. Stored embeddings are kept."
        confirmLabel="Delete"
        variant="destructive"
        loading={deleting}
        onConfirm={handleDelete}
      />
    </div>
  )
}
