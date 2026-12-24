import type { operations } from '@vibexp/api-client'

import {
  generatedClient,
  longRunningClient,
  unwrap,
  unwrapWithResponse,
} from '@/lib/apiClientGenerated'
import type { AuditLogSource } from '@/pages/admin/audit/AuditLog'
import type {
  AdminAuditExportParams,
  AdminAuditListParams,
} from '@/services/adminAuditService'
import type { SameShape } from '@/services/adminService'
import { toCsvExport } from '@/services/adminService'

type ListQuery = NonNullable<
  operations['listOrganizationAuditEvents']['parameters']['query']
>
type ExportQuery = NonNullable<
  operations['exportOrganizationAuditEvents']['parameters']['query']
>

/**
 * Compile-time parity with the instance's log, whose page this one shares: a
 * filter only one of the two takes fails `tsc -b` instead of being ignored.
 */
export const ORGANIZATION_AUDIT_PARAMS_MATCH_INSTANCE: [
  SameShape<ListQuery, AdminAuditListParams>,
  SameShape<ExportQuery, AdminAuditExportParams>,
] = [true, true]

/** An organization's audit log (#1771); both calls need `org.audit.read`. */
export function organizationAuditLog(organizationId: string): AuditLogSource {
  const path = { organization_id: organizationId }
  return {
    list: query =>
      unwrap(
        generatedClient.GET(
          '/api/v1/organizations/{organization_id}/audit-events',
          { params: { path, query } }
        )
      ),
    exportCsv: async query => {
      const { data, response } = await unwrapWithResponse(
        longRunningClient.GET(
          '/api/v1/organizations/{organization_id}/audit-events/export',
          { params: { path, query }, parseAs: 'blob' }
        )
      )
      return toCsvExport(data, response, 'audit')
    },
  }
}
