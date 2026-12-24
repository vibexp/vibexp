import type { ReactNode } from 'react'
import { useEffect, useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { GitHubIcon } from '@/components/icons/GitHubIcon'
import { PageHeader } from '@/components/PageHeader'
import { Button } from '@/components/ui/button'
import { useAnalytics } from '@/hooks'
import { ANALYTICS_EVENTS } from '@/types/analytics'

import { GitHubAppConfigCard } from './app/GitHubAppConfigCard'
import { GitHubConnectionCard } from './GitHubConnectionCard'
import { GitHubInstallModal } from './GitHubInstallModal'
import type { GitHubOwner } from './githubOwner'
import { GitHubUninstallStepDialog } from './GitHubUninstallStepDialog'
import { useGitHubAppConfig } from './useGitHubAppConfig'
import { useGitHubConnection } from './useGitHubConnection'
import { useGitHubDisconnect } from './useGitHubDisconnect'

interface GitHubConnectionManagerProps {
  /** Memoize it: a new owner reloads everything. */
  owner: GitHubOwner
  title: string
  description: string
  /** Whether the viewer may change the App registration. */
  canManageApp: boolean
  /** The connected GitHub account's type, when the page knows it. */
  accountType?: string
  /** Shown under the header, before anything is connected and after. */
  notice?: ReactNode
  /** Shown while an active installation is connected. */
  children?: ReactNode
}

/**
 * The GitHub App of a team or an organization (#1765) and its installation:
 * register, install, disconnect.
 */
export function GitHubConnectionManager({
  owner,
  title,
  description,
  canManageApp,
  accountType,
  notice,
  children,
}: Readonly<GitHubConnectionManagerProps>) {
  const { trackEvent } = useAnalytics()
  const { appConfig, reload: loadAppConfig } = useGitHubAppConfig(owner.api)
  const { status, isLoading, reload, isLaunching, launchInstall } =
    useGitHubConnection(owner)
  const [showInstallModal, setShowInstallModal] = useState(false)

  const {
    showDisconnectDialog,
    setShowDisconnectDialog,
    isDisconnecting,
    pendingUninstallId,
    pendingAccountType,
    showUninstallStep,
    handleDisconnect,
    handleUninstallStepClose,
  } = useGitHubDisconnect({
    api: owner.api,
    status,
    accountType,
    onDisconnected: reload,
  })

  useEffect(() => {
    trackEvent({
      event: ANALYTICS_EVENTS.GITHUB_INTEGRATION_PAGE_VIEW,
      properties: { action_context: 'view' },
    })
  }, [trackEvent])

  // Distinguishes "loaded, and there is none" from "still loading": the install
  // affordance must not flash in before the answer is known.
  const hasAppConfig = Boolean(appConfig)

  return (
    <div className="space-y-6">
      <PageHeader
        title={title}
        description={description}
        actions={
          // Installing needs an App to install: without one the install URL has
          // no slug to point at and the callback would 409. An owner that has
          // not registered an App must never be offered "Connect GitHub" (#484).
          hasAppConfig &&
          !status?.installed && (
            <Button
              onClick={() => {
                setShowInstallModal(true)
              }}
            >
              <GitHubIcon className="mr-2 size-4" />
              Connect GitHub
            </Button>
          )
        }
      />

      {notice}

      {appConfig !== undefined && (
        <GitHubAppConfigCard
          owner={owner}
          config={appConfig}
          canManage={canManageApp}
          onChanged={loadAppConfig}
        />
      )}

      {hasAppConfig && (
        <GitHubConnectionCard
          status={status}
          notConnectedText={owner.text.notConnected}
          onDisconnect={() => {
            setShowDisconnectDialog(true)
          }}
          isLoading={isLoading}
        />
      )}

      {status?.installed && !status.suspended && children}

      <GitHubInstallModal
        isOpen={showInstallModal}
        onClose={() => {
          setShowInstallModal(false)
        }}
        onLaunch={() => {
          void launchInstall()
        }}
        isLaunching={isLaunching}
      />

      <ConfirmDialog
        open={showDisconnectDialog}
        onOpenChange={setShowDisconnectDialog}
        title="Disconnect GitHub Integration"
        description={owner.text.disconnectConsequence}
        confirmLabel="Disconnect"
        variant="destructive"
        loading={isDisconnecting}
        onConfirm={handleDisconnect}
      />

      <GitHubUninstallStepDialog
        isOpen={showUninstallStep}
        installationId={pendingUninstallId}
        onClose={handleUninstallStepClose}
        accountType={pendingAccountType}
      />
    </div>
  )
}
