import type { ColumnDef } from '@tanstack/react-table'
import { RefreshCw, Trash2 } from 'lucide-react'

import { CopyButton } from '@/components/CopyButton'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { formatDate } from '@/lib/time'
import type { OrganizationInvitation } from '@/services/organizationInvitationService'
import { invitationAcceptUrl } from '@/utils/invitationDisplay'

import { INVITATION_ROLE_LABELS, isExpired } from './organizationInviteForm'
import { ROLE_LABELS } from './organizationMemberColumns'

export interface InvitationColumnsOptions {
  /** Team names by id, to label the assignments. */
  teamNames: ReadonlyMap<string, string>
  /** The time "expired" is judged against. */
  now: number
  busyId: string | null
  onResend: (invitation: OrganizationInvitation) => void
  onRevoke: (invitation: OrganizationInvitation) => void
}

function TeamsCell({
  invitation,
  teamNames,
}: Readonly<{
  invitation: OrganizationInvitation
  teamNames: ReadonlyMap<string, string>
}>) {
  if (invitation.team_assignments.length === 0) {
    return <span className="text-muted-foreground text-xs">—</span>
  }
  return (
    <ul className="space-y-0.5 text-sm">
      {invitation.team_assignments.map(assignment => (
        <li key={assignment.team_id}>
          {teamNames.get(assignment.team_id) ?? 'Unknown team'}
          <span className="text-muted-foreground text-xs">
            {' '}
            ({INVITATION_ROLE_LABELS[assignment.role]})
          </span>
        </li>
      ))}
    </ul>
  )
}

/** Columns of the pending-invitations list on the Members page. */
export function invitationColumns({
  teamNames,
  now,
  busyId,
  onResend,
  onRevoke,
}: InvitationColumnsOptions): ColumnDef<OrganizationInvitation>[] {
  return [
    {
      id: 'email',
      header: 'Email',
      cell: ({ row }) => (
        <span className="text-sm font-medium">
          {row.original.invitee_email}
        </span>
      ),
    },
    {
      id: 'role',
      header: 'Role',
      cell: ({ row }) => (
        <Badge variant="outline">{ROLE_LABELS[row.original.role]}</Badge>
      ),
    },
    {
      id: 'teams',
      header: 'Teams',
      cell: ({ row }) => (
        <TeamsCell invitation={row.original} teamNames={teamNames} />
      ),
    },
    {
      id: 'expires_at',
      header: 'Expires',
      cell: ({ row }) => (
        <span className="text-muted-foreground flex items-center gap-2 whitespace-nowrap text-xs">
          {formatDate(row.original.expires_at)}
          {isExpired(row.original, now) && (
            <Badge variant="destructive" data-testid="org-invitation-expired">
              Expired
            </Badge>
          )}
        </span>
      ),
    },
    {
      id: 'actions',
      enableHiding: false,
      cell: ({ row }) => {
        const invitation = row.original
        const busy = busyId === invitation.id
        return (
          <div className="flex justify-end gap-2">
            {invitation.token && (
              <CopyButton
                value={invitationAcceptUrl(invitation.token)}
                size="sm"
                variant="outline"
                label="Copy link"
                testId={`org-invitation-copy-${invitation.id}`}
              />
            )}
            <Button
              variant="outline"
              size="sm"
              disabled={busy}
              aria-label={`Resend the invitation to ${invitation.invitee_email}`}
              data-testid="org-invitation-resend"
              onClick={() => {
                onResend(invitation)
              }}
            >
              <RefreshCw className="size-4" />
              Resend
            </Button>
            <Button
              variant="ghost"
              size="icon"
              disabled={busy}
              aria-label={`Revoke the invitation to ${invitation.invitee_email}`}
              data-testid="org-invitation-revoke"
              onClick={() => {
                onRevoke(invitation)
              }}
            >
              <Trash2 className="size-4" />
            </Button>
          </div>
        )
      },
    },
  ]
}
