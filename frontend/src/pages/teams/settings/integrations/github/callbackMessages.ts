import { ApiError } from '@/types/errors'

import type { GitHubCallbackMessages } from './githubOwner'

/**
 * Messages for the install-callback failure arms (#485).
 *
 * The callback is the one step where several genuinely different things can go
 * wrong, and they need genuinely different actions: one is "ask someone else",
 * one is "disconnect it elsewhere", one is "finish configuring your App", and
 * one is "your App is missing its OAuth credentials". Collapsing them into
 * "Failed to complete GitHub installation" — which is what happened before —
 * leaves the admin with nothing to do but retry, which never helps.
 */
export function describeCallbackFailure(
  error: unknown,
  messages: GitHubCallbackMessages
): string {
  if (!(error instanceof ApiError)) {
    return 'Failed to complete the GitHub installation. Please try again.'
  }

  switch (error.code) {
    case 'installation_already_connected':
      return 'This GitHub account is already connected to another team or organization in VibeXP. It can only be connected once — disconnect it there first.'

    case 'installation_not_authorized':
      return 'Your GitHub account cannot administer this installation. Ask someone who can install the App on that organization to complete the connection.'

    case 'GITHUB_APP_NOT_CONFIGURED':
      return messages.notConfigured

    case 'github_user_auth_not_configured':
      return messages.noOAuthCredentials

    case 'TEAM_OVERRIDE_NOT_ALLOWED':
      return 'Your organization does not let teams use a GitHub App of their own, so nothing was connected.'

    default:
      break
  }

  // Fall back on status: a 403 is either a missing permission, or a state made
  // for another owner, which is what a wrong Callback URL on GitHub leads to.
  if (error.status === 403) {
    return messages.forbidden
  }

  return 'Failed to complete the GitHub installation. Please try again.'
}
