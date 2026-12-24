import type { GitHubConnectionStatus } from '@/services/githubConnectionApi'

/** What the viewer's team or organization may do with GitHub (#1766). */
export interface GitHubAccess {
  /** The App in use is the organization's, seen from a team. */
  inherited: boolean
  /**
   * Whether the owner may register, change or connect an App of its own. A team
   * may not while its organization does not allow it; removing always works.
   */
  canUseOwnApp: boolean
  /** A private workspace never uses the organization's App. */
  privateWorkspace: boolean
  /** Whether any App is in use. Always true for an organization's own page. */
  hasAppInUse: boolean
}

/**
 * Only a team's status says whose App is in use. An organization is always the
 * owner of its own.
 */
export function githubAccessOf(status: GitHubConnectionStatus): GitHubAccess {
  if (status.source === undefined) {
    return {
      inherited: false,
      canUseOwnApp: true,
      privateWorkspace: false,
      hasAppInUse: true,
    }
  }
  return {
    inherited: status.source === 'organization',
    canUseOwnApp: status.team_override_allowed === true,
    privateWorkspace: status.inherits_organization_app === false,
    hasAppInUse: status.source !== null,
  }
}
