import { generatedClient, unwrap } from '@/lib/apiClientGenerated'

export const organizationService = {
  /** Makes it the organization the user's next sign-in, on any device, opens. */
  async rememberLastOrganization(organizationId: string): Promise<void> {
    await unwrap(
      generatedClient.PUT('/api/v1/account/last-organization', {
        body: { organization_id: organizationId },
      })
    )
  },
}
