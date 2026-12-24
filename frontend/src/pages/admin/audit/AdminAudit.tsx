import { Settings2 } from 'lucide-react'
import { useCallback } from 'react'
import { Link } from 'react-router'

import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { AdminSearchPicker } from '@/pages/admin/filters/AdminSearchPicker'
import { useAdminPagedSearch } from '@/pages/admin/filters/useAdminPagedSearch'
import { AdminSavedFiltersMenu } from '@/pages/admin/savedFilters/AdminSavedFiltersMenu'
import { AdminTeamPicker } from '@/pages/admin/teams/AdminTeamPicker'
import { adminAuditService } from '@/services/adminAuditService'
import type {
  AdminProjectListItem,
  AdminUserListItem,
} from '@/services/adminService'
import { adminService } from '@/services/adminService'

import { PICKER_WIDTH } from './AuditFilters'
import type { AuditLogSource, AuditPickerProps } from './AuditLog'
import { AuditLog } from './AuditLog'

const userId = (user: AdminUserListItem) => user.id
const userLabel = (user: AdminUserListItem) => user.name || user.email
const userDetail = (user: AdminUserListItem) =>
  user.name ? user.email : undefined
const resolveUserLabel = async (id: string) => {
  const user = await adminService.getUser(id)
  return user.name || user.email
}

const projectId = (project: AdminProjectListItem) => project.id
const projectLabel = (project: AdminProjectListItem) => project.name
const projectDetail = (project: AdminProjectListItem) => project.team.name
const resolveProjectLabel = async (id: string) =>
  (await adminService.getProject(id)).name

const INSTANCE_LOG: AuditLogSource = {
  list: params => adminAuditService.listEvents(params),
  exportCsv: params => adminAuditService.exportEvents(params),
}

/**
 * The instance audit log (#1517), with saved filter presets and a link to its
 * settings. Gated by the admin shell like every admin page; the API 404s
 * non-admins regardless.
 */
export function AdminAudit() {
  return (
    <AuditLog
      source={INSTANCE_LOG}
      renderPickers={props => <InstancePickers {...props} />}
      renderPresets={(currentQuery, onApply) => (
        <AdminSavedFiltersMenu
          list="audit"
          currentQuery={currentQuery}
          onApply={onApply}
        />
      )}
      actions={
        <>
          {/* Retention and IP/UA capture live in Settings (#1518). An
                    icon button, so the actions fit the filter row at 1280. */}
          <TooltipProvider>
            <Tooltip>
              <TooltipTrigger asChild>
                <Button variant="outline" size="icon-sm" asChild>
                  <Link
                    to="/admin/settings/audit-log"
                    aria-label="Audit settings"
                  >
                    <Settings2 className="size-4" aria-hidden />
                  </Link>
                </Button>
              </TooltipTrigger>
              <TooltipContent>Audit settings</TooltipContent>
            </Tooltip>
          </TooltipProvider>
        </>
      }
    />
  )
}

/** Every user, team and project of the instance, searched by name or email. */
function InstancePickers(props: Readonly<AuditPickerProps>) {
  const fetchUsers = useCallback(
    async (search: string | undefined, page: number, limit: number) => {
      const response = await adminService.listUsers({
        page,
        limit,
        search,
        sort_by: 'email',
        sort_order: 'asc',
      })
      return { items: response.users, totalPages: response.total_pages }
    },
    []
  )
  const fetchProjects = useCallback(
    async (search: string | undefined, page: number, limit: number) => {
      const response = await adminService.listProjects({
        page,
        limit,
        search,
        sort_by: 'name',
        sort_order: 'asc',
      })
      return { items: response.projects, totalPages: response.total_pages }
    },
    []
  )
  const userSearch = useAdminPagedSearch(fetchUsers, 'Failed to load users')
  const projectSearch = useAdminPagedSearch(
    fetchProjects,
    'Failed to load projects'
  )

  return (
    <>
      <AdminSearchPicker
        value={props.actorUserId}
        onChange={props.onActorUserIdChange}
        search={userSearch}
        getId={userId}
        getLabel={userLabel}
        getDetail={userDetail}
        resolveLabel={resolveUserLabel}
        allLabel="All users"
        selectedFallback="Selected user"
        searchPlaceholder="Search name or email…"
        emptyText="No users found."
        aria-label="Filter by user"
        className={PICKER_WIDTH}
      />
      <AdminTeamPicker
        value={props.teamId}
        onChange={props.onTeamIdChange}
        resolveName
        className={PICKER_WIDTH}
      />
      <AdminSearchPicker
        value={props.projectId}
        onChange={props.onProjectIdChange}
        search={projectSearch}
        getId={projectId}
        getLabel={projectLabel}
        getDetail={projectDetail}
        resolveLabel={resolveProjectLabel}
        allLabel="All projects"
        selectedFallback="Selected project"
        searchPlaceholder="Search projects…"
        emptyText="No projects found."
        aria-label="Filter by project"
        className={PICKER_WIDTH}
      />
    </>
  )
}
