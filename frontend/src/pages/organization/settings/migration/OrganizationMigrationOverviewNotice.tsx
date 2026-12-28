import { AlertTriangle } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Link } from 'react-router'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import {
  type CurrentUserOrganization,
  useOrganizationPermissions,
} from '@/hooks/useOrganizationPermissions'
import {
  organizationSettingsMigrationService,
  type OrganizationSettingsTeamUsage,
} from '@/services/organizationSettingsMigrationService'

import {
  collectPendingOverviewItems,
  formatPrivateWorkspaceCount,
} from './migrationGroups'

/**
 * Shown on Organization → Settings overview while any team or private workspace
 * still uses legacy team-level settings (#2001).
 *
 * Disappears once `usage.nothing_left_to_move` is true, and is never shown to
 * users who lack `org.settings.update`.
 */
export function OrganizationMigrationOverviewNotice({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const { can } = useOrganizationPermissions(organization)
  const canManage = can('org.settings.update')
  const [usage, setUsage] = useState<OrganizationSettingsTeamUsage | null>(null)

  useEffect(() => {
    if (!canManage) return
    let cancelled = false
    organizationSettingsMigrationService
      .getTeamUsage(organization.id)
      .then(result => {
        if (!cancelled) setUsage(result)
      })
      .catch(() => {
        // Non-blocking banner: overview cards stay usable if usage fails to load.
      })
    return () => {
      cancelled = true
    }
  }, [canManage, organization.id])

  if (!canManage || !usage || usage.nothing_left_to_move) {
    return null
  }

  const pending = collectPendingOverviewItems(usage)
  if (pending.length === 0) {
    return null
  }

  return (
    <Alert
      data-testid="organization-migration-overview-notice"
      className="border-warning/30 bg-warning-subtle text-foreground [&>svg]:text-warning"
    >
      <AlertTriangle className="size-4" />
      <AlertTitle>Team settings are moving to the organization</AlertTitle>
      <AlertDescription className="space-y-3">
        <p>
          Some teams still use legacy team-level settings. Copy what you want to
          keep onto the organization and switch each setting over — team-level
          values will stop being used in a later release.
        </p>
        <ul className="list-disc space-y-1.5 pl-5 text-sm">
          {pending.map(item => {
            const privateLabel = formatPrivateWorkspaceCount(
              item.privateWorkspacesCount
            )
            return (
              <li key={item.key}>
                <Link
                  to={item.href}
                  className="font-medium underline underline-offset-4"
                >
                  {item.label}
                </Link>
                {': '}
                {item.teamNames.length > 0 && (
                  <span>{item.teamNames.join(', ')}</span>
                )}
                {item.teamNames.length > 0 && privateLabel && (
                  <span> and </span>
                )}
                {privateLabel && <span>{privateLabel}</span>}
              </li>
            )
          })}
        </ul>
      </AlertDescription>
    </Alert>
  )
}
