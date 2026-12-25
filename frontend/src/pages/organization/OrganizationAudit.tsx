import { useCallback, useMemo } from 'react'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { useOrganizationPermissions } from '@/hooks/useOrganizationPermissions'
import { PICKER_WIDTH } from '@/pages/admin/audit/AuditFilters'
import type { AuditPickerProps } from '@/pages/admin/audit/AuditLog'
import { AuditLog } from '@/pages/admin/audit/AuditLog'
import { ORGANIZATION_AUDIT_OPERATIONS } from '@/pages/admin/audit/operationLabels'
import { AdminSearchPicker } from '@/pages/admin/filters/AdminSearchPicker'
import { useAdminPagedSearch } from '@/pages/admin/filters/useAdminPagedSearch'

import { organizationAuditLog } from './organizationAuditService'
import type { OrganizationMember } from './organizationMembersService'
import { organizationMembersService } from './organizationMembersService'
import { OrganizationTeamPicker } from './OrganizationTeamPicker'

interface OrganizationAuditProps {
  organization: CurrentUserOrganization
}

/**
 * The organization's audit log (#1776): the instance's page over the events of
 * one organization. The route is gated on `org.audit.read`.
 */
export function OrganizationAudit({
  organization,
}: Readonly<OrganizationAuditProps>) {
  const { can } = useOrganizationPermissions(organization)
  const source = useMemo(
    () => organizationAuditLog(organization.id),
    [organization.id]
  )
  return (
    <AuditLog
      source={source}
      offeredOperations={ORGANIZATION_AUDIT_OPERATIONS}
      renderPickers={props => (
        <>
          <MemberPicker organizationId={organization.id} {...props} />
          {can('org.team.manage') && (
            <OrganizationTeamPicker
              organizationId={organization.id}
              value={props.teamId}
              onChange={props.onTeamIdChange}
              className={PICKER_WIDTH}
            />
          )}
        </>
      )}
    />
  )
}

type PickerProps = AuditPickerProps & { organizationId: string }

const memberId = (member: OrganizationMember) => member.user_id
const memberLabel = (member: OrganizationMember) => member.name || member.email
const memberDetail = (member: OrganizationMember) =>
  member.name ? member.email : undefined

function MemberPicker({
  organizationId,
  actorUserId,
  onActorUserIdChange,
}: Readonly<PickerProps>) {
  const fetchMembers = useCallback(
    async (search: string | undefined, page: number, limit: number) => {
      const response = await organizationMembersService.listMembers(
        organizationId,
        { status: 'active', page, limit, search }
      )
      return { items: response.members, totalPages: response.total_pages }
    },
    [organizationId]
  )
  const search = useAdminPagedSearch(fetchMembers, 'Failed to load members')
  return (
    <AdminSearchPicker
      value={actorUserId}
      onChange={onActorUserIdChange}
      search={search}
      getId={memberId}
      getLabel={memberLabel}
      getDetail={memberDetail}
      allLabel="All members"
      selectedFallback="Selected member"
      searchPlaceholder="Search name or email…"
      emptyText="No members found."
      aria-label="Filter by member"
      className={PICKER_WIDTH}
    />
  )
}
