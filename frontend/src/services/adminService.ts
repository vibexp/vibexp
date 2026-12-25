import type { components, operations } from '@vibexp/api-client'

import { generatedClient, unwrap } from '../lib/apiClientGenerated'

export type AdminExtendedCounts = components['schemas']['AdminExtendedCounts']
export type AdminEntityBreakdown = components['schemas']['AdminEntityBreakdown']
export type AdminSystemHealth = components['schemas']['AdminSystemHealth']
export type AdminDashboardOverview =
  components['schemas']['AdminDashboardOverview']
export type AdminGrowthPoint = components['schemas']['AdminGrowthPoint']
export type AdminCountPoint = components['schemas']['AdminCountPoint']
export type AdminSourcePoint = components['schemas']['AdminSourcePoint']
export type AdminTimeseriesResponse =
  components['schemas']['AdminTimeseriesResponse']

// Instance email provider settings (#1189, page #1191).
export type AdminInstanceEmailSettings =
  components['schemas']['AdminInstanceEmailSettings']
export type AdminInstanceEmailSettingsRequest =
  components['schemas']['AdminInstanceEmailSettingsRequest']
export type AdminInstanceEmailTestRequest =
  components['schemas']['AdminInstanceEmailTestRequest']
export type AdminInstanceSettingsAuditPage =
  components['schemas']['AdminInstanceSettingsAuditPage']
export type AdminInstanceSettingsAuditEntry =
  components['schemas']['AdminInstanceSettingsAuditEntry']
export type AdminInstanceEmailTestResponse =
  components['schemas']['TeamEmailProviderTestResponse']
export type AdminInstanceEmailAuditParams = NonNullable<
  operations['listAdminInstanceEmailSettingsAudit']['parameters']['query']
>

/** Query parameters for the dashboard time series (#451). */
export type AdminTimeseriesParams = NonNullable<
  operations['getAdminDashboardTimeseries']['parameters']['query']
>
export type AdminUserListItem = components['schemas']['AdminUserListItem']
export type AdminUserListResponse =
  components['schemas']['AdminUserListResponse']
export type AdminUserCreateRequest =
  components['schemas']['AdminUserCreateRequest']
export type AdminUserUpdateRequest =
  components['schemas']['AdminUserUpdateRequest']
export type AdminUserDeleteBlockedResponse =
  components['schemas']['AdminUserDeleteBlockedResponse']

/** Query parameters for the instance-wide user listing (#452 + #454's status). */
export type AdminUserListParams = NonNullable<
  operations['listAdminUsers']['parameters']['query']
>

/**
 * Outcome of a delete attempt.
 *
 * A refusal is **data**, not an error: the 409 body is a documented schema
 * (`AdminUserDeleteBlockedResponse`) carrying the teams that blocked it, and the
 * dialog renders them. Modelling it as a thrown error would lose the list — see
 * `deleteUser` for why `unwrap` cannot be used on this call.
 */
export type AdminUserDeleteResult =
  | { deleted: true }
  | { deleted: false; refusal: AdminUserDeleteBlockedResponse }
export type AdminUserDetail = components['schemas']['AdminUserDetail']
export type AdminUserCreated = components['schemas']['AdminUserCreated']
export type AdminUserSetup = components['schemas']['AdminUserSetup']
export type AdminTeamListItem = components['schemas']['AdminTeamListItem']
export type AdminTeamListResponse =
  components['schemas']['AdminTeamListResponse']
export type AdminTeamDetail = components['schemas']['AdminTeamDetail']

/**
 * Query parameters for the instance-wide team listing (#452).
 *
 * Taken straight off the generated operation rather than restated, so a spec
 * change surfaces here as a type error instead of a silently ignored filter.
 * `created_from`/`created_to` are RFC 3339 instants — the caller converts a
 * date-only range with `rangeToInstants`, which puts the upper bound at local
 * end-of-day so a single-day filter is not empty.
 */
export type AdminTeamListParams = NonNullable<
  operations['listAdminTeams']['parameters']['query']
>
export type AdminProjectListItem = components['schemas']['AdminProjectListItem']
export type AdminProjectListResponse =
  components['schemas']['AdminProjectListResponse']
export type AdminProjectResourceCounts =
  components['schemas']['AdminProjectResourceCounts']
export type AdminProjectDetail = components['schemas']['AdminProjectDetail']

