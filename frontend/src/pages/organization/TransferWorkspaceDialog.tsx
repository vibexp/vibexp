import { useEffect, useState } from 'react'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { toast } from '@/lib/toast'

import type { OrganizationMember } from './organizationMembersService'
import { organizationMembersService } from './organizationMembersService'
import { CALLER, OwnerSelect } from './OwnerSelect'
import { useOwnerCandidates } from './useOwnerCandidates'

/** The spec's `maxLength` for the new team's name. */
export const TEAM_NAME_MAX = 100

interface TransferWorkspaceDialogProps {
  organizationId: string
  /** The removed member whose workspace moves; `null` closes the dialog. */
  member: OrganizationMember | null
  currentUserId: string | undefined
  onClose: () => void
  onTransferred: () => void
}

/**
 * Turns a removed member's private workspace into a team of the organization,
 * named by the caller and owned by them or by a member they pick.
 */
export function TransferWorkspaceDialog({
  organizationId,
  member,
  currentUserId,
  onClose,
  onTransferred,
}: Readonly<TransferWorkspaceDialogProps>) {
  const { handleError } = useErrorHandler()
  const open = member !== null
  const memberId = member?.user_id
  const memberName = member?.name
  const [name, setName] = useState('')
  const [owner, setOwner] = useState(CALLER)
  const [submitting, setSubmitting] = useState(false)
  const candidates = useOwnerCandidates(organizationId, memberId, open)

  useEffect(() => {
    if (!memberId) return
    setName(memberName ? `${memberName}'s workspace` : '')
    setOwner(CALLER)
  }, [memberId, memberName])

  const trimmed = name.trim()
  const valid = trimmed.length > 0 && trimmed.length <= TEAM_NAME_MAX

  const handleTransfer = async () => {
    if (!member || !valid) return
    setSubmitting(true)
    try {
      const team = await organizationMembersService.transferWorkspace(
        organizationId,
        member.user_id,
        {
          name: trimmed,
          ...(owner === CALLER ? {} : { owner_user_id: owner }),
        }
      )
      toast.success(`The workspace is now the team ${team.name}`)
      onTransferred()
      onClose()
    } catch (error) {
      handleError(error, 'Failed to transfer the workspace')
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={next => {
        if (!next && !submitting) onClose()
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Transfer the workspace of {member?.name}</DialogTitle>
          <DialogDescription>
            Their private workspace becomes a team of the organization, with
            everything in it. {member?.name} has no access to it.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="transfer-workspace-name">
              Team name <span className="text-destructive">*</span>
            </Label>
            <Input
              id="transfer-workspace-name"
              value={name}
              maxLength={TEAM_NAME_MAX}
              disabled={submitting}
              onChange={event => {
                setName(event.target.value)
              }}
            />
          </div>
          <OwnerSelect
            id="transfer-workspace-owner"
            label="Team owner"
            value={owner}
            onChange={setOwner}
            candidates={candidates}
            currentUserId={currentUserId}
            disabled={submitting}
          />
        </div>

        <DialogFooter className="gap-2 sm:gap-2">
          <Button variant="outline" onClick={onClose} disabled={submitting}>
            Cancel
          </Button>
          <Button
            disabled={submitting || !valid}
            data-testid="confirm-transfer-workspace"
            onClick={() => {
              void handleTransfer()
            }}
          >
            {submitting ? 'Transferring…' : 'Transfer'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
