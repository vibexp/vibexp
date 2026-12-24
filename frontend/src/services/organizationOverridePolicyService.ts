import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '../lib/apiClientGenerated'

/** Per setting group, whether teams may use settings of their own. */
export type OrganizationOverridePolicy =
  components['schemas']['OrganizationTeamOverridePolicy']
export type OverrideGroup = keyof OrganizationOverridePolicy

const PATH = '/api/v1/organizations/{organization_id}/settings/overrides'

/** Both operations need `org.settings.update`. */
class OrganizationOverridePolicyService {
  async get(organizationId: string): Promise<OrganizationOverridePolicy> {
    return unwrap(
      generatedClient.GET(PATH, {
        params: { path: { organization_id: organizationId } },
      })
    )
  }

  /**
   * Changes one group. The API only replaces the whole policy, so this reads it
   * first: sending the one on screen would undo what another admin changed in
   * the meantime. Nothing is written when that read fails.
   */
  async setGroup(
    organizationId: string,
    group: OverrideGroup,
    allowed: boolean
  ): Promise<OrganizationOverridePolicy> {
    const current = await this.get(organizationId)
    return unwrap(
      generatedClient.PUT(PATH, {
        params: { path: { organization_id: organizationId } },
        body: { ...current, [group]: allowed },
      })
    )
  }
}

export const organizationOverridePolicyService =
  new OrganizationOverridePolicyService()
