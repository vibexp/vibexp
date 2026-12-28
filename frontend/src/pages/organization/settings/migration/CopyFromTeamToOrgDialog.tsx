import { useEffect, useState } from 'react'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { toast } from '@/lib/toast'
import { teamAISummarySettingsApi } from '@/services/aiSummarySettingsApi'
import { teamEmailProviderApi } from '@/services/emailProviderApi'
import { teamFreshnessSettingsApi } from '@/services/freshnessSettingsApi'
import {
  organizationModelProviderApi,
  teamModelProviderApi,
} from '@/services/modelProviderApi'
import {
  organizationSettingsMigrationService,
  type OrganizationSettingTeamUsage,
  type SwitchableSettingGroup,
} from '@/services/organizationSettingsMigrationService'
import { teamSearchSettingsApi } from '@/services/searchSettingsApi'
import { getErrorMessage } from '@/utils/errorHandling'

import {
  classifyModelProviderMatches,
  CopyFromTeamPreview,
  type CopyPreviewData,
} from './CopyFromTeamPreview'
import { getMigrationGroupMeta } from './migrationGroups'

interface CopyFromTeamToOrgDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  organizationId: string
  group: SwitchableSettingGroup
  teams: OrganizationSettingTeamUsage[]
  organizationHasValue: boolean
  loadingUsage?: boolean
  onCopied: () => void | Promise<void>
}

async function loadPreview(
  organizationId: string,
  group: SwitchableSettingGroup,
  teamId: string
): Promise<CopyPreviewData> {
  switch (group) {
    case 'search':
      return { kind: 'search', team: await teamSearchSettingsApi(teamId).get() }
    case 'ai_summary':
      return {
        kind: 'ai_summary',
        team: await teamAISummarySettingsApi(teamId).get(),
      }
    case 'freshness':
      return {
        kind: 'freshness',
        team: await teamFreshnessSettingsApi(teamId).getSettings(),
      }
    case 'model_providers': {
      const [teamProviders, orgProviders] = await Promise.all([
        teamModelProviderApi(teamId).list(),
        organizationModelProviderApi(organizationId).list(),
      ])
      return {
        kind: 'model_providers',
        teamProviders: teamProviders.filter(provider => !provider.inherited),
        orgProviders,
      }
    }
    case 'email':
      return { kind: 'email', team: await teamEmailProviderApi(teamId).get() }
    case 'github':
      return {
        kind: 'github',
        preview:
          await organizationSettingsMigrationService.getGitHubMigrationPreview(
            organizationId,
            teamId
          ),
      }
  }
}

async function executeCopy(
  organizationId: string,
  group: SwitchableSettingGroup,
  teamId: string,
  replace: boolean
): Promise<string> {
  switch (group) {
    case 'search':
      await organizationSettingsMigrationService.copySearchFromTeam(
        organizationId,
        teamId,
        replace
      )
      return 'Search settings copied to the organization'
    case 'ai_summary': {
      const res =
        await organizationSettingsMigrationService.copyAiSummaryFromTeam(
          organizationId,
          teamId,
          replace
        )
      return res.provider_mapping === 'fell_back_to_default'
        ? 'AI summary settings copied (provider reset to organization default)'
        : 'AI summary settings copied to the organization'
    }
    case 'freshness':
      await organizationSettingsMigrationService.copyFreshnessDefaultsFromTeam(
        organizationId,
        teamId,
        replace
      )
      return 'Freshness defaults copied to the organization'
    case 'model_providers': {
      const res =
        await organizationSettingsMigrationService.copyModelProvidersFromTeam(
          organizationId,
          teamId,
          { replace }
        )
      const count = res.copied.length + res.replaced.length
      return count === 0
        ? 'All matching model providers already existed on the organization'
        : `Copied ${String(count)} model provider(s) to the organization`
    }
    case 'email':
      await organizationSettingsMigrationService.copyEmailProviderFromTeam(
        organizationId,
        teamId,
        replace
      )
      return 'Email provider copied to the organization'
    case 'github':
      await organizationSettingsMigrationService.moveGitHubAppFromTeam(
        organizationId,
        teamId
      )
      return 'GitHub App moved to the organization'
  }
}

