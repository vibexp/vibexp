import type { components } from '@vibexp/api-client'

import { generatedClient, unwrap } from '../lib/apiClientGenerated'
import type {
  CreateGitHubAppConfigRequest,
  GitHubAppConfigResponse,
  UpdateGitHubAppConfigRequest,
  ValidateGitHubAppConfigResponse,
} from './githubAppConfigService'
import { githubAppConfigService } from './githubAppConfigService'
import type {
  GitHubCallbackResponse,
  GitHubInstallCallbackRequest,
  GitHubInstallUrlResponse,
} from './githubIntegrationService'
import { githubIntegrationService } from './githubIntegrationService'

/**
 * The installation. Only a team's answer says whose App is in use and whether
 * the team may use its own.
 */
export type GitHubConnectionStatus =
  components['schemas']['OrganizationGitHubInstallationStatus'] &
    Partial<
      Pick<
        components['schemas']['GitHubInstallationStatus'],
        'source' | 'team_override_allowed' | 'inherits_organization_app'
      >
    >

/** The registered App, without whose it is. */
export type GitHubAppRegistration = Omit<GitHubAppConfigResponse, 'team_id'>

/**
 * The GitHub App and installation of one owner. A team and an organization
 * (#1765) have the same operations on different paths, so the App form and the
 * install flow are written against this and work for both. Repositories are not
 * part of it: only a team can list and import them.
 */
export interface GitHubConnectionApi {
  getStatus: () => Promise<GitHubConnectionStatus>
  getInstallUrl: () => Promise<GitHubInstallUrlResponse>
  handleCallback: (
    request: GitHubInstallCallbackRequest
  ) => Promise<GitHubCallbackResponse>
  disconnect: () => Promise<void>
  /** Rejects with `GITHUB_APP_NOT_CONFIGURED` when there is no App. */
  getApp: () => Promise<GitHubAppRegistration>
  /** The only answer that carries the webhook secret. */
  createApp: (
    request: CreateGitHubAppConfigRequest
  ) => Promise<GitHubAppRegistration & { webhook_secret: string }>
  /** An omitted secret keeps the stored one. */
  updateApp: (
    request: UpdateGitHubAppConfigRequest
  ) => Promise<GitHubAppRegistration>
  removeApp: () => Promise<void>
  validateApp: () => Promise<ValidateGitHubAppConfigResponse>
  rotateWebhookToken: () => Promise<GitHubAppRegistration>
}

export function teamGitHubConnectionApi(teamId: string): GitHubConnectionApi {
  return {
    getStatus: () => githubIntegrationService.getStatus(teamId),
    getInstallUrl: () => githubIntegrationService.getInstallUrl(teamId),
    handleCallback: request =>
      githubIntegrationService.handleCallback(teamId, request),
    disconnect: () => githubIntegrationService.disconnect(teamId),
    getApp: () => githubAppConfigService.getAppConfig(teamId),
    createApp: request =>
      githubAppConfigService.createAppConfig(teamId, request),
    updateApp: request =>
      githubAppConfigService.updateAppConfig(teamId, request),
    removeApp: () => githubAppConfigService.deleteAppConfig(teamId),
    validateApp: () => githubAppConfigService.validateAppConfig(teamId),
    rotateWebhookToken: () => githubAppConfigService.rotateWebhookToken(teamId),
  }
}

/** Every operation needs `org.settings.update`, reading included. */
export function organizationGitHubConnectionApi(
  organizationId: string
): GitHubConnectionApi {
  const params = { path: { organization_id: organizationId } }
  return {
    getStatus: () =>
      unwrap(
        generatedClient.GET(
          '/api/v1/organizations/{organization_id}/settings/integrations/github/status',
          { params }
        )
      ),
    getInstallUrl: () =>
      unwrap(
        generatedClient.GET(
          '/api/v1/organizations/{organization_id}/settings/integrations/github/install-url',
          { params }
        )
      ),
    handleCallback: request =>
      unwrap(
        generatedClient.POST(
          '/api/v1/organizations/{organization_id}/settings/integrations/github/callback',
          { params, body: request }
        )
      ),
    disconnect: async () => {
      await unwrap(
        generatedClient.DELETE(
          '/api/v1/organizations/{organization_id}/settings/integrations/github/disconnect',
          { params }
        )
      )
    },
    getApp: () =>
      unwrap(
        generatedClient.GET(
          '/api/v1/organizations/{organization_id}/settings/integrations/github/app',
          { params }
        )
      ),
    createApp: request =>
      unwrap(
        generatedClient.POST(
          '/api/v1/organizations/{organization_id}/settings/integrations/github/app',
          { params, body: request }
        )
      ),
    updateApp: request =>
      unwrap(
        generatedClient.PUT(
          '/api/v1/organizations/{organization_id}/settings/integrations/github/app',
          { params, body: request }
        )
      ),
    removeApp: async () => {
      await unwrap(
        generatedClient.DELETE(
          '/api/v1/organizations/{organization_id}/settings/integrations/github/app',
          { params }
        )
      )
    },
    validateApp: () =>
      unwrap(
        generatedClient.POST(
          '/api/v1/organizations/{organization_id}/settings/integrations/github/app/validate',
          { params }
        )
      ),
    rotateWebhookToken: () =>
      unwrap(
        generatedClient.POST(
          '/api/v1/organizations/{organization_id}/settings/integrations/github/app/rotate-webhook-token',
          { params }
        )
      ),
  }
}
