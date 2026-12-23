import { AlertCircle, Info, Mail, Send } from 'lucide-react'
import { useRef, useState } from 'react'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { toast } from '@/lib/toast'
import type { OrganizationInvitationRole } from '@/services/organizationInvitationService'
import { organizationInvitationService } from '@/services/organizationInvitationService'
import { getErrorMessage } from '@/utils/errorHandling'

import type { TeamAssignmentRow } from './organizationInviteForm'
import {
  alreadyInvitedNotice,
  buildInvitationRequest,
  INVITATION_ROLE_LABELS,
} from './organizationInviteForm'
import type { OrganizationTeam } from './organizationMembersService'
import { TeamAssignmentRows } from './TeamAssignmentRows'

interface InviteOrganizationMembersModalProps {
  open: boolean
  organizationId: string
  organizationName: string
  /** The teams invitations may assign; empty hides the team section. */
  teams: OrganizationTeam[]
  onClose: () => void
  /** Called after at least one invitation was created. */
  onInvited: () => void
}

function invitationsSent(count: number): string {
  return count === 1 ? 'Invitation sent' : `${String(count)} invitations sent`
}

/**
 * Invites people to the organization (#1750): one or more emails, a role in
 * the organization, and optionally teams to join with a role in each.
 */
export function InviteOrganizationMembersModal({
  open,
  organizationId,
  organizationName,
  teams,
  onClose,
  onInvited,
}: Readonly<InviteOrganizationMembersModalProps>) {
  const [emailsText, setEmailsText] = useState('')
  const [role, setRole] = useState<OrganizationInvitationRole>('member')
  const [rows, setRows] = useState<TeamAssignmentRow[]>([])
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const nextKey = useRef(0)

  const reset = () => {
    setEmailsText('')
    setRole('member')
    setRows([])
    setError(null)
    setNotice(null)
  }

  const close = () => {
    reset()
    onClose()
  }

  const submit = async () => {
    setError(null)
    setNotice(null)
    const result = buildInvitationRequest(emailsText, role, rows)
    if (!result.ok) {
      setError(result.error)
      return
    }
    setSubmitting(true)
    try {
      const response = await organizationInvitationService.create(
        organizationId,
        result.request
      )
      if (response.invitations.length > 0) {
        toast.success(invitationsSent(response.invitations.length))
        onInvited()
      }
      if (response.already_invited.length > 0) {
        // Keep the dialog open: the notice is the answer for those addresses.
        setEmailsText(response.already_invited.join('\n'))
        setNotice(alreadyInvitedNotice(response.already_invited))
        return
      }
      close()
    } catch (err) {
      setError(getErrorMessage(err, 'Failed to send invitations'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={next => {
        if (!next && !submitting) close()
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Invite people</DialogTitle>
          <DialogDescription>
            Invite people to join{' '}
            <span className="text-foreground font-semibold">
              {organizationName}
            </span>
            .
          </DialogDescription>
        </DialogHeader>

        <form
          onSubmit={event => {
            event.preventDefault()
            void submit()
          }}
          className="space-y-4"
        >
          <div className="space-y-1.5">
            <Label htmlFor="org-invite-emails">Email addresses</Label>
            <Textarea
              id="org-invite-emails"
              value={emailsText}
              onChange={event => {
                setEmailsText(event.target.value)
              }}
              placeholder={'ada@example.com\ngrace@example.com'}
              rows={4}
              disabled={submitting}
            />
            <p className="text-muted-foreground flex items-center gap-1.5 text-xs">
              <Mail className="size-3" />
              Up to 50 addresses, separated by commas, semicolons or new lines.
            </p>
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="org-invite-role">Role in the organization</Label>
            <Select
              value={role}
              disabled={submitting}
              onValueChange={value => {
                setRole(value as OrganizationInvitationRole)
              }}
            >
              <SelectTrigger id="org-invite-role">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="member">
                  {INVITATION_ROLE_LABELS.member}
                </SelectItem>
                <SelectItem value="admin">
                  {INVITATION_ROLE_LABELS.admin}
                </SelectItem>
              </SelectContent>
            </Select>
          </div>

          {teams.length > 0 && (
            <TeamAssignmentRows
              rows={rows}
              teams={teams}
              disabled={submitting}
              onAdd={() => {
                nextKey.current += 1
                const key = nextKey.current
                setRows(prev => [...prev, { key, teamId: '', role: 'member' }])
              }}
              onChange={row => {
                setRows(prev => prev.map(r => (r.key === row.key ? row : r)))
              }}
              onRemove={key => {
                setRows(prev => prev.filter(r => r.key !== key))
              }}
            />
          )}

          {notice && (
            <Alert data-testid="org-invite-already-invited">
              <Info className="size-4" />
              <AlertDescription>{notice}</AlertDescription>
            </Alert>
          )}
          {error && (
            <Alert variant="destructive">
              <AlertCircle className="size-4" />
              <AlertDescription className="whitespace-pre-line">
                {error}
              </AlertDescription>
            </Alert>
          )}

          <DialogFooter className="gap-2 sm:gap-2">
            <Button
              type="button"
              variant="outline"
              onClick={close}
              disabled={submitting}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              disabled={submitting}
              data-testid="org-invite-submit"
            >
              <Send className="size-4" />
              {submitting ? 'Sending…' : 'Send invitations'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