// Counts, series and configuration of members, projects and teams. The
// organization's endpoints answer with the same shapes. Never a title.
export type AdminResourceCounts = components['schemas']['AdminResourceCounts']
export type AdminUserCreationPoint =
  components['schemas']['AdminUserCreationPoint']
export type AdminUserResourceCreationMetrics =
  components['schemas']['AdminUserResourceCreationMetrics']
export type AdminUserAccessMetrics =
  components['schemas']['AdminUserAccessMetrics']
export type AdminUserNotificationPreferences =
  components['schemas']['AdminUserNotificationPreferences']

export type AdminProjectCreationPoint =
  components['schemas']['AdminProjectCreationPoint']
export type AdminProjectResourceCreationMetrics =
  components['schemas']['AdminProjectResourceCreationMetrics']
export type AdminProjectAccessMetrics =
  components['schemas']['AdminProjectAccessMetrics']

// Read-only team configuration (#1140, #1141).
// Secrets arrive already redacted: credentials as `has_*` booleans,
// configuration as key names only, and no free-text error.
export type AdminTeamConfigSource =
  components['schemas']['AdminTeamConfigSource']
export type AdminSearchValues = components['schemas']['AdminSearchValues']
export type AdminTeamAISummaryConfig =
  components['schemas']['AdminTeamAISummaryConfig']
export type AdminFreshnessRule = components['schemas']['AdminFreshnessRule']
export type AdminTeamSettingsAuditEntry =
  components['schemas']['AdminTeamSettingsAuditEntry']
export type AdminModelProvider = components['schemas']['AdminModelProvider']
export type AdminEmbeddingProvider =
  components['schemas']['AdminEmbeddingProvider']
export type AdminTeamEmbeddingProvidersConfig =
  components['schemas']['AdminTeamEmbeddingProvidersConfig']
export type AdminTeamEmailProviderConfig =
  components['schemas']['AdminTeamEmailProviderConfig']
export type AdminTeamGitHubConfig =
  components['schemas']['AdminTeamGitHubConfig']

/** Which admin list a saved filter preset belongs to (#1147). */
export type AdminSavedFilterListName =
  components['schemas']['AdminSavedFilterListName']
export type AdminSavedFilterPreset =
  components['schemas']['AdminSavedFilterPreset']
export type AdminSavedFilterPresetInput =
  components['schemas']['AdminSavedFilterPresetInput']
export type AdminSavedFilters = components['schemas']['AdminSavedFilters']
export type AdminSavedFiltersReplaceRequest =
  components['schemas']['AdminSavedFiltersReplaceRequest']

/** Query parameters for the instance-wide project listing (#453). */
export type AdminProjectListParams = NonNullable<
  operations['listAdminProjects']['parameters']['query']
>

export type MutuallyAssignable<A, B> = [A] extends [B]
  ? [B] extends [A]
    ? true
    : false
  : false
/**
 * Same keys and mutually assignable values. Assignability alone would treat an
 * optional param present on one side only as equal, so the key sets are
 * compared too.
 */
export type SameShape<A, B> =
  MutuallyAssignable<A, B> extends true
    ? MutuallyAssignable<keyof A, keyof B>
    : false

/**
 * Rows a CSV export carries at most — fixed server-side and documented on the
 * export ops (#1149); `truncated` means exactly this many arrived.
 */
export const ADMIN_EXPORT_ROW_CAP = 50_000

/** A downloaded admin CSV export plus what its headers say about it. */
export interface AdminCsvExport {
  blob: Blob
  filename: string
  /** Size of the filtered set (`X-Export-Total-Count`). */
  totalCount: number
  /** The set exceeded the server's row cap (`X-Export-Truncated`). */
  truncated: boolean
}

type AdminExportList = 'audit'

