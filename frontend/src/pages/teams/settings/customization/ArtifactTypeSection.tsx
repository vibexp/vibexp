import type { ColumnDef } from '@tanstack/react-table'
import { Plus, Shapes, Trash2 } from 'lucide-react'
import { useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { DataTable } from '@/components/DataTable'
import { EmptyState } from '@/components/EmptyState'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { toast } from '@/lib/toast'
import type { DefinitionOwner, TypeApi } from '@/services/typeApi'
import type { Type } from '@/services/typeService'
import { ApiError } from '@/types/errors'

import { CreateTypeDialog, type CreateTypeFormValues } from './CreateTypeDialog'
import { DefinitionOrigin } from './DefinitionOrigin'
import { isOwnDefinition } from './definitionOwner'
import { ARTIFACTS_RESOURCE } from './useArtifactTypes'

function buildColumns(
  owner: DefinitionOwner,
  onDelete: (type: Type) => void
): ColumnDef<Type>[] {
  return [
    {
      accessorKey: 'name',
      header: 'Name',
      cell: ({ row }) => (
        <span className="font-medium">{row.original.name}</span>
      ),
    },
    {
      accessorKey: 'slug',
      header: 'Slug',
      cell: ({ row }) => (
        <code className="bg-muted rounded-sm px-2 py-0.5 font-mono text-xs">
          {row.original.slug}
        </code>
      ),
    },
    {
      id: 'origin',
      header: 'Origin',
      cell: ({ row }) => (
        <DefinitionOrigin
          definition={row.original}
          owner={owner}
          systemLabel="Default"
        />
      ),
    },
    {
      id: 'actions',
      enableHiding: false,
      cell: ({ row }) =>
        !isOwnDefinition(row.original, owner) ? null : (
          <div className="flex justify-end">
            <Button
              variant="ghost"
              size="icon"
              data-testid="delete-type-button"
              aria-label={`Delete ${row.original.name}`}
              onClick={() => {
                onDelete(row.original)
              }}
            >
              <Trash2 className="size-4" />
            </Button>
          </div>
        ),
    },
  ]
}

interface ArtifactTypeSectionProps {
  api: TypeApi
  types: Type[]
  isLoading: boolean
  /** Refetches the list after a change. */
  reload: () => Promise<void>
  title: string
  description: string
  /** What deleting a type does to the artifacts that use it. */
  deleteScope: string
  /** Team settings are read-only and legacy (#2003); only deleting stays enabled. */
  readOnlyLegacy?: boolean
}

/** The artifact types of a team or an organization (#1765). */
export function ArtifactTypeSection({
  api,
  types,
  isLoading,
  reload,
  title,
  description,
  deleteScope,
  readOnlyLegacy = false,
}: Readonly<ArtifactTypeSectionProps>) {
  const { handleError } = useErrorHandler()
  const [createOpen, setCreateOpen] = useState(false)
  const [isCreating, setIsCreating] = useState(false)
  const [typeToDelete, setTypeToDelete] = useState<Type | null>(null)
  const [deleting, setDeleting] = useState(false)

  const handleCreate = async (
    values: CreateTypeFormValues,
    setFieldError: (field: 'name' | 'slug', message: string) => void
  ) => {
    try {
      setIsCreating(true)
      await api.create({
        resource_type: ARTIFACTS_RESOURCE,
        slug: values.slug.trim(),
        name: values.name.trim(),
      })
      toast.success('Artifact type created')
      setCreateOpen(false)
      await reload()
    } catch (error) {
      // A taken slug, in the server's own words.
      if (error instanceof ApiError && error.status === 409) {
        setFieldError('slug', error.getMessage())
        return
      }
      const errors = handleError(error, 'Failed to create artifact type')
      Object.entries(errors).forEach(([field, message]) => {
        if (field === 'name' || field === 'slug') {
          setFieldError(field, message)
        }
      })
    } finally {
      setIsCreating(false)
    }
  }

  const handleDelete = async () => {
    if (!typeToDelete) return
    try {
      setDeleting(true)
      await api.remove(typeToDelete.id)
      toast.success('Artifact type deleted')
      await reload()
    } catch (error) {
      handleError(error, 'Failed to delete artifact type')
    } finally {
      setDeleting(false)
      setTypeToDelete(null)
    }
  }

  const columns = buildColumns(api.owner, setTypeToDelete)

  const renderTypes = () => {
    if (types.length === 0) {
      return (
        <EmptyState
          icon={Shapes}
          title="No artifact types"
          description={
            readOnlyLegacy
              ? 'Custom artifact types are managed at the organization level.'
              : 'Create your first custom type to organize artifacts your way.'
          }
          actions={
            readOnlyLegacy ? undefined : (
              <Button
                onClick={() => {
                  setCreateOpen(true)
                }}
              >
                <Plus className="mr-2 size-4" />
                Create type
              </Button>
            )
          }
        />
      )
    }
    return (
      <DataTable columns={columns} data={types} rowTestId={() => 'type-item'} />
    )
  }

  return (
    <>
      <section className="space-y-4">
        <div className="flex items-center justify-between">
          <div>
            <h2 className="text-lg font-semibold">{title}</h2>
            <p className="text-muted-foreground text-sm">{description}</p>
          </div>
          {!readOnlyLegacy && (
            <Button
              data-testid="create-type-button"
              onClick={() => {
                setCreateOpen(true)
              }}
            >
              <Plus className="mr-2 size-4" />
              Create type
            </Button>
          )}
        </div>

        {isLoading ? (
          <Card>
            <CardContent className="space-y-3 p-6">
              {Array.from({ length: 4 }).map((_, i) => (
                <Skeleton key={i} className="h-10 w-full" />
              ))}
            </CardContent>
          </Card>
        ) : (
          renderTypes()
        )}
      </section>

      <CreateTypeDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        submitting={isCreating}
        onSubmit={handleCreate}
      />

      <ConfirmDialog
        open={!!typeToDelete}
        onOpenChange={open => {
          if (!open) setTypeToDelete(null)
        }}
        title="Delete artifact type?"
        description={
          <>
            This will permanently delete{' '}
            <span className="font-medium">
              {typeToDelete?.name ?? 'this type'}
            </span>
            . {deleteScope} will be moved to{' '}
            <span className="font-medium">General</span>.
          </>
        }
        confirmLabel="Delete"
        variant="destructive"
        loading={deleting}
        onConfirm={handleDelete}
      />
    </>
  )
}
