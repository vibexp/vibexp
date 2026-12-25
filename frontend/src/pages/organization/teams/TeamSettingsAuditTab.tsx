import { useCallback, useState } from 'react'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatDateTime } from '@/lib/time'
import {
  carriedCredential,
  describeResource,
  isCopyEntry,
  surfaceLabel,
} from '@/pages/teams/settings/audit/settingsAuditFormat'
import type { AdminTeamSettingsAuditEntry } from '@/services/adminService'

import { ConfigPanel } from './ConfigPanel'
import type { TeamConfigTabProps } from './organizationTeamConfigService'
import { organizationTeamConfigService } from './organizationTeamConfigService'
import { shortId } from './teamConfigFormat'
import { useConfigSection } from './useConfigSection'

const PER_PAGE = 20

/**
 * The source team by name, or the id once that team is gone. An entry that is
 * not a copy (a status change) has no source team, which reads as a dash.
 */
function sourceTeam(entry: AdminTeamSettingsAuditEntry): string {
  if (!isCopyEntry(entry)) return '—'
  if (entry.source_team_name) return entry.source_team_name
  if (entry.source_team_id) {
    return `Deleted team ${shortId(entry.source_team_id)}`
  }
  return 'Unknown team'
}

function AuditRow({ entry }: Readonly<{ entry: AdminTeamSettingsAuditEntry }>) {
  return (
    <TableRow data-testid="settings-audit-row">
      <TableCell className="text-muted-foreground py-3 text-xs whitespace-nowrap">
        {formatDateTime(entry.created_at)}
      </TableCell>
      <TableCell className="py-3 text-sm">
        {surfaceLabel(entry.surface)}
      </TableCell>
      <TableCell className="py-3 text-sm">
        {entry.actor_name ?? (
          <span className="text-muted-foreground italic">Deleted user</span>
        )}
      </TableCell>
      <TableCell className="py-3 text-sm">{sourceTeam(entry)}</TableCell>
      <TableCell className="py-3 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <span>{describeResource(entry)}</span>
          {carriedCredential(entry) && (
            <Badge variant="secondary" className="font-normal">
              Included an API key
            </Badge>
          )}
        </div>
      </TableCell>
    </TableRow>
  )
}

function Pager({
  page,
  totalPages,
  totalCount,
  onPageChange,
}: Readonly<{
  page: number
  totalPages: number
  totalCount: number | null
  onPageChange: (next: number) => void
}>) {
  return (
    <div className="flex items-center justify-between">
      <p className="text-muted-foreground text-sm">
        Page {page} of {Math.max(totalPages, page)}
        {totalCount !== null &&
          ` · ${String(totalCount)} ${totalCount === 1 ? 'entry' : 'entries'}`}
      </p>
      <div className="flex gap-2">
        <Button
          variant="outline"
          size="sm"
          disabled={page <= 1}
          onClick={() => {
            onPageChange(page - 1)
          }}
        >
          Previous
        </Button>
        <Button
          variant="outline"
          size="sm"
          disabled={page >= totalPages}
          onClick={() => {
            onPageChange(page + 1)
          }}
        >
          Next
        </Button>
      </div>
    </div>
  )
}

/**
 * The team's settings audit log — configuration copied in from other teams,
 * and changes to its custom statuses — newest first, 20 per page (read-only).
 *
 * The pager sits outside the panel so a failed later page still offers a way
 * back rather than stranding the admin on an error.
 */
export function TeamSettingsAuditTab({
  organizationId,
  teamId,
}: Readonly<TeamConfigTabProps>) {
  const [page, setPage] = useState(1)
  const load = useCallback(
    () =>
      organizationTeamConfigService.listSettingsAudit(organizationId, teamId, {
        page,
        limit: PER_PAGE,
      }),
    [organizationId, teamId, page]
  )
  const { data, loading, error } = useConfigSection(
    load,
    'Failed to load the settings audit log'
  )
  const hasEntries = !error && (data?.entries.length ?? 0) > 0
  const showPager = !loading && (page > 1 || hasEntries)

  return (
    <div className="space-y-4">
      <ConfigPanel
        loading={loading}
        error={error}
        errorTitle="Failed to load the settings audit log"
        empty={data?.entries.length === 0 && page === 1}
        emptyMessage="Nothing has been copied into this team, and none of its custom statuses have changed."
      >
        {data && (
          <Card className="overflow-hidden">
            <Table>
              <TableHeader>
                <TableRow className="bg-muted/40 hover:bg-muted/40">
                  <TableHead className="h-9 text-xs font-medium">
                    When
                  </TableHead>
                  <TableHead className="h-9 text-xs font-medium">
                    Surface
                  </TableHead>
                  <TableHead className="h-9 text-xs font-medium">
                    Actor
                  </TableHead>
                  <TableHead className="h-9 text-xs font-medium">
                    Source team
                  </TableHead>
                  <TableHead className="h-9 text-xs font-medium">
                    What
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {data.entries.map(entry => (
                  <AuditRow key={entry.id} entry={entry} />
                ))}
              </TableBody>
            </Table>
          </Card>
        )}
      </ConfigPanel>
      {showPager && (
        <Pager
          page={page}
          totalPages={error ? page : (data?.total_pages ?? 1)}
          totalCount={error ? null : (data?.total_count ?? null)}
          onPageChange={setPage}
        />
      )}
    </div>
  )
}
