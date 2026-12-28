import { AlertTriangle, Info } from 'lucide-react'
import { Link } from 'react-router'

import { StatusBadge } from '@/components/StatusBadge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { useOrganizationPermissions } from '@/hooks/useOrganizationPermissions'
import type { SettingSource } from '@/lib/settingInheritance'

/**
 * Names the level a setting in effect comes from (#1766, #2003).
 *
 * On team settings pages (`ownSource === 'team'`), a team's own value is also
 * labelled as legacy so the page always states whose value is in effect.
 */
export function SettingSourceBadge({
  source,
  ownSource,
}: Readonly<{ source: SettingSource; ownSource: SettingSource }>) {
  if (source === 'team' && ownSource === 'team') {
    return <StatusBadge tone="warning">Legacy (team)</StatusBadge>
  }
  if (source === ownSource) return null
  return source === 'organization' ? (
    <StatusBadge tone="neutral">From organization</StatusBadge>
  ) : (
    <Badge variant="secondary">Using instance defaults</Badge>
  )
}

/** Says why settings cannot be changed here; nothing when they can. */
export function ReadOnlyReason({
  canEdit,
  overrideAllowed,
}: Readonly<{ canEdit: boolean; overrideAllowed: boolean }>) {
  if (canEdit && overrideAllowed) return null
  return (
    <p className="text-muted-foreground text-sm">
      {overrideAllowed
        ? 'Only team owners and admins can change these settings.'
        : 'Your organization sets this for its teams. Only its owners and admins can change it.'}
    </p>
  )
}

export interface TeamLegacySettingsNoticeProps {
  /** Whether the team currently stores a legacy value of its own. */
  hasOwnValue: boolean
  /** Whether the team's own value is still in effect (not yet switched). */
  inUse: boolean
  /** Matching organization settings page path, e.g. `/organization/settings/search`. */
  organizationPath: string
  /** Link text suffix, e.g. `organization search settings`. */
  organizationLabel: string
  /** True on a private workspace's GitHub page: GitHub stops at the switch. */
  privateWorkspaceGitHub?: boolean
  /** Optional id for aria-describedby on read-only fieldsets. */
  id?: string
}

/**
 * Explains that team-level settings are read-only and managed by the
 * organization (#2003):
 *
 * - While the team has a stored value of its own that is still in use: shows a
 *   legacy warning explaining it will be replaced by the organization's.
 * - Once switched or when the team has no stored value of its own: shows an
 *   informational notice that the setting is managed by the organization.
 * - Organization owners and admins get a direct link to the matching
 *   organization page; others are told to ask an organization owner or admin.
 */
export function TeamLegacySettingsNotice({
  hasOwnValue,
  inUse,
  organizationPath,
  organizationLabel,
  privateWorkspaceGitHub = false,
  id,
}: Readonly<TeamLegacySettingsNoticeProps>) {
  const { can } = useOrganizationPermissions()
  const canManageOrganization = can('org.settings.update')

  const orgGuidance = canManageOrganization ? (
    <p className="mt-2">
      <Link
        to={organizationPath}
        className="font-medium underline underline-offset-4"
      >
        Manage in {organizationLabel}
      </Link>
    </p>
  ) : (
    <p className="mt-2">
      Ask an organization owner or admin to configure this at the organization
      level.
    </p>
  )

  if (hasOwnValue && inUse) {
    return (
      <Alert
        id={id}
        data-testid="team-legacy-warning"
        className="border-warning/30 bg-warning-subtle text-foreground [&>svg]:text-warning"
      >
        <AlertTriangle className="size-4" />
        <AlertTitle>Legacy team setting — read-only</AlertTitle>
        <AlertDescription>
          <p>
            Team settings are legacy and can no longer be changed here. This
            team&apos;s own setting is still in use for now, and will be
            replaced by your organization&apos;s settings.
            {privateWorkspaceGitHub
              ? ' Private workspaces never use the organization’s GitHub App, so GitHub will stop working here once your organization switches.'
              : ''}
          </p>
          {orgGuidance}
        </AlertDescription>
      </Alert>
    )
  }

  if (privateWorkspaceGitHub) {
    return (
      <Alert id={id} data-testid="team-managed-by-org-notice">
        <Info className="size-4" />
        <AlertTitle>
          GitHub is not available in this private workspace
        </AlertTitle>
        <AlertDescription>
          <p>
            Your organization manages GitHub settings, and a private workspace
            never uses the organization&apos;s GitHub App.
            {hasOwnValue
              ? ' The legacy GitHub App stored below is no longer in use and can be removed.'
              : ''}
          </p>
          {orgGuidance}
        </AlertDescription>
      </Alert>
    )
  }

  return (
    <Alert id={id} data-testid="team-managed-by-org-notice">
      <Info className="size-4" />
      <AlertTitle>Managed by your organization</AlertTitle>
      <AlertDescription>
        <p>
          {hasOwnValue
            ? "Your organization's setting is in effect. This team's legacy value below is no longer in use and can be removed."
            : 'This setting is managed at the organization level and cannot be created or changed here.'}
        </p>
        {orgGuidance}
      </AlertDescription>
    </Alert>
  )
}
