import { AlertTriangle, Loader2 } from 'lucide-react'
import { useEffect, useState } from 'react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { toast } from '@/lib/toast'
import {
  organizationDefinitionsAndFreshnessService,
  type PromoteOrganizationDefinitionPreview,
  type StatusResourceType,
} from '@/services/organizationDefinitionsAndFreshnessService'
import { getErrorMessage } from '@/utils/errorHandling'

export type LegacyDefinitionKind = 'status' | 'artifact_type'

export interface LegacyDefinitionCandidate {
  resourceType: string
  slug: string
}

interface PromoteDefinitionDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  organizationId: string
  kind: LegacyDefinitionKind
  candidate: LegacyDefinitionCandidate | null
  onPromoted: () => void | Promise<void>
}

/**
 * Preview and promote a legacy team status or artifact type to the
 * organization (#2002). Shows affected teams, total resource count, and any
 * display-name differences across teams.
 */
export function PromoteDefinitionDialog({
  open,
  onOpenChange,
  organizationId,
  kind,
  candidate,
  onPromoted,
}: Readonly<PromoteDefinitionDialogProps>) {
  const [preview, setPreview] =
    useState<PromoteOrganizationDefinitionPreview | null>(null)
  const [loading, setLoading] = useState(false)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [name, setName] = useState('')
  const [submitting, setSubmitting] = useState(false)

  useEffect(() => {
    if (!open || !candidate) {
      setPreview(null)
      setLoadError(null)
      setName('')
      return
    }
    let cancelled = false
    setLoading(true)
    setLoadError(null)
    const fetchPreview =
      kind === 'status'
        ? organizationDefinitionsAndFreshnessService.previewPromoteStatus(
            organizationId,
            candidate.resourceType as StatusResourceType,
            candidate.slug
          )
        : organizationDefinitionsAndFreshnessService.previewPromoteType(
            organizationId,
            candidate.resourceType,
            candidate.slug
          )

    fetchPreview
      .then(result => {
        if (!cancelled) {
          setPreview(result)
          setName(result.has_name_conflict ? '' : result.suggested_name)
        }
      })
      .catch((error: unknown) => {
        if (!cancelled) {
          setPreview(null)
          setLoadError(getErrorMessage(error))
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [open, organizationId, kind, candidate])

  const trimmedName = name.trim()
  const needsExplicitName = preview?.has_name_conflict === true
  const canConfirm =
    !loading &&
    preview !== null &&
    !submitting &&
    (!needsExplicitName || trimmedName.length > 0)

  const handleConfirm = async () => {
    if (!candidate || !preview) return
    try {
      setSubmitting(true)
      const bodyName = trimmedName.length > 0 ? trimmedName : undefined
      if (kind === 'status') {
        await organizationDefinitionsAndFreshnessService.promoteStatus(
          organizationId,
          {
            resource_type: candidate.resourceType as StatusResourceType,
            slug: candidate.slug,
            name: bodyName,
          }
        )
      } else {
        await organizationDefinitionsAndFreshnessService.promoteType(
          organizationId,
          {
            resource_type: candidate.resourceType,
            slug: candidate.slug,
            name: bodyName,
          }
        )
      }
      toast.success(
        `Promoted ${kind === 'status' ? 'status' : 'artifact type'} "${preview.slug}" to the organization`
      )
      onOpenChange(false)
      await onPromoted()
    } catch (error) {
      toast.error(getErrorMessage(error))
    } finally {
      setSubmitting(false)
    }
  }

  const kindLabel = kind === 'status' ? 'status' : 'artifact type'

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-testid="promote-definition-dialog">
        <DialogHeader>
          <DialogTitle>Promote {kindLabel} to organization</DialogTitle>
          <DialogDescription>
            {candidate
              ? `Promote "${candidate.slug}" (${candidate.resourceType}) so every team shares one organization-level ${kindLabel}. Existing resources keep their slug without changes.`
              : ''}
          </DialogDescription>
        </DialogHeader>

        {loading && (
          <p className="text-muted-foreground flex items-center gap-2 text-sm">
            <Loader2 className="size-4 animate-spin" />
            Loading promotion preview…
          </p>
        )}

        {loadError && (
          <Alert variant="destructive">
            <AlertTitle>Could not load preview</AlertTitle>
            <AlertDescription>{loadError}</AlertDescription>
          </Alert>
        )}

        {preview && (
          <div className="space-y-4 text-sm">
            <div className="space-y-2 rounded-md border p-3">
              <p className="font-medium">
                {String(preview.affected_teams.length)} affected team(s) ·{' '}
                {String(preview.total_resource_count)} resource(s) using this{' '}
                {kindLabel}
              </p>
              <ul className="list-disc space-y-1 pl-5 text-xs">
                {preview.affected_teams.map(team => (
                  <li key={team.definition_id}>
                    <span className="font-medium">{team.team_name}</span>:
                    &ldquo;{team.current_name}&rdquo; (
                    {String(team.resource_count)} resource(s))
                  </li>
                ))}
              </ul>
            </div>

            {preview.has_name_conflict && (
              <Alert
                data-testid="promote-name-conflict-warning"
                className="border-warning/30 bg-warning-subtle text-foreground [&>svg]:text-warning"
              >
                <AlertTriangle className="size-4" />
                <AlertTitle>Teams use different names for this slug</AlertTitle>
                <AlertDescription>
                  Names currently in use: {preview.distinct_names.join(', ')}.
                  Choose the display name the organization will use.
                </AlertDescription>
              </Alert>
            )}

            <div className="space-y-1.5">
              <Label htmlFor="promote-definition-name">
                Organization display name
              </Label>
              <Input
                id="promote-definition-name"
                value={name}
                disabled={submitting}
                placeholder={
                  preview.has_name_conflict
                    ? 'Enter a display name'
                    : preview.suggested_name
                }
                onChange={event => {
                  setName(event.target.value)
                }}
              />
              {preview.has_name_conflict && (
                <div className="flex flex-wrap gap-1.5 pt-1">
                  {preview.distinct_names.map(option => (
                    <Button
                      key={option}
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        setName(option)
                      }}
                    >
                      Use &ldquo;{option}&rdquo;
                    </Button>
                  ))}
                </div>
              )}
            </div>
          </div>
        )}

        <DialogFooter>
          <Button
            variant="outline"
            disabled={submitting}
            onClick={() => {
              onOpenChange(false)
            }}
          >
            Cancel
          </Button>
          <Button
            disabled={!canConfirm}
            onClick={() => {
              void handleConfirm()
            }}
          >
            {submitting ? 'Promoting…' : 'Promote to organization'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
