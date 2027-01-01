import { STORAGE_KEYS } from '@/constants/storageKeys'
import { sessionStore } from '@/utils/storage'

/**
 * Where to send a user after a login round-trip when no (or an unsafe)
 * `return_to` was supplied. The app root.
 */
export const DEFAULT_RETURN_TO = '/'

/**
 * Validate a `return_to` target to a same-origin INTERNAL path, defending
 * against open redirects. Only a single leading slash is accepted; a
 * protocol-relative (`//host`) or backslash (`/\host`) target — which browsers
 * resolve to an absolute, cross-origin URL — is rejected, as is any absolute
 * URL or non-path string. Anything rejected falls back to {@link DEFAULT_RETURN_TO}.
 */
export function sanitizeReturnTo(raw: string | null | undefined): string {
  if (typeof raw !== 'string') return DEFAULT_RETURN_TO
  // Browsers strip tab/newline/CR from a URL before parsing (WHATWG URL spec),
  // so e.g. "/\t/\tevil.com" would collapse to a protocol-relative "//evil.com"
  // after the checks below. Strip them first and validate the resolved value.
  const path = raw.replace(/[\t\n\r]/g, '')
  if (!path.startsWith('/')) return DEFAULT_RETURN_TO
  if (path.startsWith('//') || path.startsWith('/\\')) return DEFAULT_RETURN_TO
  return path
}

/** Where signing in is all there is to see, so there is nothing to return to. */
const SIGN_IN_PATHS = new Set(['/login', '/sign-in'])

type PageAddress = Pick<Location, 'pathname' | 'search' | 'hash'>

/**
 * The address to come back to after signing in from the page at `location`,
 * query string and fragment included.
 *
 * The dashboard is always the plain root: a query on it (a campaign link,
 * `?dev_login=true`) is not a destination, and a pending return address keeps
 * the first-run onboarding from opening.
 */
export function returnToFor({ pathname, search, hash }: PageAddress): string {
  if (pathname === DEFAULT_RETURN_TO || SIGN_IN_PATHS.has(pathname)) {
    return DEFAULT_RETURN_TO
  }
  return sanitizeReturnTo(pathname + search + hash)
}

/** The sign-in page's address, returning to the page at `location` afterwards. */
export function signInHref(location: PageAddress = window.location): string {
  return signInHrefTo(returnToFor(location))
}

/** The sign-in page's address, leading to the path `raw` afterwards. */
export function signInHrefTo(raw: string): string {
  const returnTo = sanitizeReturnTo(raw)
  return returnTo === DEFAULT_RETURN_TO
    ? '/login'
    : `/login?return_to=${encodeURIComponent(returnTo)}`
}

/**
 * Persist the validated `return_to` path so it survives the login round-trip
 * (the provider flow bounces to the IdP and back, and sessionStorage is the
 * only state that survives). Always stores a sanitized value.
 */
export function stashReturnTo(raw: string | null | undefined): void {
  sessionStore.set(STORAGE_KEYS.RETURN_TO, sanitizeReturnTo(raw))
}

/**
 * Read and clear the stashed `return_to` path, returning a sanitized value
 * (defaulting to {@link DEFAULT_RETURN_TO} when absent or unsafe). Single-use:
 * the key is removed so it cannot resume a second time.
 */
export function consumeReturnTo(): string {
  const stored = sessionStore.get(STORAGE_KEYS.RETURN_TO)
  sessionStore.remove(STORAGE_KEYS.RETURN_TO)
  return sanitizeReturnTo(stored)
}
