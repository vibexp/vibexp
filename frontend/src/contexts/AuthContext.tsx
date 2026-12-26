import {
  createContext,
  type ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react'

import { STORAGE_KEYS } from '../constants/storageKeys'
import { analyticsService } from '../services/analytics'
import type { CurrentUser } from '../services/authService'
import { authService } from '../services/authService'
import { ApiError } from '../types/errors'
import { pushDataLayerEvent, setGA4UserId } from '../utils/gtm'
import { sessionStore, storage } from '../utils/storage'
import { isFirstTimeUser } from '../utils/userUtils'

export interface AuthContextType {
  user: CurrentUser | null
  isAuthenticated: boolean
  login: (provider?: string) => Promise<void>
  logout: () => void
  isLoading: boolean
  checkPendingInvitation: () => string | null
  markOnboardingComplete: () => Promise<void>
  /**
   * Read the signed-in user again, after something changed what the session
   * shows of them (e.g. their name on the account page). A failure leaves the
   * current user in place.
   */
  refreshUser: () => Promise<void>
}

export const AuthContext = createContext<AuthContextType | undefined>(undefined)

interface AuthProviderProps {
  children: ReactNode
}

export function AuthProvider({ children }: Readonly<AuthProviderProps>) {
  const [user, setUser] = useState<CurrentUser | null>(null)
  const [isAuthenticated, setIsAuthenticated] = useState(false)
  const [isLoading, setIsLoading] = useState(true)
  // analyticsFiredRef prevents duplicate sign_up / login / purchase events
  // when React 18 StrictMode invokes effects twice in development. We still
  // want /auth/me to run on every mount (it sets the user state), but the
  // analytics push must be idempotent for the lifetime of this provider.
  const analyticsFiredRef = useRef(false)

  // Hydrate session from httpOnly cookie on mount by calling GET /auth/me
  useEffect(() => {
    const checkAuth = async () => {
      try {
        const currentUser = await authService.getCurrentUser()
        setUser(currentUser)
        setIsAuthenticated(true)

        // Read and clear the provider written by SignInPage before the OAuth redirect.
        // Must happen BEFORE the analyticsFiredRef guard so it always clears even
        // when the analytics block is skipped (e.g. React 18 StrictMode double-fire).
        const loginMethod =
          sessionStore.get(STORAGE_KEYS.LOGIN_METHOD) ?? 'unknown'
        sessionStore.remove(STORAGE_KEYS.LOGIN_METHOD)

        if (analyticsFiredRef.current) {
          setIsLoading(false)
          return
        }
        analyticsFiredRef.current = true

        // Set GA4 user_id for cross-session tracking
        // This associates all subsequent GA4 events with the logged-in user.
        // No-op unless an operator configured a GTM container.
        try {
          setGA4UserId(currentUser.id)
        } catch (ga4UserIdError) {
          console.error('Failed to set GA4 user_id:', ga4UserIdError)
        }

        // Track successful authentication and identify user for analytics
        try {
          analyticsService.identify({
            user_id: currentUser.id,
            email: currentUser.email,
            name: currentUser.name,
            signup_date: currentUser.created_at,
            avatar_url: currentUser.avatar_url ?? null,
            created_at: currentUser.created_at,
          })

          // Determine if this is a first-time sign-in based on account creation time
          // Uses the shared utility function (same logic as Homepage Welcome message)
          const isFirstTime = isFirstTimeUser(currentUser.created_at)

          analyticsService.trackAuth({
            eventType: isFirstTime ? 'signed_in_first_time' : 'signed_in',
            userProperties: {
              user_id: currentUser.id,
              email: currentUser.email,
              name: currentUser.name,
              signup_date: currentUser.created_at,
              avatar_url: currentUser.avatar_url ?? null,
              created_at: currentUser.created_at,
            },
          })

          // Track GA4 ecommerce events
          // Wrapped in try-catch to ensure GA4 tracking never affects authentication
          try {
            // GA4 reserved event names — pushed unprefixed, unlike trackEvent.
            pushDataLayerEvent({
              event: isFirstTime ? 'sign_up' : 'login',
              method: loginMethod,
              user_id: currentUser.id,
            })
          } catch (ga4Error) {
            // Log GA4 tracking errors separately, but never let them affect authentication
            console.error('Failed to track GA4 ecommerce events:', ga4Error)
          }
        } catch (analyticsError) {
          console.error('Failed to track authentication event:', analyticsError)
        }
      } catch (error) {
        // 401 means unauthenticated — silently clear state, no error logged.
        // The next sign-in starts in the organization the server remembers.
        if (error instanceof ApiError && error.status === 401) {
          storage.remove(STORAGE_KEYS.CURRENT_ORGANIZATION_ID)
        }
        setUser(null)
        setIsAuthenticated(false)
      } finally {
        setIsLoading(false)
      }
    }

    void checkAuth()
  }, [])

  const login = useCallback(async (provider?: string) => {
    setIsLoading(true)
    try {
      const loginUrl = await authService.getLoginUrl(provider)
      // Redirect to the identity provider's OAuth flow
      window.location.href = loginUrl
    } catch (error) {
      setIsLoading(false)
      throw error
    }
  }, [])

  const logout = useCallback(() => {
    // Clear GA4 user_id before logout (no-op without a GTM container)
    try {
      setGA4UserId()
    } catch (ga4UserIdError) {
      console.error('Failed to clear GA4 user_id:', ga4UserIdError)
    }

    // Track logout event before clearing user data
    try {
      analyticsService.clearUser() // This automatically tracks logout event
    } catch (analyticsError) {
      console.error('Failed to track logout event:', analyticsError)
    }

    // Clear client-side state immediately for responsive UI, then call server logout
    setUser(null)
    setIsAuthenticated(false)
    storage.remove(STORAGE_KEYS.CURRENT_ORGANIZATION_ID)

    authService.logout().catch((logoutError: unknown) => {
      console.error('Failed to call server logout:', logoutError)
    })

    // Redirect to sign-in page
    window.location.href = '/sign-in'
  }, [])

  const checkPendingInvitation = useCallback((): string | null => {
    const pendingToken = sessionStore.get(STORAGE_KEYS.PENDING_INVITATION_TOKEN)
    if (pendingToken) {
      // Clear the token from storage
      sessionStore.remove(STORAGE_KEYS.PENDING_INVITATION_TOKEN)
      return pendingToken
    }
    return null
  }, [])

  const markOnboardingComplete = useCallback(async () => {
    try {
      const updatedUser = await authService.markOnboardingComplete()
      // The onboarding endpoint returns the base `User` (no is_instance_admin);
      // merge it onto the existing CurrentUser so the session-relative admin flag
      // survives the update.
      setUser(prev => (prev ? { ...prev, ...updatedUser } : prev))
    } catch (error) {
      console.error('Failed to mark onboarding complete:', error)
      throw error
    }
  }, [])

  const refreshUser = useCallback(async () => {
    try {
      setUser(await authService.getCurrentUser())
    } catch (error) {
      console.error('Failed to refresh the signed-in user:', error)
    }
  }, [])

  const value = useMemo<AuthContextType>(
    () => ({
      user,
      isAuthenticated,
      login,
      logout,
      isLoading,
      checkPendingInvitation,
      markOnboardingComplete,
      refreshUser,
    }),
    [
      user,
      isAuthenticated,
      login,
      logout,
      isLoading,
      checkPendingInvitation,
      markOnboardingComplete,
      refreshUser,
    ]
  )

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

// Re-export useAuth from separate file to satisfy react-refresh/only-export-components rule
// This maintains backwards compatibility for all existing imports
export { useAuth } from './useAuth'
