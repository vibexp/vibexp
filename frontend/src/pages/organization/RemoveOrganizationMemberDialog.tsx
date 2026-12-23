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
import { Skeleton } from '@/components/ui/skeleton'
import { useErrorHandler } from '@/hooks/useErrorHandler'

import type {
  OrganizationMember,
  OrganizationTeam,
} from './organizationMembersService'
import { organizationMembersService } from './organizationMembersService'
import { CALLER, OwnerSelect } from './OwnerSelect'
import { useOwnerCandidates } from './useOwnerCandidates'

/** How long a removed member's private workspace is kept (#1747). */
export const WORKSPACE_HOLD_DAYS = 30

type OwnedTeams =
  | { state: 'loading' }
  | { state: 'loaded'; teams: OrganizationTeam[] }
  | { state: 'unknown' }

interface RemoveOrganizationMemberDialogProps {
  organizationId: string
  /** The member to remove; `null` closes the dialog. */
  member: OrganizationMember | null
  currentUserId: string | undefined
  /**
   * Whether the caller may list the organization's teams (`org.team.manage`),
   * which is how the teams the member owns are found. Without it the dialog
   * says their teams pass on, without naming them.
   */
  canListTeams: boolean
  onClose: () => void
  onRemoved: () => void
}

function OwnedTeamsSummary({
  owned,
  memberName,
}: Readonly<{ owned: OwnedTeams; memberName: string }>) {
  if (owned.state === 'loading') {
    return (
      <Skeleton className="h-10 w-full" data-testid="owned-teams-loading" />
    )
  }
  if (owned.state === 'unknown') {
    return (
      <p className="text-sm">
        Any team {memberName} owns passes to its new owner.
      </p>
    )
  }
  if (owned.teams.length === 0) {
    return (
      <p className="text-sm" data-testid="owned-teams-none">
        {memberName} owns no teams.
      </p>
    )
  }
  return (
    <div className="space-y-1.5">
      <p className="text-sm">
        {memberName} owns these teams, which pass to their new owner:
      </p>
      <ul
        className="list-disc space-y-0.5 pl-5 text-sm"
        data-testid="owned-teams-list"
      >
        {owned.teams.map(team => (
          <li key={team.id} className="font-medium">
            {team.name}
          </li>
        ))}
      </ul>
    </div>
  )
}

/**
 * Confirms removing a member from the organization, spelling out what happens
 * first: the teams they own change owner, their private workspace is frozen
 * and purged after 30 days unless restored or transferred, and their access
 * stops at once.
 */
export function RemoveOrganizationMemberDialog({
  organizationId,
  member,
  currentUserId,
  canListTeams,
  onClose,
  onRemoved,
}: Readonly<RemoveOrganizationMemberDialogProps>) {
  const { handleError } = useErrorHandler()
  const open = member !== null
  const memberId = member?.user_id
  const [owned, setOwned] = useState<OwnedTeams>({ state: 'loading' })
  const [newOwner, setNewOwner] = useState(CALLER)
  const [removing, setRemoving] = useState(false)
  const candidates = useOwnerCandidates(organizationId, memberId, open)

  useEffect(() => {
    if (!memberId) return
    setNewOwner(CALLER)
    if (!canListTeams) {
      setOwned({ state: 'unknown' })
      return
    }
    setOwned({ state: 'loading' })
    let cancelled = false
    organizationMembersService
      .listOwnedTeams(organizationId, memberId)
      .then(teams => {
        if (!cancelled) setOwned({ state: 'loaded', teams })
      })
      .catch((error: unknown) => {
        if (cancelled) return
        console.error('Failed to list the teams the member owns:', error)
        setOwned({ state: 'unknown' })
      })
    return () => {
      cancelled = true
    }
  }, [organizationId, memberId, canListTeams])

  const handleRemove = async () => {
    if (!member) return
    setRemoving(true)
    try {
      await organizationMembersService.removeMember(
        organizationId,
        member.user_id,
        newOwner === CALLER ? undefined : newOwner
      )
      onRemoved()
      onClose()
    } catch (error) {
      handleError(error, 'Failed to remove the member')
    } finally {
      setRemoving(false)
    }
  }

  const name = member?.name ?? 'This member'
  const ownsTeams = owned.state !== 'loaded' || owned.teams.length > 0

  return (
    <Dialog
      open={open}
      onOpenChange={next => {
        if (!next && !removing) onClose()
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Remove {name} from the organization?</DialogTitle>
          <DialogDescription>
            {name} loses access to every team of the organization at once.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4" data-testid="remove-member-consequences">
          <OwnedTeamsSummary owned={owned} memberName={name} />
          {ownsTeams && (
            <OwnerSelect
              id="remove-member-new-owner"
              label="New owner of their teams"
              value={newOwner}
              onChange={setNewOwner}
              candidates={candidates}
              currentUserId={currentUserId}
              disabled={removing}
            />
          )}
          <p className="text-sm" data-testid="workspace-hold-notice">
            Their private workspace is frozen. It is purged after{' '}
            {WORKSPACE_HOLD_DAYS} days unless you restore {name} or transfer the
            workspace to a team from the Removed tab.
          </p>
        </div>

        <DialogFooter className="gap-2 sm:gap-2">
          <Button variant="outline" onClick={onClose} disabled={removing}>
            Cancel
          </Button>
          <Button
            variant="destructive"
            disabled={removing || owned.state === 'loading'}
            data-testid="confirm-remove-member"
            onClick={() => {
              void handleRemove()
            }}
          >
            {removing ? 'Removing…' : 'Remove'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
