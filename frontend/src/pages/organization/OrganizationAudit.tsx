import { useCallback, useMemo } from 'react'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { useOrganizationPermissions } from '@/hooks/useOrganizationPermissions'
import { PICKER_WIDTH } from '@/pages/admin/audit/AuditFilters'
import type { AuditPickerProps } from '@/pages/admin/audit/AuditLog'
import { AuditLog } from '@/pages/admin/audit/AuditLog'
import { AdminSearchPicker } from '@/pages/admin/filters/AdminSearchPicker'
import { useAdminPagedSearch } from '@/pages/admin/filters/useAdminPagedSearch'

import { organizationAuditLog } from './organizationAuditService'
import type {
  OrganizationMember,
  OrganizationTeam,
} from './organizationMembersService'
import { organizationMembersService } from './organizationMembersService'
import { organizationTeamsService } from './organizationTeamsService'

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
      renderPickers={props => (
        <>
          <MemberPicker organizationId={organization.id} {...props} />
          {can('org.team.manage') && (
            <TeamPicker organizationId={organization.id} {...props} />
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

const teamId = (team: OrganizationTeam) => team.id
const teamLabel = (team: OrganizationTeam) => team.name

function TeamPicker({
  organizationId,
  teamId: value,
  onTeamIdChange,
}: Readonly<PickerProps>) {
  const fetchTeams = useCallback(
    async (search: string | undefined, page: number) => {
      const response = await organizationTeamsService.list(organizationId, {
        page,
        search,
      })
      return { items: response.teams, totalPages: response.total_pages }
    },
    [organizationId]
  )
  const search = useAdminPagedSearch(fetchTeams, 'Failed to load teams')
  return (
    <AdminSearchPicker
      value={value}
      onChange={onTeamIdChange}
      search={search}
      getId={teamId}
      getLabel={teamLabel}
      allLabel="All teams"
      selectedFallback="Selected team"
      searchPlaceholder="Search teams…"
      emptyText="No teams found."
      aria-label="Filter by team"
      className={PICKER_WIDTH}
    />
  )
}
