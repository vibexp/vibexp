import { Mail } from 'lucide-react'
import { useCallback, useMemo, useState } from 'react'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { EmptyState } from '@/components/EmptyState'
import {
  ListPage,
  listPageStatus,
  ListTable,
} from '@/components/patterns/list-page'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import { toast } from '@/lib/toast'
import type { OrganizationInvitation } from '@/services/organizationInvitationService'
import { organizationInvitationService } from '@/services/organizationInvitationService'

import { invitationColumns } from './organizationInvitationColumns'
import type { OrganizationTeam } from './organizationMembersService'
import { useOrganizationInvitations } from './useOrganizationInvitations'

interface OrganizationInvitationsListProps {
  organizationId: string
  teams: OrganizationTeam[]
  /** Bumped by the page after an invite, to refetch. */
  reloadKey: number
}

/**
 * The organization's pending invitations (#1750), for a caller holding
 * `org.member.invite`. Expired invitations stay listed, marked, so they can
 * be resent or revoked.
 */
export function OrganizationInvitationsList({
  organizationId,
  teams,
  reloadKey,
}: Readonly<OrganizationInvitationsListProps>) {
  const { handleError } = useErrorHandler()
  const [page, setPage] = useState(1)
  const [localReload, setLocalReload] = useState(0)
  const [busyId, setBusyId] = useState<string | null>(null)
  const [revoking, setRevoking] = useState<OrganizationInvitation | null>(null)
  const [revokeBusy, setRevokeBusy] = useState(false)
  // Judged once per load, so a row does not flip to Expired mid-render.
  const [now, setNow] = useState(() => Date.now())

  const list = useOrganizationInvitations(
    organizationId,
    page,
    reloadKey + localReload
  )
  const refetch = useCallback(() => {
    setNow(Date.now())
    setLocalReload(key => key + 1)
  }, [])

  const handleResend = useCallback(
    async (invitation: OrganizationInvitation) => {
      setBusyId(invitation.id)
      try {
        await organizationInvitationService.resend(
          organizationId,
          invitation.id
        )
        toast.success(`Invitation resent to ${invitation.invitee_email}`)
        refetch()
      } catch (error) {
        handleError(error, 'Failed to resend the invitation')
      } finally {
        setBusyId(null)
      }
    },
    [organizationId, handleError, refetch]
  )

  const handleRevoke = async () => {
    if (!revoking) return
    setRevokeBusy(true)
    try {
      await organizationInvitationService.revoke(organizationId, revoking.id)
      toast.success(`Invitation to ${revoking.invitee_email} revoked`)
      setRevoking(null)
      refetch()
    } catch (error) {
      handleError(error, 'Failed to revoke the invitation')
    } finally {
      setRevokeBusy(false)
    }
  }

  const columns = useMemo(
    () =>
      invitationColumns({
        teamNames: new Map(teams.map(team => [team.id, team.name])),
        now,
        busyId,
        onResend: invitation => {
          void handleResend(invitation)
        },
        onRevoke: setRevoking,
      }),
    [teams, now, busyId, handleResend]
  )

  return (
    <section className="space-y-3" data-testid="org-invitations">
      <h2 className="text-base font-semibold">Pending invitations</h2>
      <ListPage.Body
        status={listPageStatus(
          list.loading,
          list.error,
          list.invitations.length === 0
        )}
        loadingRows={2}
        errorTitle="Failed to load the invitations"
        errorMessage={list.error}
        empty={
          <EmptyState
            icon={Mail}
            title="No pending invitations"
            description="People you invite are listed here until they accept."
          />
        }
      >
        <ListTable rows={list.invitations} columns={columns} />
      </ListPage.Body>
      <ListPage.Footer
        count={{
          visible: list.invitations.length,
          total: list.total,
          noun: 'invitation',
        }}
        pagination={{
          page,
          totalPages: list.totalPages,
          onPageChange: setPage,
        }}
        hideCount={list.loading}
      />
      <ConfirmDialog
        open={revoking !== null}
        onOpenChange={open => {
          if (!open && !revokeBusy) setRevoking(null)
        }}
        title={`Revoke the invitation to ${revoking?.invitee_email ?? ''}?`}
        description="The link in the invitation stops working."
        confirmLabel="Revoke"
        variant="destructive"
        loading={revokeBusy}
        onConfirm={handleRevoke}
      />
    </section>
  )
}
