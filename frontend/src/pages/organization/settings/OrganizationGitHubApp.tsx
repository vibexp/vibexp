import { Info } from 'lucide-react'
import { useMemo } from 'react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { GitHubConnectionManager } from '@/pages/teams/settings/integrations/github/GitHubConnectionManager'

import { organizationGitHubOwner } from './organizationGitHubOwner'

/** The GitHub App teams use when they have none of their own (#1765). */
export function OrganizationGitHubApp({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const owner = useMemo(
    () => organizationGitHubOwner(organization.id),
    [organization.id]
  )

  return (
    <GitHubConnectionManager
      owner={owner}
      title="GitHub App"
      description="Connect GitHub once for the teams of the organization."
      canManageApp
      notice={
        <Alert data-testid="organization-github-notice">
          <Info className="size-4" />
          <AlertTitle>
            Every member of a team that uses this App can read the repositories
            you select on GitHub, private ones included.
          </AlertTitle>
          <AlertDescription>
            Teams without a GitHub App of their own use this one, and all teams
            do if the organization does not let them override GitHub. Private
            workspaces never use it.
          </AlertDescription>
        </Alert>
      }
    />
  )
}
