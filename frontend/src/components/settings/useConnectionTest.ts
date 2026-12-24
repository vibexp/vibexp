import { useCallback, useEffect, useRef, useState } from 'react'

import { toast } from '@/lib/toast'

interface TestResult {
  is_valid: boolean
  message: string
  details?: { error_details?: string }
}

/**
 * Runs the connection test of a provider form and reports a failure. A test can
 * take minutes, so the form can be closed or left meanwhile: `cancel` or unmounting makes a running
 * test count as failed, silently, and whatever would have followed it does not
 * happen.
 */
export function useConnectionTest(errorMessage: string) {
  const [testing, setTesting] = useState(false)
  const current = useRef(0)

  useEffect(
    () => () => {
      current.current++
    },
    []
  )

  const test = async (run: () => Promise<TestResult>): Promise<boolean> => {
    const id = ++current.current
    setTesting(true)
    try {
      const result = await run()
      if (id !== current.current) return false
      if (!result.is_valid) {
        toast.error(result.message, {
          description: result.details?.error_details,
        })
      }
      return result.is_valid
    } catch {
      if (id === current.current) toast.error(errorMessage)
      return false
    } finally {
      if (id === current.current) setTesting(false)
    }
  }

  const cancel = useCallback(() => {
    current.current++
    setTesting(false)
  }, [])

  return { testing, test, cancel }
}
