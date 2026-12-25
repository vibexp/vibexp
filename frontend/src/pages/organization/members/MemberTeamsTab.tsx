import { Link } from 'react-router'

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

import type { OrganizationMemberTeam } from './organizationMemberDetailService'

/** The organization's teams the member is in, already loaded with them. */
export function MemberTeamsTab({
  teams,
  linkTeams,
}: Readonly<{
  teams: readonly OrganizationMemberTeam[]
  /** Whether the caller may open the teams' pages (`org.team.manage`). */
  linkTeams: boolean
}>) {
  return (
    <div className="space-y-2">
      <h2 className="text-sm font-semibold">Team memberships</h2>
      {teams.length === 0 ? (
        <p className="text-muted-foreground text-sm">
          This member is not in any team of the organization.
        </p>
      ) : (
        <Card className="overflow-hidden">
          <Table>
            <TableHeader>
              <TableRow className="bg-muted/40 hover:bg-muted/40">
                <TableHead className="h-9 text-xs font-medium">Team</TableHead>
                <TableHead className="h-9 text-xs font-medium">Role</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {teams.map(team => (
                <TableRow key={team.id}>
                  <TableCell className="py-3 text-sm">
                    {linkTeams ? (
                      <Link
                        to={`/organization/teams/${team.id}`}
                        className="hover:underline"
                      >
                        {team.name}
                      </Link>
                    ) : (
                      team.name
                    )}
                  </TableCell>
                  <TableCell className="py-3">
                    <Badge variant="outline">{team.role}</Badge>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </Card>
      )}
    </div>
  )
}
