import type { ReactNode } from 'react'
import { useEffect, useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { GitHubIcon } from '@/components/icons/GitHubIcon'
import { PageHeader } from '@/components/PageHeader'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { useAnalytics } from '@/hooks'
import { ANALYTICS_EVENTS } from '@/types/analytics'

import { githubAccessOf } from './githubAccess'
import { GitHubConnectionSkeleton } from './GitHubConnectionCard'
import { GitHubInstallModal } from './GitHubInstallModal'
import type { GitHubOwner } from './githubOwner'
import { GitHubSetupSections } from './GitHubSetupSections'
import { GitHubUninstallStepDialog } from './GitHubUninstallStepDialog'
import { useGitHubConnection } from './useGitHubConnection'
import { useGitHubDisconnect } from './useGitHubDisconnect'
import { useGitHubSetup } from './useGitHubSetup'

interface GitHubConnectionManagerProps {
  /** Memoize it: a new owner reloads everything. */
  owner: GitHubOwner
  title: string
  description: string
  /** Whether the viewer may change the App and its installation. */
  canManageApp: boolean
  /** The connected GitHub account's type, when the page knows it. */
  accountType?: string
  /** Shown under the header, before anything is connected and after. */
  notice?: ReactNode
  /** Team settings are read-only and legacy (#2003); only removing/disconnecting stays enabled. */
  readOnlyLegacy?: boolean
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
  readOnlyLegacy = false,
  children,
}: Readonly<GitHubConnectionManagerProps>) {
  const { trackEvent } = useAnalytics()
  const { setup, isLoading, loadFailed, reload } = useGitHubSetup(owner.api)
  const { isLaunching, launchInstall } = useGitHubConnection(owner, reload)
  const status = setup?.status ?? null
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

  // Installing needs an App to install: without one the install URL has no slug
  // to point at and the callback would 409. An owner that has not registered an
  // App must never be offered "Connect GitHub" (#484).
  const canConnect =
    !readOnlyLegacy &&
    canManageApp &&
    setup?.app &&
    githubAccessOf(setup.status).canUseOwnApp &&
    !setup.status.installed

  return (
    <div className="space-y-6">
      <PageHeader
        title={title}
        description={description}
        actions={
          canConnect && (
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

      {!setup && !loadFailed && <GitHubConnectionSkeleton />}

      {loadFailed && (
        <Alert variant="destructive" data-testid="github-status-error">
          <AlertTitle>Couldn&apos;t load the GitHub connection</AlertTitle>
          <AlertDescription className="space-y-3">
            {setup && <p>What you see below may be out of date.</p>}
            <Button
              variant="outline"
              size="sm"
              disabled={isLoading}
              onClick={() => {
                void reload()
              }}
            >
              Try again
            </Button>
          </AlertDescription>
        </Alert>
      )}

      {setup && (
        <GitHubSetupSections
          owner={owner}
          setup={setup}
          canManageApp={canManageApp}
          readOnlyLegacy={readOnlyLegacy}
          isLoading={isLoading}
          reload={reload}
          onDisconnect={() => {
            setShowDisconnectDialog(true)
          }}
        >
          {children}
        </GitHubSetupSections>
      )}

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
