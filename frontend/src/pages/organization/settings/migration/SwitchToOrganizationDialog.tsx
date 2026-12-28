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
import { toast } from '@/lib/toast'
import { organizationOverridePolicyService } from '@/services/organizationOverridePolicyService'
import {
  type OrganizationGitHubMigrationPreview,
  type OrganizationSettingGroupUsage,
  organizationSettingsMigrationService,
  type SwitchableSettingGroup,
} from '@/services/organizationSettingsMigrationService'
import { getErrorMessage } from '@/utils/errorHandling'

import {
  formatPrivateWorkspaceCount,
  getMigrationGroupMeta,
} from './migrationGroups'

interface SwitchToOrganizationDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  organizationId: string
  group: SwitchableSettingGroup
  usage: OrganizationSettingGroupUsage
  loadingUsage?: boolean
  onSwitched: () => void | Promise<void>
}

function GitHubSwitchPreview({
  preview,
  loading,
  error,
}: Readonly<{
  preview: OrganizationGitHubMigrationPreview | null
  loading: boolean
  error: string | null
}>) {
  if (loading) {
    return (
      <p className="text-muted-foreground flex items-center gap-2 text-sm">
        <Loader2 className="size-4 animate-spin" />
        Loading GitHub migration preview…
      </p>
    )
  }

  let sharedTeamAccessSummary =
    "Every shared team gets access to the organization GitHub App's repositories."
  if (preview) {
    const accountSuffix = preview.account_login
      ? ` (${preview.account_login})`
      : ''
    sharedTeamAccessSummary = `Every shared team (${String(preview.shared_teams_count)}) gets access to the organization GitHub App's repositories${accountSuffix}.`
  }

  return (
    <div className="space-y-2 rounded-md border p-3 text-sm">
      <p className="font-medium">{sharedTeamAccessSummary}</p>
      {error && (
        <p className="text-warning text-xs">
          Repository and project details could not be loaded ({error}); verify
          the installation&apos;s repository access on GitHub before switching.
        </p>
      )}
      {preview &&
        (preview.repositories_unavailable ? (
          <p className="text-muted-foreground">
            The repository list could not be loaded right now; verify the
            installation&apos;s repository access on GitHub.
          </p>
        ) : (
          preview.repositories.length > 0 && (
            <div>
              <p className="text-muted-foreground text-xs">
                Accessible repositories ({String(preview.repositories.length)}):
              </p>
              <ul className="mt-1 max-h-28 list-disc overflow-y-auto pl-5 text-xs">
                {preview.repositories.map(repo => (
                  <li key={repo.id}>
                    {repo.full_name}
                    {repo.private ? ' (private)' : ''}
                  </li>
                ))}
              </ul>
            </div>
          )
        ))}
      {preview && preview.affected_projects.length > 0 && (
        <div>
          <p className="text-warning text-xs font-medium">
            Projects linked through other teams&apos; GitHub Apps (
            {String(preview.affected_projects.length)}):
          </p>
          <ul className="mt-1 max-h-24 list-disc overflow-y-auto pl-5 text-xs">
            {preview.affected_projects.map(project => (
              <li key={project.project_id}>
                {project.team_name} / {project.project_name} ({project.git_url})
              </li>
            ))}
          </ul>
        </div>
      )}
      <p className="text-muted-foreground text-xs">
        Private workspaces never use the organization&apos;s GitHub App, so they
        will stop having GitHub access after switching.
      </p>
    </div>
  )
}

/**
 * Confirmation dialog for the one-way switch to organization-level settings
 * (#2001). Lists affected teams, private workspaces as a count only, and warns
 * when switching without an organization value stops a feature.
 */
export function SwitchToOrganizationDialog({
  open,
  onOpenChange,
  organizationId,
  group,
  usage,
  loadingUsage = false,
  onSwitched,
}: Readonly<SwitchToOrganizationDialogProps>) {
  const [submitting, setSubmitting] = useState(false)
  const [githubPreview, setGithubPreview] =
    useState<OrganizationGitHubMigrationPreview | null>(null)
  const [previewError, setPreviewError] = useState<string | null>(null)
  const [loadingPreview, setLoadingPreview] = useState(false)

  const meta = getMigrationGroupMeta(group)
  const missingOrgValue = meta.requiresDefault
    ? usage.organization_has_default !== true
    : !usage.organization_has_value

  useEffect(() => {
    if (!open || group !== 'github') return
    let cancelled = false
    setLoadingPreview(true)
    setPreviewError(null)
    organizationSettingsMigrationService
      .getGitHubMigrationPreview(organizationId)
      .then(preview => {
        if (!cancelled) setGithubPreview(preview)
      })
      .catch((error: unknown) => {
        if (!cancelled) {
          setGithubPreview(null)
          setPreviewError(getErrorMessage(error))
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingPreview(false)
      })
    return () => {
      cancelled = true
    }
  }, [open, group, organizationId])

  const handleConfirm = async () => {
    try {
      setSubmitting(true)
      await organizationOverridePolicyService.setGroup(
        organizationId,
        group,
        false
      )
      toast.success(
        `Switched ${meta.label.toLowerCase()} to organization settings for all teams`
      )
      onOpenChange(false)
      await onSwitched()
    } catch (error) {
      toast.error(getErrorMessage(error))
    } finally {
      setSubmitting(false)
    }
  }

  const activeTeams = usage.teams.filter(team => team.in_use)
  const privateLabel = formatPrivateWorkspaceCount(
    usage.private_workspaces_count
  )

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-testid="switch-to-organization-dialog">
        <DialogHeader>
          <DialogTitle>Use organization {meta.noun} for all teams?</DialogTitle>
          <DialogDescription>
            This switch is one-way and cannot be undone. Every team will use the
            organization&apos;s {meta.noun} instead of its own.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-3 text-sm">
          {missingOrgValue && (
            <Alert
              variant="destructive"
              data-testid="switch-missing-value-warning"
            >
              <AlertTriangle className="size-4" />
              <AlertTitle>No organization value configured yet</AlertTitle>
              <AlertDescription>{meta.missingOrgValueWarning}</AlertDescription>
            </Alert>
          )}

          {(activeTeams.length > 0 || privateLabel) && (
            <div className="space-y-1">
              <p className="font-medium">Affected teams:</p>
              <ul className="list-disc space-y-1 pl-5">
                {activeTeams.map(team => (
                  <li key={team.team_id}>{team.team_name}</li>
                ))}
                {privateLabel && <li>{privateLabel}</li>}
              </ul>
            </div>
          )}

          {group === 'github' && (
            <GitHubSwitchPreview
              preview={githubPreview}
              loading={loadingPreview}
              error={previewError}
            />
          )}

          <p className="text-muted-foreground text-xs">
            Existing team values are kept read-only so team admins can remove
            them, but they will no longer be used.
          </p>
        </div>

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
            variant="destructive"
            disabled={
              submitting ||
              loadingUsage ||
              (group === 'github' && loadingPreview)
            }
            onClick={() => {
              void handleConfirm()
            }}
          >
            {submitting
              ? 'Switching…'
              : 'Use organization settings for all teams'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
