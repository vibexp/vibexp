import { AlertCircle, ArrowLeft, Pencil, Trash2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { LoadingSpinner } from '@/components/LoadingSpinner'
import {
  type ReadingAction,
  ResourceBody,
  useCopyAction,
} from '@/components/patterns/reading-page'
import {
  resourceKindLabel,
  ResourceMetadataSection,
  resourceRegistry,
  ResourceTaxonomySection,
  useStatusOptions,
} from '@/components/patterns/resource'
import { ResourceReadingPage } from '@/components/resource-detail/ResourceReadingPage'
import { useResourceLock } from '@/components/resource-lock/useResourceLock'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { useTeam } from '@/contexts/TeamContext'
import { useAlerts, useAnalytics } from '@/hooks'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { isSharedTeamAccess, usePermissions } from '@/hooks/usePermissions'
import { useResourceVersions } from '@/hooks/useResourceVersions'
import {
  buildProjectDetailsUrl,
  buildProjectEditUrl,
  buildResourceVersionsUrl,
} from '@/lib/resourceUrl'
import type { Blueprint } from '@/services/blueprintService'
import { blueprintService } from '@/services/blueprintService'
import { ANALYTICS_EVENTS } from '@/types/analytics'
import { getErrorMessage } from '@/utils/errorHandling'

/** The blueprint's detail-route base, for the edit action. */
function blueprintBase(blueprint: Blueprint) {
  return `/blueprints/${encodeURIComponent(blueprint.project_id)}/${encodeURIComponent(blueprint.slug)}`
}

export function BlueprintView() {
  const { project, slug } = useParams<{ project: string; slug: string }>()
  const navigate = useNavigate()
  const { currentTeam, isLoading: isLoadingTeam } = useTeam()
  const statusOptions = useStatusOptions(resourceRegistry.blueprint)
  const { can, canDeleteResource } = usePermissions()
  const sharedReadOnly = isSharedTeamAccess(currentTeam)
  const canEdit = can('resource.update.any')
  const { showSuccess } = useAlerts()
  const { handleError } = useErrorHandler()
  const { trackEvent } = useAnalytics()

  const [blueprint, setBlueprint] = useState<Blueprint | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [deleteOpen, setDeleteOpen] = useState(false)
  const [deleting, setDeleting] = useState(false)

  const backAction: ReadingAction = {
    id: 'back',
    label: 'Back',
    icon: ArrowLeft,
    placement: 'toolbar',
    onClick: () => {
      void navigate('/blueprints')
    },
  }
  const copyAction = useCopyAction(blueprint?.content ?? '')

  useEffect(() => {
    const load = async () => {
      if (isLoadingTeam) return
      if (!project || !slug) {
        setError('Missing required context')
        setLoading(false)
        return
      }
      if (!currentTeam) {
        setError('No team available. Please select or create a team first.')
        setLoading(false)
        return
      }
      try {
        setLoading(true)
        // clear stale error from loading-phase runs before issuing a real request
        setError(null)
        const decodedProject = decodeURIComponent(project)
        const decodedSlug = decodeURIComponent(slug)
        const a = await blueprintService.getBlueprint(
          currentTeam.id,
          decodedProject,
          decodedSlug
        )
        setBlueprint(a)
        trackEvent({
          event: ANALYTICS_EVENTS.BLUEPRINT_VIEWED,
          properties: {
            blueprint_id: a.slug,
            blueprint_type: a.type,
            blueprint_title: a.title,
            action_context: 'view',
          },
        })
      } catch (err) {
        setError(getErrorMessage(err, 'Failed to fetch blueprint'))
        handleError(err, 'Failed to load blueprint')
      } finally {
        setLoading(false)
      }
    }
    void load()
  }, [project, slug, currentTeam, isLoadingTeam, handleError, trackEvent])

  // Version history powers the Metadata panel's footer link + count chip.
  // Best-effort and stale-guarded by the hook; gated on the same readiness
  // conditions as the detail fetch above.
  const { versionHistory } = useResourceVersions({
    loadVersions:
      !isLoadingTeam && currentTeam && !sharedReadOnly && project && slug
        ? () =>
            blueprintService.getBlueprintVersions(
              currentTeam.id,
              decodeURIComponent(project),
              decodeURIComponent(slug)
            )
        : null,
    // Built as the edit page builds it (#1180), so the two links cannot drift.
    to:
      (blueprint &&
        buildResourceVersionsUrl({
          type: 'blueprint',
          id: blueprint.id,
          slug: blueprint.slug,
          projectId: blueprint.project_id,
        })) ??
      undefined,
    editedAt: blueprint?.updated_at,
    deps: [isLoadingTeam, currentTeam?.id, sharedReadOnly, project, slug],
  })

  // Lock / Unlock, the lock dialog and the lock history (epic #1285).
  const resourceLock = useResourceLock<Blueprint>({
    kind: 'blueprint',
    resource: blueprint,
    ops:
      currentTeam && blueprint
        ? {
            lock: comment =>
              blueprintService.lockBlueprint(
                currentTeam.id,
                blueprint.project_id,
                blueprint.slug,
                comment
              ),
            unlock: () =>
              blueprintService.unlockBlueprint(
                currentTeam.id,
                blueprint.project_id,
                blueprint.slug
              ),
            reload: () =>
              blueprintService.getBlueprint(
                currentTeam.id,
                blueprint.project_id,
                blueprint.slug
              ),
            loadHistory: () =>
              blueprintService.getBlueprintLockHistory(
                currentTeam.id,
                blueprint.project_id,
                blueprint.slug
              ),
          }
        : null,
    onChanged: setBlueprint,
  })

  const handleDelete = async () => {
    if (!blueprint || !currentTeam) return
    try {
      setDeleting(true)
      await blueprintService.deleteBlueprint(
        currentTeam.id,
        blueprint.project_id,
        blueprint.slug
      )
      showSuccess('Blueprint deleted successfully', 'Success')
      void navigate('/blueprints')
    } catch (err) {
      handleError(err, 'Failed to delete blueprint')
    } finally {
      setDeleting(false)
      setDeleteOpen(false)
    }
  }

  if (isLoadingTeam || loading) {
    return (
      <ResourceReadingPage title="Loading blueprint…">
        <div className="flex justify-center py-12">
          <LoadingSpinner size="lg" />
        </div>
      </ResourceReadingPage>
    )
  }

  if (error || !blueprint) {
    return (
      <ResourceReadingPage title="Blueprint not found" actions={[backAction]}>
        <Alert variant="destructive">
          <AlertCircle className="size-4" />
          <AlertTitle>Blueprint not found</AlertTitle>
          <AlertDescription>
            {error ?? 'The blueprint could not be found.'}
          </AlertDescription>
        </Alert>
      </ResourceReadingPage>
    )
  }

  const base = blueprintBase(blueprint)

  // Edit and Copy are what a reader reaches for; the rest live in the
  // toolbar's More menu. Edit is gated on `resource.update.any` (#1714).
  const actions: ReadingAction[] = []
  if (canEdit) {
    actions.push({
      id: 'edit',
      label: 'Edit',
      icon: Pencil,
      emphasis: 'primary',
      placement: 'toolbar',
      testId: 'edit-blueprint-button',
      onClick: () => {
        void navigate(`${base}/edit`)
      },
    })
  }
  actions.push(copyAction)
  actions.push(...resourceLock.actions)
  // A locked blueprint cannot be deleted; Delete returns after unlock.
  if (canDeleteResource(blueprint.user_id) && !blueprint.lock) {
    actions.push({
      id: 'delete',
      label: 'Delete',
      icon: Trash2,
      tone: 'destructive',
      testId: 'delete-blueprint-button',
      onClick: () => {
        setDeleteOpen(true)
      },
    })
  }

  return (
    <>
      <ResourceReadingPage
        title={blueprint.title}
        status={{
          value: statusOptions.labelOf(blueprint.status),
          tone: statusOptions.toneOf(blueprint.status),
        }}
        kindLabel={resourceKindLabel(resourceRegistry.blueprint, blueprint)}
        versionHistory={versionHistory}
        updatedAt={blueprint.updated_at}
        summary={blueprint.description}
        actions={actions}
        extraSections={resourceLock.historySection}
        resource={
          currentTeam
            ? { kind: 'blueprint', id: blueprint.id, teamId: currentTeam.id }
            : undefined
        }
        metadata={
          <div className="space-y-5">
            <ResourceMetadataSection
              descriptor={resourceRegistry.blueprint}
              resource={blueprint}
              versionHistory={versionHistory}
              statusLabel={statusOptions.labelOf}
              hideStatus
              lock={blueprint.lock}
              project={blueprint.project}
              projectHref={p =>
                sharedReadOnly
                  ? buildProjectDetailsUrl(currentTeam?.id, p.slug)
                  : buildProjectEditUrl(currentTeam?.id, p.slug)
              }
            />
            <ResourceTaxonomySection
              descriptor={resourceRegistry.blueprint}
              resource={blueprint}
            />
          </div>
        }
      >
        <ResourceBody content={blueprint.content} title={blueprint.title} />
      </ResourceReadingPage>

      {resourceLock.dialog}

      <ConfirmDialog
        open={deleteOpen}
        onOpenChange={setDeleteOpen}
        title="Delete blueprint?"
        description="This will permanently delete the blueprint. This action cannot be undone."
        confirmLabel="Delete"
        variant="destructive"
        loading={deleting}
        onConfirm={handleDelete}
      />
    </>
  )
}
