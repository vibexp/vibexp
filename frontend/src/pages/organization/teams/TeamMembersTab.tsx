import { useCallback } from 'react'

import { Badge } from '@/components/ui/badge'
import { Card } from '@/components/ui/card'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatDate } from '@/lib/time'

import { ConfigPanel } from './ConfigPanel'
import { organizationTeamConfigService } from './organizationTeamConfigService'
import { useConfigSection } from './useConfigSection'

/** The team's members, read-only: the team's own page manages them. */
export function TeamMembersTab({ teamId }: Readonly<{ teamId: string }>) {
  const load = useCallback(
    () => organizationTeamConfigService.listMembers(teamId),
    [teamId]
  )
  const { data, loading, error } = useConfigSection(
    load,
    'Failed to load the members'
  )
  const members = data ?? []
  return (
    <ConfigPanel
      loading={loading}
      error={error}
      errorTitle="Failed to load the members"
    >
      <div className="space-y-2">
        <h2 className="text-sm font-semibold">Members</h2>
        {members.length === 0 ? (
          <p className="text-muted-foreground text-sm">
            This team has no members.
          </p>
        ) : (
          <Card className="overflow-hidden">
            <Table>
              <TableHeader>
                <TableRow className="bg-muted/40 hover:bg-muted/40">
                  <TableHead className="h-9 text-xs font-medium">
                    Email
                  </TableHead>
                  <TableHead className="h-9 text-xs font-medium">
                    Name
                  </TableHead>
                  <TableHead className="h-9 text-xs font-medium">
                    Role
                  </TableHead>
                  <TableHead className="h-9 text-xs font-medium">
                    Joined
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {members.map(m => (
                  <TableRow key={m.user_id}>
                    <TableCell className="py-3 text-sm">{m.email}</TableCell>
                    <TableCell className="py-3 text-sm">
                      {m.name || '—'}
                    </TableCell>
                    <TableCell className="py-3">
                      <Badge variant="outline">{m.role}</Badge>
                    </TableCell>
                    <TableCell className="text-muted-foreground py-3 text-xs">
                      {formatDate(m.joined_at)}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </Card>
        )}
      </div>
    </ConfigPanel>
  )
}
