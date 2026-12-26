import { createApiClient } from '@vibexp/api-client'

import { errorTypeUri } from '../config/siteConfig'
import { ApiError, type APIErrorResponse } from '../types/errors'
import { getApiBaseUrl } from '../utils/environment'
import { reportTeamForbidden } from './teamForbidden'

// Generated-spec paths already include the `/api/v1/...` prefix, so the
// client needs the bare API origin rather than the hand-written client's
// versioned base URL.
const API_ORIGIN = getApiBaseUrl().replace(/\/api\/v1\/?$/, '')

// Same default as the hand-written client — without it a stalled request
// would hold the hooks' in-flight guards forever.
const REQUEST_TIMEOUT_MS = 30000

// For the few operations the backend deliberately lets run longer than the
// default (the AI Summary call waits up to `ai_summary.request_timeout`, 60s
// by default, on a model provider). Backend budget plus headroom, so a slow
// but successful call is never aborted client-side and a server-side timeout
// still arrives as its classified error rather than a generic abort.
export const LONG_RUNNING_REQUEST_TIMEOUT_MS = 90000

/**
 * The `fetch` the generated clients use: combines the caller's signal
 * (openapi-fetch puts a per-request `signal` on the Request) with the request
 * timeout so callers can still cancel in-flight requests (e.g. charts aborting
 * on unmount / range change) while the timeout guard is preserved.
 * `AbortSignal.any` aborts as soon as either fires.
 */
export function createTimeoutFetch(
  timeoutMs: number
): (request: Request) => Promise<Response> {
  return async request => {
    const response = await fetch(request, {
      signal: AbortSignal.any([request.signal, AbortSignal.timeout(timeoutMs)]),
    })
    reportTeamForbidden(request.url, response.status)
    return response
  }
}

function createGeneratedClient(timeoutMs: number) {
  return createApiClient({
    baseUrl: API_ORIGIN,
    credentials: 'include',
    fetch: createTimeoutFetch(timeoutMs),
  })
}

/**
 * Typed openapi-fetch client generated from the backend OpenAPI spec — the
 * single HTTP client for the SPA (the hand-written `apiClient` was retired in
 * #94). Every domain service calls this client and resolves with `unwrap`; see
 * https://docs.vibexp.io/developer-guide/frontend/api-integration/ for the pattern.
 * Authentication uses the httpOnly session cookie (`credentials: 'include'`).
 */
export const generatedClient = createGeneratedClient(REQUEST_TIMEOUT_MS)

/**
 * Same client with `LONG_RUNNING_REQUEST_TIMEOUT_MS` instead of the 30s
 * default. Use only for an operation whose server-side budget exceeds the
 * default; everything else stays on `generatedClient`.
 */
export const longRunningClient = createGeneratedClient(
  LONG_RUNNING_REQUEST_TIMEOUT_MS
)

interface FetchResult<T> {
  data?: T
  error?: unknown
  response: Response
}

function isProblemDetails(body: unknown): body is APIErrorResponse {
  if (typeof body !== 'object' || body === null) return false
  const candidate = body as Partial<APIErrorResponse>
  return (
    typeof candidate.code === 'string' &&
    candidate.code !== '' &&
    typeof candidate.detail === 'string' &&
    candidate.detail !== ''
  )
}

function toApiError(error: unknown, response: Response): ApiError {
  if (isProblemDetails(error)) {
    return new ApiError(error)
  }

  const genericDetail =
    typeof error === 'string' && error !== ''
      ? error
      : `HTTP ${String(response.status)} error`

  return new ApiError({
    type: errorTypeUri('UNKNOWN'),
    title: response.statusText !== '' ? response.statusText : 'Error',
    status: response.status,
    detail: genericDetail,
    code: 'UNKNOWN_ERROR',
    request_id: '',
    timestamp: new Date().toISOString(),
  })
}

/**
 * Resolve an openapi-fetch call to its typed payload, throwing the same
 * `ApiError` the hand-written `apiClient` throws so callers (toasts, hooks)
 * behave identically regardless of which client served the request.
 *
 * Error responses go off `response.ok`, not the presence of `error` —
 * openapi-fetch yields `{ error: undefined }` for body-less failures (e.g.
 * an errored 204/Content-Length:0 response).
 */
export async function unwrap<T>(request: Promise<FetchResult<T>>): Promise<T> {
  return (await unwrapWithResponse(request)).data
}

/**
 * `unwrap`, plus the raw `Response` — for the calls that need its headers (the
 * admin CSV exports read their row count and truncation flag there, #1150).
 * Errors are mapped exactly as `unwrap` maps them.
 */
export async function unwrapWithResponse<T>(
  request: Promise<FetchResult<T>>
): Promise<{ data: T; response: Response }> {
  let result: FetchResult<T>
  try {
    result = await request
  } catch (error) {
    if (error instanceof DOMException && error.name === 'TimeoutError') {
      throw new Error('Request timeout: the server took too long to respond')
    }
    if (error instanceof TypeError) {
      throw new Error('Network error: Unable to connect to server')
    }
    throw error
  }

  if (!result.response.ok) {
    throw toApiError(result.error, result.response)
  }

  // 204 No Content resolves with `data: undefined`; callers of body-less
  // operations type the result as void.
  return { data: result.data as T, response: result.response }
}
