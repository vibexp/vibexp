import { Ban, Pencil, Trash2, UserCheck } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { useAuth } from '@/contexts/useAuth'
import type {
  AdminUserDeleteBlockedResponse,
  AdminUserDetail,
} from '@/services/adminService'
import { adminService } from '@/services/adminService'
import { getErrorMessage } from '@/utils/errorHandling'

import { actionBlockedReason, canActOn } from './adminUserGuards'
import { DeleteUserDialog } from './DeleteUserDialog'
import { useAccountLinkSettings } from './useAccountLinkSettings'
import type { UserFormValues } from './UserFormDialog'
import { UserFormDialog } from './UserFormDialog'
import { UserNotifications } from './UserNotifications'
import { signInActionsNote, UserSignInActions } from './UserSignInActions'
import { UserSummaryCard } from './UserSummaryCard'

export interface AccountSectionProps {
  /** The account, as the instance-admin endpoint returned it. */
  user: AdminUserDetail
  onChanged: (user: AdminUserDetail) => void
  /** Re-reads the account after a link may have changed it. */
  onRefresh: () => void
  onDeleted: () => void
}

/**
 * A person's account on the instance (#1777): status, sign-in methods,
 * notification settings and the account actions (#459, #1443). For instance
 * admins only, whatever their role in the organization; the caller shows it
 * once the instance-admin endpoint has returned the account.
 */
