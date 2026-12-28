import { useCallback, useMemo, useState } from 'react'

import { hasTeamContentAccess, usePermissions } from '@/hooks/usePermissions'
import type { Team } from '@/services/teamService'

import { GitHubConnectionManager } from './GitHubConnectionManager'
import { teamGitHubOwner } from './githubOwner'
import { TeamRepositories } from './TeamRepositories'

/**
 * `team` is the team `TeamScopeLayout` resolved from the URL (#584).
 *
 * This page is the reason #584 was not merely cosmetic. Every other relocated
 * settings page only *reads* on mount, so keying on the ambient team cost one
 * wasted request that self-corrected. Here the install callback also fires from
 * a mount effect: React runs child effects before parent effects, so on a cold
 * deep-link back from GitHub the ambient team was still the previously
 * persisted one, the POST went to the wrong team, the backend rejected it 403
 * ("State parameter does not match team"), and the catch arm called
 * `clearCallbackParams()` — destroying the params before the ambient team
 * caught up. The install could not complete and had to be restarted.
 *
 * The layout guarantees a team inside the scope, which is why there are no
 * `!team` guards below.
 */
export function GitHubIntegration({ team }: Readonly<{ team: Team }>) {
  // Gated on the URL's team for the same reason, so the manage affordance can
  // never reflect the previous team's role.
  const { can } = usePermissions(team)
  // The repository list is content (`surface_registry.go`): an organization
  // admin managing a team they are not in (#1817) configures the connection
  // but never lists or imports repositories.
  const canListRepositories = hasTeamContentAccess(team)
  const owner = useMemo(() => teamGitHubOwner(team.id), [team.id])
  // Kept with its team: the page stays mounted when the URL's team changes.
  const [account, setAccount] = useState<{ teamId: string; type?: string }>()
  const handleAccountType = useCallback(
    (type?: string) => {
      setAccount({ teamId: team.id, type })
    },
    [team.id]
  )

  return (
    <GitHubConnectionManager
      // Another team starts from scratch: never this team's App under its URL.
      key={team.id}
      owner={owner}
      title="GitHub Integration"
      description="Connect GitHub repositories to your team workspace."
      canManageApp={can('team.update')}
      readOnlyLegacy
      accountType={account?.teamId === team.id ? account.type : undefined}
    >
      {canListRepositories && (
        <TeamRepositories teamId={team.id} onAccountType={handleAccountType} />
      )}
    </GitHubConnectionManager>
  )
}
