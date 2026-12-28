import type { ReactNode } from 'react'
import { Fragment } from 'react'

import { TeamLegacySettingsNotice } from '@/components/settings/SettingSource'

import { GitHubAppConfigCard } from './app/GitHubAppConfigCard'
import { githubAccessOf } from './githubAccess'
import { GitHubConnectionCard } from './GitHubConnectionCard'
import type { GitHubOwner } from './githubOwner'
import { OrganizationManagedNotice } from './OrganizationManagedNotice'
import type { GitHubSetup } from './useGitHubSetup'

interface GitHubSetupSectionsProps {
  owner: GitHubOwner
  setup: GitHubSetup
  canManageApp: boolean
  readOnlyLegacy?: boolean
  isLoading: boolean
  reload: () => Promise<void>
  onDisconnect: () => void
  /** Shown while an active installation is connected. */
  children?: ReactNode
}

/** Whose GitHub App is in use, its connection, and the owner's own App. */
export function GitHubSetupSections({
  owner,
  setup,
  canManageApp,
  readOnlyLegacy = false,
  isLoading,
  reload,
  onDisconnect,
  children,
}: Readonly<GitHubSetupSectionsProps>) {
  const { app, status } = setup
  const access = githubAccessOf(status)

  const connectionCard = (
    <GitHubConnectionCard
      status={status}
      notConnectedText={owner.text.notConnected}
      inherited={access.inherited}
      readOnlyLegacy={readOnlyLegacy}
      canManage={canManageApp}
      onDisconnect={onDisconnect}
      isLoading={isLoading}
    />
  )
  const content = status.installed && !status.suspended && (
    // Another installation is another list of repositories.
    <Fragment key={status.installation_id}>{children}</Fragment>
  )
  // Without an App of its own, the owner gets the setup guide, unless there is
  // nothing the viewer could set up (or this is a legacy read-only team page).
  const showSetupGuide =
    !readOnlyLegacy &&
    access.canUseOwnApp &&
    (canManageApp || !access.inherited)

  return (
    <>
      {readOnlyLegacy ? (
        <TeamLegacySettingsNotice
          hasOwnValue={app !== null}
          inUse={access.canUseOwnApp}
          organizationPath="/organization/settings/github"
          organizationLabel="organization GitHub App settings"
          privateWorkspaceGitHub={access.privateWorkspace}
        />
      ) : (
        !access.canUseOwnApp && <OrganizationManagedNotice access={access} />
      )}

      {access.inherited && (
        <>
          {connectionCard}
          {/* Above the setup guide, which is optional and long here. */}
          {content}
        </>
      )}

      {(app !== null || showSetupGuide) && (
        <GitHubAppConfigCard
          owner={owner}
          config={app}
          access={access}
          canManage={canManageApp}
          readOnlyLegacy={readOnlyLegacy}
          onChanged={reload}
        />
      )}

      {!access.inherited && app && access.canUseOwnApp && connectionCard}
      {!access.inherited && content}
    </>
  )
}
