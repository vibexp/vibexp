import { useCallback, useEffect, useState } from 'react'

import { useErrorHandler } from '@/hooks/useErrorHandler'
import { isGitHubAppNotConfigured } from '@/services/githubAppConfigService'
import type {
  GitHubAppRegistration,
  GitHubConnectionApi,
} from '@/services/githubConnectionApi'

export interface UseGitHubAppConfigResult {
  /**
   * The owner's registration, `null` once loaded and there is none, `undefined`
   * while still loading.
   *
   * The three-state value is what keeps the install affordance from flashing in
   * before the answer is known — "no App" and "not asked yet" must not render
   * the same way.
   */
  appConfig: GitHubAppRegistration | null | undefined
  reload: () => Promise<void>
}

/**
 * Loads the GitHub App a team (#484) or an organization registered.
 *
 * An owner with no App comes back as a 409, which is the documented empty state
 * rather than a failure — reporting it as an error would put a red toast in
 * front of everyone who has simply not set one up yet.
 */
export function useGitHubAppConfig(
  api: GitHubConnectionApi
): UseGitHubAppConfigResult {
  const { handleError } = useErrorHandler()
  const [appConfig, setAppConfig] = useState<
    GitHubAppRegistration | null | undefined
  >(undefined)

  const reload = useCallback(async () => {
    try {
      setAppConfig(await api.getApp())
    } catch (error) {
      if (isGitHubAppNotConfigured(error)) {
        setAppConfig(null)
        return
      }
      handleError(error, 'Failed to load the GitHub App configuration')
      setAppConfig(null)
    }
  }, [api, handleError])

  useEffect(() => {
    void reload()
  }, [reload])

  return { appConfig, reload }
}
