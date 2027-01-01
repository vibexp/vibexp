import { type TeamContextValue, useTeam } from './TeamContext'

/**
 * Reads the active team context like `useTeam`, returning `undefined` when
 * rendered outside a `TeamProvider` (e.g., isolated layout/component tests).
 *
 * Delegates through `useTeam` rather than a separate export on `TeamContext` so
 * existing test suites that mock `@/contexts/TeamContext` with `{ useTeam }`
 * continue to drive it without missing-export failures.
 */
export function useOptionalTeam(): TeamContextValue | undefined {
  try {
    return useTeam()
  } catch {
    return undefined
  }
}