function yyyymmdd(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${String(date.getFullYear())}${pad(date.getMonth() + 1)}${pad(date.getDate())}`
}

/** `filename="…"` from a `Content-Disposition` header, if there is one. */
function dispositionFilename(header: string | null): string | undefined {
  const match = /filename="([^"]+)"/.exec(header ?? '')
  return match?.[1]
}

export function toCsvExport(
  blob: Blob,
  response: Response,
  list: AdminExportList
): AdminCsvExport {
  const { headers } = response
  return {
    blob,
    filename:
      dispositionFilename(headers.get('Content-Disposition')) ??
      `admin-${list}-${yyyymmdd(new Date())}.csv`,
    totalCount: Number(headers.get('X-Export-Total-Count') ?? 0),
    truncated: headers.get('X-Export-Truncated') === 'true',
  }
}

/**
 * Structural check on the 409 body.
 *
 * A 409 whose body is not the documented refusal shape falls through to the
 * normal error path rather than being reported as a refusal with no blockers —
 * failing loudly beats inventing "nothing is blocking this" when the response
 * cannot be read.
 */
function isDeleteRefusal(
  body: unknown
): body is AdminUserDeleteBlockedResponse {
  if (typeof body !== 'object' || body === null) return false
  const candidate = body as Partial<AdminUserDeleteBlockedResponse>
  return (
    typeof candidate.message === 'string' && Array.isArray(candidate.blockers)
  )
}

class AdminService {
  /**
   * One page of the instance-wide user listing.
   *
   * Filters, sort and pagination are server-side, so the envelope's totals
   * describe the filtered set.
   */
  async listUsers(params: AdminUserListParams): Promise<AdminUserListResponse> {
    return unwrap(
      generatedClient.GET('/api/v1/admin/users', {
        params: { query: params },
      })
    )
  }

  /**
   * Create a user directly. Publishes `user.created`, so the account gets its
   * personal team and default project exactly as a self-signup would (#462),
   * then adds it to `teams` and makes its setup link (#1436). `setup` says how
   * the owner gets in; a `link` delivery carries the link this once.
   */
  async createUser(body: AdminUserCreateRequest): Promise<AdminUserCreated> {
    return unwrap(generatedClient.POST('/api/v1/admin/users', { body }))
  }

  /** Update a user's display name. */
  async updateUser(
    id: string,
    body: AdminUserUpdateRequest
  ): Promise<AdminUserDetail> {
    return unwrap(
      generatedClient.PATCH('/api/v1/admin/users/{id}', {
        params: { path: { id } },
        body,
      })
    )
  }

  /** Suspend a user: every auth entry point rejects them until reactivated (#454). */
  async suspendUser(id: string): Promise<AdminUserDetail> {
    return unwrap(
      generatedClient.POST('/api/v1/admin/users/{id}/suspend', {
        params: { path: { id } },
      })
    )
  }

  /** Lift a suspension. */
  async reactivateUser(id: string): Promise<AdminUserDetail> {
    return unwrap(
      generatedClient.POST('/api/v1/admin/users/{id}/reactivate', {
        params: { path: { id } },
      })
    )
  }

  /**
   * Hard-delete a user, or report why it was refused.
   *
   * Deliberately **not** routed through `unwrap`. The 409 body is
   * `application/json` + `AdminUserDeleteBlockedResponse`, not RFC-9457 problem
   * details, so `unwrap`'s `isProblemDetails` check fails and it collapses the
   * response into a generic `ApiError` with `code: 'UNKNOWN_ERROR'` and
   * `detail: 'HTTP 409 error'` — discarding `blockers` entirely, which is the
   * one thing the dialog needs. Every other status still goes through `unwrap`'s
   * error handling, so timeouts and 404s behave exactly as elsewhere.
   */
  async deleteUser(id: string): Promise<AdminUserDeleteResult> {
    const result = await generatedClient.DELETE('/api/v1/admin/users/{id}', {
      params: { path: { id } },
    })

    if (result.response.status === 409 && isDeleteRefusal(result.error)) {
      return { deleted: false, refusal: result.error }
    }
    // Re-resolve through unwrap so non-409 failures throw the same ApiError the
    // rest of the app handles.
    await unwrap(Promise.resolve(result))
    return { deleted: true }
  }

  /** Instance totals, per-entity breakdowns, system health and the app version. */
  async getDashboardOverview(): Promise<AdminDashboardOverview> {
    return unwrap(generatedClient.GET('/api/v1/admin/dashboard/overview', {}))
  }

  /**
   * Bucketed growth, sign-ins and access-by-source for a range.
   *
   * The response reports the range and granularity it actually used: `from` is
   * snapped down to a whole bucket, so it can precede what was asked for. Panels
   * label themselves from the response rather than from the request.
   */
  async getDashboardTimeseries(
    params: AdminTimeseriesParams
  ): Promise<AdminTimeseriesResponse> {
    return unwrap(
      generatedClient.GET('/api/v1/admin/dashboard/timeseries', {
        params: { query: params },
      })
    )
  }

  /** A single user with their team memberships. */
  async getUser(id: string): Promise<AdminUserDetail> {
    return unwrap(
      generatedClient.GET('/api/v1/admin/users/{id}', {
        params: { path: { id } },
      })
    )
  }

  /** The user's notification settings, read-only for the admin. */
  async getUserNotificationPreferences(
    id: string
  ): Promise<AdminUserNotificationPreferences> {
    return unwrap(
      generatedClient.GET('/api/v1/admin/users/{id}/notification-preferences', {
        params: { path: { id } },
      })
    )
  }

  /**
   * One page of the instance-wide team listing.
   *
   * Filters, sort and pagination are all server-side, so the envelope's totals
   * describe the filtered set rather than the instance.
   */
  async listTeams(params: AdminTeamListParams): Promise<AdminTeamListResponse> {
    return unwrap(
      generatedClient.GET('/api/v1/admin/teams', {
        params: { query: params },
      })
    )
  }

  /** A single team with its owner and member list. */
  async getTeam(id: string): Promise<AdminTeamDetail> {
    return unwrap(
      generatedClient.GET('/api/v1/admin/teams/{id}', {
        params: { path: { id } },
      })
    )
  }

  /**
   * One page of the instance-wide project listing.
   *
   * Filters, sort and pagination are server-side, so the envelope's totals
   * describe the filtered set.
   */
  async listProjects(
    params: AdminProjectListParams
  ): Promise<AdminProjectListResponse> {
    return unwrap(
      generatedClient.GET('/api/v1/admin/projects', {
        params: { query: params },
      })
    )
  }

  /** A single project with its team, creator and per-type resource counts. */
  async getProject(id: string): Promise<AdminProjectDetail> {
    return unwrap(
      generatedClient.GET('/api/v1/admin/projects/{id}', {
        params: { path: { id } },
      })
    )
  }

  /** The calling admin's saved filter presets for one admin list (#1147). */
  async getSavedFilters(
    list: AdminSavedFilterListName
  ): Promise<AdminSavedFilters> {
    return unwrap(
      generatedClient.GET('/api/v1/admin/saved-filters/{list}', {
        params: { path: { list } },
      })
    )
  }

  /**
   * Replace the whole preset list for one admin list. A stale `version` is
   * rejected with 409 (an `ApiError` with `status === 409`) and nothing is saved.
   */
  async replaceSavedFilters(
    list: AdminSavedFilterListName,
    body: AdminSavedFiltersReplaceRequest
  ): Promise<AdminSavedFilters> {
    return unwrap(
      generatedClient.PUT('/api/v1/admin/saved-filters/{list}', {
        params: { path: { list } },
        body,
      })
    )
  }

  /**
   * The instance email provider as stored, with its delivery health. Always
   * 200: nothing stored reads as `configured: false`. The credential is never
   * returned, only `has_credential`.
   */
  async getInstanceEmailSettings(): Promise<AdminInstanceEmailSettings> {
    return unwrap(generatedClient.GET('/api/v1/admin/settings/email'))
  }

  /**
   * Create or replace the instance email provider. Omitting `secret` keeps the
   * stored one, which the server allows only for an unchanged provider type.
   */
  async upsertInstanceEmailSettings(
    body: AdminInstanceEmailSettingsRequest
  ): Promise<AdminInstanceEmailSettings> {
    return unwrap(generatedClient.PUT('/api/v1/admin/settings/email', { body }))
  }

  /**
   * Remove the instance email provider; instance mail is discarded until one
   * is configured again. 409 (`INSTANCE_EMAIL_PROVIDER_NOT_CONFIGURED`) when
   * nothing is stored.
   */
  async deleteInstanceEmailSettings(): Promise<void> {
    await unwrap(generatedClient.DELETE('/api/v1/admin/settings/email'))
  }

  /**
   * Send a test message to the calling admin's own address — through the
   * stored configuration when `body` is omitted, or through the candidate
   * configuration in `body`. A failed send resolves with `is_valid: false`.
   */
  async testInstanceEmailSettings(
    body?: AdminInstanceEmailTestRequest
  ): Promise<AdminInstanceEmailTestResponse> {
    return unwrap(
      generatedClient.POST(
        '/api/v1/admin/settings/email/test',
        body ? { body } : {}
      )
    )
  }

  /** One page of the instance email provider's audit log, newest first. */
  async listInstanceEmailSettingsAudit(
    params: AdminInstanceEmailAuditParams = {}
  ): Promise<AdminInstanceSettingsAuditPage> {
    return unwrap(
      generatedClient.GET('/api/v1/admin/settings/email/audit', {
        params: { query: params },
      })
    )
  }
}

export const adminService = new AdminService()
