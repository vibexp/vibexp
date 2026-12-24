import type { GitHubConnectionApi } from '@/services/githubConnectionApi'
import { teamGitHubConnectionApi } from '@/services/githubConnectionApi'

import { githubCallbackUrlFor } from './app/githubCallbackUrl'

/** What to tell someone whose return from GitHub did not end in a connection. */
export interface GitHubCallbackMessages {
  notConfigured: string
  noOAuthCredentials: string
  forbidden: string
  missingCode: string
}

/** The wording that differs between a team's and an organization's App. */
export interface GitHubOwnerText {
  /** The setup card's description while there is no App. */
  noApp: string
  /** The App card's description. */
  app: string
  /** The connection card's description while nothing is connected. */
  notConnected: string
  /** What removing the App costs. */
  removeConsequence: string
  /** What disconnecting costs. */
  disconnectConsequence: string
  /** Step 2 of the setup guide. */
  callbackStepTitle: string
  callbackStepScope: string
  /** A note under step 2, for owners that had an older callback URL. */
  callbackStepNote?: string
  callback: GitHubCallbackMessages
}

/**
 * Who a GitHub App belongs to: a team, or an organization (#1765). The App form
 * and the install flow get everything that depends on it from here.
 */
export interface GitHubOwner {
  api: GitHubConnectionApi
  /** Where GitHub returns the admin after an install. */
  callbackUrl: string
  text: GitHubOwnerText
}

const TEAM_TEXT: GitHubOwnerText = {
  noApp:
    'This team has no GitHub App yet. Each team brings its own App, so its repositories stay under its own control.',
  app: 'The App this team uses to reach GitHub.',
  notConnected: 'No GitHub account connected to this team workspace.',
  removeConsequence:
    "The team's installations are disconnected and its repositories become unreachable from VibeXP. You will need to register an App and install it again to restore the integration.",
  disconnectConsequence:
    'Are you sure you want to disconnect GitHub? You will lose access to all connected repositories and GitHub-powered features.',
  callbackStepTitle: '2. Point the App back at this team',
  callbackStepScope:
    'It is where GitHub returns the admin once the install is authorized, and it is specific to this team — no other team’s URL will work.',
  callbackStepNote:
    'Already have an App from before this page moved? Its Callback URL still points at the old location, and installs against it fail silently — update it to the value above.',
  callback: {
    notConfigured:
      'This team has no GitHub App configured. Register one under the team’s Settings → GitHub Integration, then install it.',
    noOAuthCredentials:
      'This team’s GitHub App has no OAuth credentials, so the installation cannot be verified. Add the App’s Client ID and secret under the team’s Settings → GitHub Integration, and enable “Request user authorization (OAuth) during installation” on GitHub.',
    forbidden:
      'You are not allowed to connect this GitHub installation to this team. It needs permission to manage the team, and access to the installation on GitHub. If you have both, check that the App’s Callback URL on GitHub is the one shown on this page.',
    missingCode:
      'GitHub did not return an authorization code, so this installation cannot be verified. Start the install again from the team’s Settings → GitHub Integration.',
  },
}

export function teamGitHubOwner(teamId: string): GitHubOwner {
  return {
    api: teamGitHubConnectionApi(teamId),
    callbackUrl: githubCallbackUrlFor(teamId),
    text: TEAM_TEXT,
  }
}
