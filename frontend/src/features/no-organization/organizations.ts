import { generatedClient, unwrap } from '@/lib/apiClientGenerated'

/**
 * Lists the organizations the signed-in user belongs to. Unlike `/auth/me`,
 * whose `organizations` reads `[]` when its lookup fails (#1736), this call
 * propagates the error, so it is what confirms that a user really has no
 * organization.
 */
export async function listMyOrganizations() {
  const response = await unwrap(
    generatedClient.GET('/api/v1/organizations', {})
  )
  return response.organizations
}
