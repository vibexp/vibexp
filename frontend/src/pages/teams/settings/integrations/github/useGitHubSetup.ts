import { useCallback, useEffect, useRef, useState } from 'react'

import { useErrorHandler } from '@/hooks/useErrorHandler'
import { isGitHubAppNotConfigured } from '@/services/githubAppConfigService'
import type {
  GitHubAppRegistration,
  GitHubConnectionApi,
  GitHubConnectionStatus,
} from '@/services/githubConnectionApi'

/** An owner's GitHub App and the installation it uses, read together. */
export interface GitHubSetup {
  status: GitHubConnectionStatus
  /** The App the owner registered itself, or null when it has none. */
  app: GitHubAppRegistration | null
}

interface UseGitHubSetupResult {
  /** Null until the first load succeeds. A failed reload keeps the last one. */
  setup: GitHubSetup | null
  isLoading: boolean
  /** The last load failed, so `setup` is missing or may be out of date. */
  loadFailed: boolean
  reload: () => Promise<void>
}

/**
 * An owner with no App comes back as a 409, which is the documented empty state
 * rather than a failure: reporting it as an error would put a red toast in front
 * of everyone who has simply not set one up yet.
 */
async function getOwnApp(
  api: GitHubConnectionApi
): Promise<GitHubAppRegistration | null> {
  try {
    return await api.getApp()
  } catch (error) {
    if (isGitHubAppNotConfigured(error)) return null
    throw error
  }
}

/**
 * Loads the App and the status as one state (#1766). Registering or removing an
 * App changes both, and what the page says about whose App is in use is only
 * true when they belong together.
 */
export function useGitHubSetup(api: GitHubConnectionApi): UseGitHubSetupResult {
  const { handleError } = useErrorHandler()
  const [setup, setSetup] = useState<GitHubSetup | null>(null)
  const [isLoading, setIsLoading] = useState(true)
  const [loadFailed, setLoadFailed] = useState(false)
  // The return from GitHub reloads while the first load may still be running;
  // only the latest answer counts.
  const loadSeq = useRef(0)

  const reload = useCallback(async () => {
    const seq = ++loadSeq.current
    setIsLoading(true)
    const [status, app] = await Promise.allSettled([
      api.getStatus(),
      getOwnApp(api),
    ])
    if (seq !== loadSeq.current) return

    if (status.status === 'rejected') {
      handleError(status.reason, 'Failed to load GitHub integration status')
    } else if (app.status === 'rejected') {
      handleError(app.reason, 'Failed to load the GitHub App configuration')
    }
    const loaded = status.status === 'fulfilled' && app.status === 'fulfilled'
    if (loaded) setSetup({ status: status.value, app: app.value })
    setLoadFailed(!loaded)
    setIsLoading(false)
  }, [api, handleError])

  useEffect(() => {
    void reload()
  }, [reload])

  return { setup, isLoading, loadFailed, reload }
}
