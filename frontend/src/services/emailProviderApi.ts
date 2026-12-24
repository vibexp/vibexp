import type { components } from '@vibexp/api-client'

import type { Inheritance } from '@/lib/settingInheritance'

import { generatedClient, unwrap } from '../lib/apiClientGenerated'
import {
  emailProviderService,
  type EmailProviderType,
  type TeamEmailProviderResponse,
  type TeamEmailProviderTestResponse,
  type UpsertTeamEmailProviderRequest,
} from './emailProviderService'

/** An email provider and the state of its delivery, for a team or an organization. */
export type EmailProviderView = Omit<
  TeamEmailProviderResponse,
  'team_override_allowed' | 'organization_defaults'
> &
  Inheritance<components['schemas']['EmailSenderIdentity']>

/**
 * The email provider operations of one owner. A team and an organization (#1764)
 * have the same ones on different paths, so the page is written against this and
 * works for both.
 */
export interface EmailProviderApi {
  get: () => Promise<EmailProviderView>
  save: (request: UpsertTeamEmailProviderRequest) => Promise<EmailProviderView>
  remove: () => Promise<void>
  /**
   * Sends with `request` and saves nothing. A team must send the credential;
   * an organization may leave it out to use the stored one.
   */
  test: (
    request: UpsertTeamEmailProviderRequest
  ) => Promise<TeamEmailProviderTestResponse>
}

export function teamEmailProviderApi(teamId: string): EmailProviderApi {
  return {
    get: () => emailProviderService.getEmailProvider(teamId),
    save: request => emailProviderService.upsertEmailProvider(teamId, request),
    remove: () => emailProviderService.deleteEmailProvider(teamId),
    test: request => emailProviderService.testEmailProvider(teamId, request),
  }
}

// The organization's response names absent fields as null where the team's
// leaves them out, and types the provider as a plain string.
const organizationView = (
  provider: components['schemas']['OrganizationEmailProviderResponse']
): EmailProviderView => ({
  configured: provider.configured,
  source: provider.source,
  effective_from_address: provider.effective_from_address,
  provider_type: provider.provider_type as EmailProviderType | null,
  has_credential: provider.has_credential,
  from_address: provider.from_address ?? undefined,
  from_name: provider.from_name,
  reply_to: provider.reply_to,
  settings: provider.settings ?? undefined,
  is_healthy: provider.is_healthy ?? undefined,
  last_success_at: provider.last_success_at,
  last_error: provider.last_error,
  last_error_at: provider.last_error_at,
})

/** Every operation needs `org.settings.update`, reading included. */
export function organizationEmailProviderApi(
  organizationId: string
): EmailProviderApi {
  const params = { path: { organization_id: organizationId } }
  return {
    get: async () =>
      organizationView(
        await unwrap(
          generatedClient.GET(
            '/api/v1/organizations/{organization_id}/settings/email-provider',
            { params }
          )
        )
      ),
    save: async request =>
      organizationView(
        await unwrap(
          generatedClient.PUT(
            '/api/v1/organizations/{organization_id}/settings/email-provider',
            { params, body: request }
          )
        )
      ),
    remove: async () => {
      await unwrap(
        generatedClient.DELETE(
          '/api/v1/organizations/{organization_id}/settings/email-provider',
          { params }
        )
      )
    },
    test: request =>
      unwrap(
        generatedClient.POST(
          '/api/v1/organizations/{organization_id}/settings/email-provider/test',
          { params, body: request }
        )
      ),
  }
}
