import { useState } from 'react'

import { useAnalytics } from '@/hooks'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { toast } from '@/lib/toast'
import type {
  GitHubConnectionApi,
  GitHubConnectionStatus,
} from '@/services/githubConnectionApi'
import { ANALYTICS_EVENTS } from '@/types/analytics'

interface UseGitHubDisconnectParams {
  api: GitHubConnectionApi
  status: GitHubConnectionStatus | null
  accountType: string | undefined
  onDisconnected: () => Promise<void>
}

export function useGitHubDisconnect({
  api,
  status,
  accountType,
  onDisconnected,
}: UseGitHubDisconnectParams) {
  const { trackEvent } = useAnalytics()
  const { handleError } = useErrorHandler()

  const [showDisconnectDialog, setShowDisconnectDialog] = useState(false)
  const [isDisconnecting, setIsDisconnecting] = useState(false)
  const [pendingUninstallId, setPendingUninstallId] = useState<number | null>(
    null
  )
  const [pendingAccountType, setPendingAccountType] = useState<
    string | undefined
  >(undefined)
  const [showUninstallStep, setShowUninstallStep] = useState(false)

  const handleDisconnect = async () => {
    const installationId = status?.installation_id ?? null

    try {
      setIsDisconnecting(true)
      await api.disconnect()
      setShowDisconnectDialog(false)
      await onDisconnected()
      toast.success('GitHub integration disconnected successfully')
      setPendingUninstallId(installationId)
      setPendingAccountType(accountType)
      setShowUninstallStep(true)
      trackEvent({
        event: ANALYTICS_EVENTS.GITHUB_DISCONNECTED,
        properties: { action_context: 'disconnect' },
      })
    } catch (error) {
      handleError(error, 'Failed to disconnect GitHub integration')
    } finally {
      setIsDisconnecting(false)
    }
  }

  const handleUninstallStepClose = () => {
    setShowUninstallStep(false)
    setPendingUninstallId(null)
    setPendingAccountType(undefined)
  }

  return {
    showDisconnectDialog,
    setShowDisconnectDialog,
    isDisconnecting,
    pendingUninstallId,
    pendingAccountType,
    showUninstallStep,
    handleDisconnect,
    handleUninstallStepClose,
  }
}
