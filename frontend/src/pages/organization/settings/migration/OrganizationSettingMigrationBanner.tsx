import { AlertTriangle } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  type CurrentUserOrganization,
  useOrganizationPermissions,
} from '@/hooks/useOrganizationPermissions'
import {
  type OrganizationSettingGroupUsage,
  organizationSettingsMigrationService,
  type SwitchableSettingGroup,
} from '@/services/organizationSettingsMigrationService'

import { CopyFromTeamToOrgDialog } from './CopyFromTeamToOrgDialog'
import {
  formatPrivateWorkspaceCount,
  getMigrationGroupMeta,
  getSwitchableGroupUsage,
} from './migrationGroups'
import { SwitchToOrganizationDialog } from './SwitchToOrganizationDialog'

interface OrganizationSettingMigrationBannerProps {
  organization: CurrentUserOrganization
  group: SwitchableSettingGroup
  /** Called after a copy, move, or switch so the host page reloads its state. */
  onMigrated?: () => void
}

/**
 * Shown on each affected Organization → Settings page while any team still uses
 * legacy team-level values (#2001).
 *
 * Disappears automatically once `groupUsage.nothing_left_to_move` is true, and
 * is never shown without `org.settings.update`.
 */
export function OrganizationSettingMigrationBanner({
  organization,
  group,
  onMigrated,
}: Readonly<OrganizationSettingMigrationBannerProps>) {
  const { can } = useOrganizationPermissions(organization)
  const canManage = can('org.settings.update')
  const [groupUsage, setGroupUsage] =
    useState<OrganizationSettingGroupUsage | null>(null)
  const [refreshingUsage, setRefreshingUsage] = useState(false)
  const [copyOpen, setCopyOpen] = useState(false)
  const [switchOpen, setSwitchOpen] = useState(false)

  const loadUsage = useCallback(async () => {
    if (!canManage) return
    setRefreshingUsage(true)
    try {
      const usage = await organizationSettingsMigrationService.getTeamUsage(
        organization.id
      )
      setGroupUsage(getSwitchableGroupUsage(usage, group))
    } catch {
      // Non-blocking: organization settings remain editable if usage fails.
    } finally {
      setRefreshingUsage(false)
    }
  }, [canManage, organization.id, group])

  useEffect(() => {
    void loadUsage()
  }, [loadUsage])

  if (!canManage || !groupUsage || groupUsage.nothing_left_to_move) {
    return null
  }

  const meta = getMigrationGroupMeta(group)
  const eligibleTeams =
    group === 'freshness'
      ? groupUsage.teams.filter(team => team.has_settings !== false)
      : groupUsage.teams
  const teamNames = groupUsage.teams.map(team => team.team_name)
  const privateLabel = formatPrivateWorkspaceCount(
    groupUsage.private_workspaces_count
  )

  const handleCompleted = async () => {
    await loadUsage()
    onMigrated?.()
  }

  return (
    <>
      <Alert
        data-testid={`organization-migration-banner-${group}`}
        className="border-warning/30 bg-warning-subtle text-foreground [&>svg]:text-warning"
      >
        <AlertTriangle className="size-4" />
        <AlertTitle>Teams still use legacy {meta.noun}</AlertTitle>
        <AlertDescription className="space-y-3">
          <p>
            {teamNames.length > 0 && (
              <>
                <span className="font-medium">{teamNames.join(', ')}</span>
                {privateLabel ? ` and ${privateLabel}` : ''} still have team
                values stored.
              </>
            )}
            {teamNames.length === 0 && privateLabel && (
              <>{privateLabel} still have stored values.</>
            )}{' '}
            Team-level {meta.noun} are legacy and will stop being used in a
            later release.
          </p>

          <div className="flex flex-wrap gap-2">
            {eligibleTeams.length > 0 && (
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => {
                  setCopyOpen(true)
                  void loadUsage()
                }}
              >
                {meta.copyActionLabel}
              </Button>
            )}
            {!groupUsage.switched && (
              <Button
                type="button"
                size="sm"
                onClick={() => {
                  setSwitchOpen(true)
                  void loadUsage()
                }}
              >
                Use organization settings for all teams
              </Button>
            )}
          </div>
        </AlertDescription>
      </Alert>

      <CopyFromTeamToOrgDialog
        open={copyOpen}
        onOpenChange={setCopyOpen}
        organizationId={organization.id}
        group={group}
        teams={eligibleTeams}
        organizationHasValue={groupUsage.organization_has_value}
        loadingUsage={refreshingUsage}
        onCopied={handleCompleted}
      />

      <SwitchToOrganizationDialog
        open={switchOpen}
        onOpenChange={setSwitchOpen}
        organizationId={organization.id}
        group={group}
        usage={groupUsage}
        loadingUsage={refreshingUsage}
        onSwitched={handleCompleted}
      />
    </>
  )
}
