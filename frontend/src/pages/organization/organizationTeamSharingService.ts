import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '@/lib/apiClientGenerated'

export type OrganizationTeamSharing =
  components['schemas']['OrganizationTeamSharing']
export type TeamSharingMode = components['schemas']['TeamSharingMode']
export type UpdateOrganizationTeamSharingRequest =
  components['schemas']['UpdateOrganizationTeamSharingRequest']

/**
 * Human-readable sharing label for badges in the organization portal (#1713).
 * Returns `null` when sharing is off so callers can render a quiet placeholder.
 */
export function formatTeamSharingLabel(
  sharing: Pick<OrganizationTeamSharing, 'mode' | 'target_team_ids'> | undefined
): string | null {
  if (!sharing || sharing.mode === 'off') return null
  if (sharing.mode === 'all') return 'Shared · All teams'
  const count = sharing.target_team_ids.length
  const noun = count === 1 ? 'team' : 'teams'
  return `Shared · ${String(count)} ${noun}`
}

/**
 * Organization team sharing endpoints (#1705, #1713). Both operations are
 * authorized server-side on `org.team.manage`.
 */
export const organizationTeamSharingService = {
  get(
    organizationId: string,
    teamId: string
  ): Promise<OrganizationTeamSharing> {
    return unwrap(
      generatedClient.GET(
        '/api/v1/organizations/{organization_id}/teams/{team_id}/sharing',
        {
          params: {
            path: { organization_id: organizationId, team_id: teamId },
          },
        }
      )
    )
  },

  update(
    organizationId: string,
    teamId: string,
    body: UpdateOrganizationTeamSharingRequest
  ): Promise<OrganizationTeamSharing> {
    return unwrap(
      generatedClient.PUT(
        '/api/v1/organizations/{organization_id}/teams/{team_id}/sharing',
        {
          params: {
            path: { organization_id: organizationId, team_id: teamId },
          },
          body,
        }
      )
    )
  },
}
