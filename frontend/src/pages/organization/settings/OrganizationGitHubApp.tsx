import { Info } from 'lucide-react'
import { useMemo, useState } from 'react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { GitHubConnectionManager } from '@/pages/teams/settings/integrations/github/GitHubConnectionManager'

import { OrganizationSettingMigrationBanner } from './migration/OrganizationSettingMigrationBanner'
import { organizationGitHubOwner } from './organizationGitHubOwner'

/** The GitHub App teams use when they have none of their own (#1765, #2001). */
export function OrganizationGitHubApp({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const [reloadKey, setReloadKey] = useState(0)
  const owner = useMemo(
    () => organizationGitHubOwner(organization.id),
    [organization.id]
  )

  return (
    <GitHubConnectionManager
      key={`${organization.id}-${String(reloadKey)}`}
      owner={owner}
      title="GitHub App"
      description="Connect GitHub once for the teams of the organization."
      canManageApp
      notice={
        <div className="space-y-4">
          <OrganizationSettingMigrationBanner
            organization={organization}
            group="github"
            onMigrated={() => {
              setReloadKey(k => k + 1)
            }}
          />
          <Alert data-testid="organization-github-notice">
            <Info className="size-4" />
            <AlertTitle>
              Every member of a team that uses this App can read the
              repositories you select on GitHub, private ones included.
            </AlertTitle>
            <AlertDescription>
              Teams without a GitHub App of their own use this one, and all
              teams do if the organization does not let them override GitHub.
              Private workspaces never use it.
            </AlertDescription>
          </Alert>
        </div>
      }
    />
  )
}
