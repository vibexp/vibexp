import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '@/lib/apiClientGenerated'

/** Per setting group, whether the team may use settings of its own. */
export type TeamOverridePolicy =
  components['schemas']['OrganizationTeamOverridePolicy']

/** Every member of the team may read it; only the organization changes it. */
export const teamOverridePolicyService = {
  get: (teamId: string): Promise<TeamOverridePolicy> =>
    unwrap(
      generatedClient.GET('/api/v1/{team_id}/settings/overrides', {
        params: { path: { team_id: teamId } },
      })
    ),
}
