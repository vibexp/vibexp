import { Info } from 'lucide-react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'

import type { GitHubAccess } from './githubAccess'

/** Why a team cannot add a GitHub App of its own (#1766). */
export function OrganizationManagedNotice({
  access,
}: Readonly<{ access: GitHubAccess }>) {
  if (access.privateWorkspace) {
    return (
      <Alert data-testid="github-managed-notice">
        <Info className="size-4" />
        <AlertTitle>
          GitHub is not available in this private workspace
        </AlertTitle>
        <AlertDescription>
          Your organization does not let teams use a GitHub App of their own,
          and a private workspace never uses the organization&apos;s.
        </AlertDescription>
      </Alert>
    )
  }
  return (
    <Alert data-testid="github-managed-notice">
      <Info className="size-4" />
      <AlertTitle>
        Your organization sets the GitHub App for its teams
      </AlertTitle>
      <AlertDescription>
        {access.hasAppInUse
          ? 'Teams cannot use one of their own. An organization owner or admin can change this.'
          : 'It has not set one up yet, and teams cannot use one of their own. Ask an organization owner or admin.'}
      </AlertDescription>
    </Alert>
  )
}
