import { Settings2 } from 'lucide-react'
import { Link } from 'react-router'

import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { AdminSavedFiltersMenu } from '@/pages/admin/savedFilters/AdminSavedFiltersMenu'
import { adminAuditService } from '@/services/adminAuditService'

import type { AuditLogSource } from './AuditLog'
import { AuditLog } from './AuditLog'

/**
 * The instance log has no user, team or project picker (#1783): an instance
 * admin does not list an organization's members, teams or projects, and the
 * log holds no event of a team or a project. The search box matches the
 * actor's email.
 */
const noPickers = () => null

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
      renderPickers={noPickers}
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