export function AccountSection({
  user,
  onChanged,
  onRefresh,
  onDeleted,
}: Readonly<AccountSectionProps>) {
  const { user: actingAdmin } = useAuth()

  const [editOpen, setEditOpen] = useState(false)
  const [saving, setSaving] = useState(false)
  const [editError, setEditError] = useState<string | null>(null)

  const [statusDialogOpen, setStatusDialogOpen] = useState(false)
  const [statusWorking, setStatusWorking] = useState(false)

  const [deleteOpen, setDeleteOpen] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [refusal, setRefusal] = useState<AdminUserDeleteBlockedResponse | null>(
    null
  )

  const suspended = user.status === 'suspended'
  // Deleted by an admin (#1912) or retired after 30 days without an organization
  // (#1748): the server refuses to suspend, reactivate or delete it, so none of
  // these is offered (#1831).
  const retired = user.status === 'deleted'
  const actionable = canActOn(user, actingAdmin)
  const blockedReason = actionBlockedReason(user, actingAdmin)
  const { passwordLogin, emailLinks } = useAccountLinkSettings()
  const signInNote = signInActionsNote(user, actionable, passwordLogin)

  const handleEdit = (values: UserFormValues) => {
    setSaving(true)
    setEditError(null)
    adminService
      .updateUser(user.id, { name: values.name })
      .then(updated => {
        onChanged(updated)
        setEditOpen(false)
        toast.success('User updated')
      })
      .catch((err: unknown) => {
        setEditError(getErrorMessage(err, 'Failed to update the user'))
      })
      .finally(() => {
        setSaving(false)
      })
  }

  const handleStatusChange = () => {
    setStatusWorking(true)
    const action = suspended
      ? adminService.reactivateUser(user.id)
      : adminService.suspendUser(user.id)
    action
      .then(updated => {
        onChanged(updated)
        setStatusDialogOpen(false)
        toast.success(suspended ? 'User reactivated' : 'User suspended')
      })
      .catch((err: unknown) => {
        // Also covers the server's 409 for a config-listed instance admin, which
        // the client cannot identify up front — the reason comes from the API
        // rather than from a guess made here.
        toast.error(
          getErrorMessage(
            err,
            suspended ? 'Failed to reactivate' : 'Failed to suspend'
          )
        )
      })
      .finally(() => {
        setStatusWorking(false)
      })
  }

  const handleDelete = () => {
    setDeleting(true)
    setRefusal(null)
    adminService
      .deleteUser(user.id)
      .then(result => {
        // Narrowed with `in` rather than on `result.deleted`, which keeps the
        // refusal branch typed without relying on boolean-discriminant narrowing.
        if (!('refusal' in result)) {
          toast.success('User deleted')
          onDeleted()
          return
        }
        // A refusal keeps the dialog open and switches it to the blocked state.
        // Nothing was deleted, and the blocker list is the actionable part.
        setRefusal(result.refusal)
      })
      .catch((err: unknown) => {
        toast.error(getErrorMessage(err, 'Failed to delete the user'))
      })
      .finally(() => {
        setDeleting(false)
      })
  }

  return (
    <section className="space-y-6" aria-label="Account">
      <Alert>
        <AlertTitle>This account on the whole instance</AlertTitle>
        <AlertDescription>
          Only instance admins see this. What you do here applies to the account
          on the whole instance, not only in this organization.
        </AlertDescription>
      </Alert>

      <div className="flex flex-wrap items-center gap-2">
        <UserSignInActions
          user={user}
          actionable={actionable}
          passwordLogin={passwordLogin}
          emailLinks={emailLinks}
          onChanged={() => {
            onRefresh()
          }}
        />
        {!retired && (
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              setEditError(null)
              setEditOpen(true)
            }}
          >
            <Pencil className="mr-2 size-4" aria-hidden />
            Edit
          </Button>
        )}
        {!retired && (
          <Button
            variant="outline"
            size="sm"
            disabled={!actionable}
            title={blockedReason ?? undefined}
            onClick={() => {
              setStatusDialogOpen(true)
            }}
          >
            {suspended ? (
              <UserCheck className="mr-2 size-4" aria-hidden />
            ) : (
              <Ban className="mr-2 size-4" aria-hidden />
            )}
            {suspended ? 'Reactivate' : 'Suspend'}
          </Button>
        )}
        {!retired && (
          <Button
            variant="destructive"
            size="sm"
            disabled={!actionable}
            title={blockedReason ?? undefined}
            onClick={() => {
              setDeleteOpen(true)
            }}
          >
            <Trash2 className="mr-2 size-4" aria-hidden />
            Delete
          </Button>
        )}
      </div>

      {blockedReason && (
        <p className="text-muted-foreground text-sm">{blockedReason}</p>
      )}
      {retired && (
        <p
          className="text-muted-foreground text-sm"
          data-testid="user-retired-note"
        >
          This account was deleted: it can no longer be edited, suspended,
          reactivated, deleted or sent links.
        </p>
      )}
      {signInNote && (
        <p
          className="text-muted-foreground text-sm"
          data-testid="sign-in-actions-note"
        >
          {signInNote}
        </p>
      )}

      <UserSummaryCard user={user} />
      <UserNotifications userId={user.id} />

      <UserFormDialog
        open={editOpen}
        onOpenChange={setEditOpen}
        mode="edit"
        initial={{ name: user.name, email: user.email }}
        submitting={saving}
        error={editError}
        onSubmit={handleEdit}
      />

      <ConfirmDialog
        open={statusDialogOpen}
        onOpenChange={setStatusDialogOpen}
        title={suspended ? 'Reactivate this user?' : 'Suspend this user?'}
        description={
          suspended
            ? `This acts on the whole instance, not only this organization. ${user.email} will be able to sign in again, and their existing API keys and tokens start working immediately.`
            : `This acts on the whole instance, not only this organization. ${user.email} will be signed out everywhere and cannot sign in, with a password or through an identity provider, until reactivated. Sessions, API keys and MCP tokens stop working immediately, not at expiry. Their account at an identity provider is not changed, and you can undo this at any time.`
        }
        confirmLabel={suspended ? 'Reactivate' : 'Suspend'}
        variant={suspended ? 'default' : 'destructive'}
        loading={statusWorking}
        onConfirm={handleStatusChange}
      />

      <DeleteUserDialog
        open={deleteOpen}
        onOpenChange={open => {
          setDeleteOpen(open)
          // Cleared on close, not on open: tying it to the dialog's lifecycle
          // means every way of dismissing it — the footer button, the X,
          // Escape, an outside click — leaves a clean state, rather than
          // relying on each opener to remember.
          if (!open) setRefusal(null)
        }}
        user={user}
        refusal={refusal}
        deleting={deleting}
        onConfirm={handleDelete}
        canSuspendInstead={!suspended}
        onSuspendInstead={() => {
          setDeleteOpen(false)
          setStatusDialogOpen(true)
        }}
      />
    </section>
  )
}
