import { useCallback, useEffect, useRef, useState } from 'react'

import { useAnalytics } from '@/hooks'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import type { GitHubRepository } from '@/services/githubIntegrationService'
import { githubIntegrationService } from '@/services/githubIntegrationService'
import { ANALYTICS_EVENTS } from '@/types/analytics'

import { GitHubRepositoryList } from './GitHubRepositoryList'

const REPOS_PER_SERVER_PAGE = 100

interface TeamRepositoriesProps {
  teamId: string
  /** Reports the type of the account that owns the repositories. */
  onAccountType: (accountType: string | undefined) => void
}

/** The repositories a team can import from. Mounted only while connected. */
export function TeamRepositories({
  teamId,
  onAccountType,
}: Readonly<TeamRepositoriesProps>) {
  const { trackEvent } = useAnalytics()
  const { handleError } = useErrorHandler()
  const [repositories, setRepositories] = useState<GitHubRepository[]>([])
  const [isLoading, setIsLoading] = useState(false)
  const [totalRepos, setTotalRepos] = useState(0)
  const [hasMore, setHasMore] = useState(false)
  const [isLoadingMore, setIsLoadingMore] = useState(false)
  const [serverPage, setServerPage] = useState(1)
  const abortControllerRef = useRef<AbortController | null>(null)

  const loadRepositories = useCallback(async () => {
    try {
      setIsLoading(true)
      onAccountType(undefined)
      const response = await githubIntegrationService.getRepositories(
        teamId,
        1,
        abortControllerRef.current?.signal
      )

      setRepositories(response.repositories)
      onAccountType(response.repositories.at(0)?.owner.type)
      setTotalRepos(response.total_count)
      setServerPage(1)
      const totalPages = Math.ceil(response.total_count / REPOS_PER_SERVER_PAGE)
      setHasMore(totalPages > 1)

      trackEvent({
        event: ANALYTICS_EVENTS.GITHUB_REPOSITORIES_VIEWED,
        properties: {
          total_count: response.total_count,
          pages_fetched: 1,
          action_context: 'view',
        },
      })
    } catch (error) {
      if (error instanceof Error && error.name === 'AbortError') {
        return
      }
      handleError(error, 'Failed to load repositories')
    } finally {
      setIsLoading(false)
    }
  }, [teamId, onAccountType, handleError, trackEvent])

  const loadMoreRepositories = useCallback(async () => {
    if (isLoadingMore) return

    setIsLoadingMore(true)
    try {
      const nextPage = serverPage + 1
      const response = await githubIntegrationService.getRepositories(
        teamId,
        nextPage,
        abortControllerRef.current?.signal
      )

      setRepositories(prev => [...prev, ...response.repositories])
      setServerPage(nextPage)
      setTotalRepos(response.total_count)
      const totalLoaded = nextPage * REPOS_PER_SERVER_PAGE
      setHasMore(totalLoaded < response.total_count)
    } catch (error) {
      if (error instanceof Error && error.name === 'AbortError') {
        return
      }
      handleError(error, 'Failed to load more repositories')
    } finally {
      setIsLoadingMore(false)
    }
  }, [teamId, serverPage, isLoadingMore, handleError])

  useEffect(() => {
    const controller = new AbortController()
    abortControllerRef.current = controller
    void loadRepositories()
    return () => {
      controller.abort()
    }
  }, [loadRepositories])

  return (
    <div className="space-y-3">
      <h2 className="text-lg font-semibold">Accessible Repositories</h2>
      <GitHubRepositoryList
        repositories={repositories}
        isLoading={isLoading}
        totalCount={totalRepos}
        hasMore={hasMore}
        isLoadingMore={isLoadingMore}
        onLoadMore={() => {
          void loadMoreRepositories()
        }}
      />
    </div>
  )
}
