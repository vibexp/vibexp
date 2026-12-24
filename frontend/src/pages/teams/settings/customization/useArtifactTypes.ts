import { useCallback, useEffect, useState } from 'react'

import { useErrorHandler } from '@/hooks/useErrorHandler'
import type { TypeApi } from '@/services/typeApi'
import type { Type } from '@/services/typeService'

export const ARTIFACTS_RESOURCE = 'artifacts'

interface UseArtifactTypesResult {
  /** System types first, then the custom ones. */
  types: Type[]
  isLoading: boolean
  reload: () => Promise<void>
}

/** The artifact types of one owner. Memoize `api`: a new one reloads the list. */
export function useArtifactTypes(api: TypeApi): UseArtifactTypesResult {
  const { handleError } = useErrorHandler()
  const [types, setTypes] = useState<Type[]>([])
  const [isLoading, setIsLoading] = useState(true)

  const reload = useCallback(async () => {
    try {
      setIsLoading(true)
      setTypes(await api.list(ARTIFACTS_RESOURCE))
    } catch (error) {
      handleError(error, 'Failed to load artifact types')
      setTypes([])
    } finally {
      setIsLoading(false)
    }
  }, [api, handleError])

  useEffect(() => {
    void reload()
  }, [reload])

  return { types, isLoading, reload }
}
