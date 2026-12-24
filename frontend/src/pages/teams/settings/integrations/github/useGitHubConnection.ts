import { useCallback, useEffect, useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router'

import { useAnalytics } from '@/hooks'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { toast } from '@/lib/toast'
import type { GitHubConnectionStatus } from '@/services/githubConnectionApi'
import type { GitHubInstallCallbackRequest } from '@/services/githubIntegrationService'
import { ANALYTICS_EVENTS } from '@/types/analytics'
import { safeRedirect } from '@/utils/urlValidation'

import { describeCallbackFailure } from './callbackMessages'
import type { GitHubOwner } from './githubOwner'

interface UseGitHubConnectionResult {
  status: GitHubConnectionStatus | null
  isLoading: boolean
  reload: () => Promise<void>
  isLaunching: boolean
  /** Sends the browser to GitHub to install the App. */
  launchInstall: () => Promise<void>
}

/**
 * The installation of an owner's GitHub App: its status, the way to GitHub, and
 * the way back. GitHub returns the admin to the page this hook runs on, with
 * the installation in the query string.
 */
export function useGitHubConnection(
  owner: GitHubOwner
): UseGitHubConnectionResult {
  const { api, text } = owner
  const navigate = useNavigate()
  const location = useLocation()
  const [searchParams] = useSearchParams()
  const { trackEvent } = useAnalytics()
  const { handleError } = useErrorHandler()

  const [status, setStatus] = useState<GitHubConnectionStatus | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [isLaunching, setIsLaunching] = useState(false)

  const reload = useCallback(async () => {
    try {
      setIsLoading(true)
      setStatus(await api.getStatus())
    } catch (error) {
      handleError(error, 'Failed to load GitHub integration status')
    } finally {
      setIsLoading(false)
    }
  }, [api, handleError])

  // Drops the callback query params while staying on whatever path this page is
  // mounted at. Deliberately NOT a hardcoded route: the intent is "strip the
  // consumed params", and this page has already moved once (#541) — a literal
  // path silently redirects into a 404 the next time it moves.
  const clearCallbackParams = useCallback(() => {
    void navigate(location.pathname, { replace: true })
  }, [navigate, location.pathname])

  const handleCallback = useCallback(
    async (data: GitHubInstallCallbackRequest) => {
      try {
        const response = await api.handleCallback(data)

        clearCallbackParams()
        await reload()
        if (response.reconnected) {
          toast.success('Reconnected to existing GitHub installation')
        } else {
          toast.success('GitHub integration connected successfully')
        }

        trackEvent({
          event: ANALYTICS_EVENTS.GITHUB_CONNECTED,
          properties: {
            installation_id: data.installation_id,
            action_context: 'connect',
          },
        })
      } catch (error) {
        // Shown directly rather than through handleError: that helper ignores
        // its defaultMessage for Error/ApiError and renders the server's own
        // `detail`, which is exactly the generic text these arms exist to
        // replace.
        toast.error(describeCallbackFailure(error, text.callback))
        clearCallbackParams()
      }
    },
    [api, text, reload, clearCallbackParams, trackEvent]
  )

  useEffect(() => {
    void reload()
  }, [reload])

  const installationIdStr = searchParams.get('installation_id')
  const setupAction = searchParams.get('setup_action')
  const state = searchParams.get('state')
  // GitHub's OAuth code. Required by the callback since #463, which exchanges it
  // for a user token to prove the caller can actually access the installation
  // being bound — so a callback without it is a guaranteed 400 and is not sent.
  const code = searchParams.get('code')

  useEffect(() => {
    if (!installationIdStr || !setupAction || !state) return

    const installationId = Number.parseInt(installationIdStr, 10)
    if (Number.isNaN(installationId) || installationId <= 0) {
      handleError(
        new Error(`Invalid installation ID: ${installationIdStr}`),
        'Failed to complete GitHub installation'
      )
      clearCallbackParams()
      return
    }

    // Landing here without a code means the App is not set up for user
    // authorization, or the admin arrived by some route other than GitHub's
    // redirect. The request would be a guaranteed 400, so say what to do
    // instead of firing it and reporting the server's rejection.
    if (!code) {
      toast.error(text.callback.missingCode)
      clearCallbackParams()
      return
    }

    void handleCallback({
      installation_id: installationId,
      setup_action: setupAction,
      state,
      code,
    })
  }, [
    installationIdStr,
    setupAction,
    state,
    code,
    text,
    handleCallback,
    handleError,
    clearCallbackParams,
  ])

  const launchInstall = async () => {
    try {
      setIsLaunching(true)
      const response = await api.getInstallUrl()
      safeRedirect(response.install_url, ['github.com'])
    } catch (error) {
      handleError(error, 'Failed to get GitHub install URL')
      setIsLaunching(false)
    }
  }

  return { status, isLoading, reload, isLaunching, launchInstall }
}
