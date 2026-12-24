import type {
  GitHubOwner,
  GitHubOwnerText,
} from '@/pages/teams/settings/integrations/github/githubOwner'
import { organizationGitHubConnectionApi } from '@/services/githubConnectionApi'

import { ORGANIZATION_GITHUB_PATH } from './organization-settings-cards'

const PAGE = 'Organization → Settings → GitHub App'

const ORGANIZATION_TEXT: GitHubOwnerText = {
  noApp:
    'The organization has no GitHub App yet. Register one and the teams without their own can use it.',
  app: 'The App the organization uses to reach GitHub.',
  notConnected: 'No GitHub account is connected to the organization.',
  removeConsequence:
    'The installation is disconnected, and the teams that use this App can no longer reach its repositories. What they imported stays. To restore access, register an App and install it again.',
  disconnectConsequence:
    'The teams that use this App can no longer reach its repositories. What they imported stays, and so does the App.',
  callbackStepTitle: '2. Point the App back at the organization',
  callbackStepScope:
    'It is where GitHub returns you once the install is authorized. The URL of a team’s GitHub page does not work here.',
  callback: {
    notConfigured: `The organization has no GitHub App. Register one under ${PAGE}, then install it.`,
    noOAuthCredentials: `The organization’s GitHub App has no OAuth credentials, so the installation cannot be verified. Add the App’s Client ID and secret under ${PAGE}, and enable “Request user authorization (OAuth) during installation” on GitHub.`,
    forbidden:
      'You are not allowed to connect this GitHub installation to the organization. It needs permission to change the organization’s settings, and access to the installation on GitHub. If you have both, check that the App’s Callback URL on GitHub is the one shown on this page.',
    missingCode: `GitHub did not return an authorization code, so this installation cannot be verified. Start the install again from ${PAGE}.`,
  },
}

/** The organization as the owner of a GitHub App (#1765). */
export function organizationGitHubOwner(organizationId: string): GitHubOwner {
  return {
    api: organizationGitHubConnectionApi(organizationId),
    // No organization id: the Organization area has no switcher and always
    // shows the user's own one. With a switcher this address would need the id.
    callbackUrl: `${window.location.origin}${ORGANIZATION_GITHUB_PATH}`,
    text: ORGANIZATION_TEXT,
  }
}
