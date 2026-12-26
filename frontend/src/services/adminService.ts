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
export type AdminUserCreateRequest =
  components['schemas']['AdminUserCreateRequest']
export type AdminUserUpdateRequest =
  components['schemas']['AdminUserUpdateRequest']
export type AdminUserDetail = components['schemas']['AdminUserDetail']
export type AdminUserCreated = components['schemas']['AdminUserCreated']
export type AdminUserSetup = components['schemas']['AdminUserSetup']
export type AdminProjectListItem = components['schemas']['AdminProjectListItem']
export type AdminProjectListResponse =
  components['schemas']['AdminProjectListResponse']
export type AdminProjectResourceCounts =
  components['schemas']['AdminProjectResourceCounts']

// Counts, series and configuration of members, projects and teams. The
// organization's endpoints answer with the same shapes. Never a title.
export type AdminResourceCounts = components['schemas']['AdminResourceCounts']
export type AdminUserCreationPoint =
  components['schemas']['AdminUserCreationPoint']
export type AdminUserResourceCreationMetrics =
  components['schemas']['AdminUserResourceCreationMetrics']
export type AdminUserAccessMetrics =
  components['schemas']['AdminUserAccessMetrics']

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

class AdminService {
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
   * Delete a user's account. The shared teams they own pass to an owner of
   * their organization; a refusal (409) is thrown as an `ApiError` whose detail
   * says why.
   */
  async deleteUser(id: string): Promise<void> {
    await unwrap(
      generatedClient.DELETE('/api/v1/admin/users/{id}', {
        params: { path: { id } },
      })
    )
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

  /** A single account, with the organizations it belongs to. */
  async getUser(id: string): Promise<AdminUserDetail> {
    return unwrap(
      generatedClient.GET('/api/v1/admin/users/{id}', {
        params: { path: { id } },
      })
    )
  }

  /**
   * Look up a single account by exact email address (#1783, #1786).
   * Returns 404 when no account matches.
   */
  async lookupUser(email: string): Promise<AdminUserDetail> {
    return unwrap(
      generatedClient.POST('/api/v1/admin/users/lookup', {
        body: { email },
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