function requiresReplaceConfirmation(
  organizationHasValue: boolean,
  preview: CopyPreviewData | null
): boolean {
  if (!preview) return false
  if (preview.kind === 'model_providers') {
    return (
      classifyModelProviderMatches(preview.teamProviders, preview.orgProviders)
        .conflicting.length > 0
    )
  }
  if (preview.kind === 'github') return false
  return organizationHasValue
}

/**
 * Picks a shared team, previews what will be copied (or moved for GitHub) and
 * what it replaces, and confirms (#2001).
 */
export function CopyFromTeamToOrgDialog({
  open,
  onOpenChange,
  organizationId,
  group,
  teams,
  organizationHasValue,
  loadingUsage = false,
  onCopied,
}: Readonly<CopyFromTeamToOrgDialogProps>) {
  const [selectedTeamId, setSelectedTeamId] = useState('')
  const [preview, setPreview] = useState<CopyPreviewData | null>(null)
  const [loadingPreview, setLoadingPreview] = useState(false)
  const [previewError, setPreviewError] = useState<string | null>(null)
  const [replaceExisting, setReplaceExisting] = useState(false)
  const [submitting, setSubmitting] = useState(false)

  const meta = getMigrationGroupMeta(group)

  useEffect(() => {
    if (!open) {
      setSelectedTeamId('')
      setPreview(null)
      setPreviewError(null)
      setReplaceExisting(false)
      return
    }
    if (teams.length === 1) {
      setSelectedTeamId(teams[0].team_id)
    }
  }, [open, teams])

  useEffect(() => {
    if (!open || !selectedTeamId) {
      setPreview(null)
      setPreviewError(null)
      return
    }
    let cancelled = false
    setLoadingPreview(true)
    setPreviewError(null)
    setReplaceExisting(false)
    loadPreview(organizationId, group, selectedTeamId)
      .then(data => {
        if (!cancelled) setPreview(data)
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setPreview(null)
          setPreviewError(getErrorMessage(err))
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingPreview(false)
      })
    return () => {
      cancelled = true
    }
  }, [open, organizationId, group, selectedTeamId])

  const needsReplaceCheck = requiresReplaceConfirmation(
    organizationHasValue,
    preview
  )
  const githubBlockedByExisting =
    preview?.kind === 'github' && preview.preview.organization_has_app
  const canConfirm =
    Boolean(selectedTeamId) &&
    !loadingUsage &&
    !loadingPreview &&
    preview !== null &&
    !submitting &&
    !githubBlockedByExisting &&
    (!needsReplaceCheck || replaceExisting)

  const handleConfirm = async () => {
    if (!selectedTeamId) return
    try {
      setSubmitting(true)
      const message = await executeCopy(
        organizationId,
        group,
        selectedTeamId,
        replaceExisting
      )
      toast.success(message)
      onOpenChange(false)
      await onCopied()
    } catch (error) {
      toast.error(getErrorMessage(error))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-testid="copy-from-team-to-org-dialog">
        <DialogHeader>
          <DialogTitle>{meta.copyDialogTitle}</DialogTitle>
          <DialogDescription>
            Choose a shared team to review what will be{' '}
            {group === 'github' ? 'moved' : 'copied'} to the organization.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="copy-source-team">Source team</Label>
            <select
              id="copy-source-team"
              className="border-input bg-background ring-offset-background focus-visible:ring-ring flex h-10 w-full rounded-md border px-3 py-2 text-sm focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:outline-none"
              value={selectedTeamId}
              disabled={submitting}
              onChange={event => {
                setSelectedTeamId(event.target.value)
              }}
            >
              <option value="">Select a team…</option>
              {teams.map(team => (
                <option key={team.team_id} value={team.team_id}>
                  {team.team_name}
                  {team.item_count > 1 ? ` (${String(team.item_count)})` : ''}
                </option>
              ))}
            </select>
          </div>

          <CopyFromTeamPreview
            loading={loadingPreview}
            error={previewError}
            preview={preview}
            organizationHasValue={organizationHasValue}
            replaceExisting={replaceExisting}
            onReplaceChange={setReplaceExisting}
          />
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
            disabled={!canConfirm}
            onClick={() => {
              void handleConfirm()
            }}
          >
            {submitting
              ? group === 'github'
                ? 'Moving…'
                : 'Copying…'
              : group === 'github'
                ? 'Move GitHub App'
                : 'Confirm copy'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
