import { useCallback, useEffect, useRef, useState } from 'react'

import { ApiError } from '@/types/errors'
import { getErrorMessage } from '@/utils/errorHandling'

export interface RecordState<T> {
  data: T | null
  loading: boolean
  /** No such record, for this caller. A malformed id counts as one. */
  notFound: boolean
  error: string | null
}

const LOADING: RecordState<never> = {
  data: null,
  loading: true,
  notFound: false,
  error: null,
}
const NOTHING: RecordState<never> = { ...LOADING, loading: false }

function isNotFound(error: unknown): boolean {
  return (
    error instanceof ApiError && (error.status === 404 || error.status === 400)
  )
}

/**
 * Loads the one record a detail page shows. `load` must be stable
 * (`useCallback`); `null` loads nothing, for a record the caller may not read.
 * `refresh` re-reads quietly and keeps what is shown if that fails. Both it and
 * `setData` do nothing once the page has moved to another record.
 */
export function useRecord<T>(
  load: (() => Promise<T>) | null,
  fallbackError: string
) {
  const [state, setState] = useState<RecordState<T>>(load ? LOADING : NOTHING)
  const current = useRef(load)

  useEffect(() => {
    current.current = load
    if (!load) {
      setState(NOTHING)
      return
    }
    let cancelled = false
    setState(LOADING)
    load()
      .then(data => {
        if (!cancelled) setState({ ...NOTHING, data })
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setState(
          isNotFound(error)
            ? { ...NOTHING, notFound: true }
            : { ...NOTHING, error: getErrorMessage(error, fallbackError) }
        )
      })
    return () => {
      cancelled = true
    }
  }, [load, fallbackError])

  const setData = useCallback(
    (data: T) => {
      if (current.current === load) setState({ ...NOTHING, data })
    },
    [load]
  )

  const refresh = useCallback(async () => {
    if (!load) return
    try {
      setData(await load())
    } catch {
      // Keep the record already on screen.
    }
  }, [load, setData])

  return { ...state, setData, refresh }
}
