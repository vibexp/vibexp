import { AlertTriangle } from 'lucide-react'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import type { AdminUserDetail } from '@/services/adminService'

export interface DeleteUserDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  user: AdminUserDetail
  /**
   * Why the server refused, when the delete came back 409. Its presence
   * switches the dialog from "confirm" to "blocked": the reason stays on screen
   * instead of passing by in a toast.
   */
  refusal: string | null
  deleting: boolean
  onConfirm: () => void
  /** Offered as the reversible alternative from the confirm state. */
  onSuspendInstead?: () => void
  canSuspendInstead: boolean
}

/**
 * Confirmation for the only destructive action in the admin portal.
 *
 * Two states:
 * - **confirm** — names the user, spells out what is removed, what is kept
 *   for 30 days and what stays (#1912, #1990), and offers
 *   suspension as the reversible alternative. The destructive button is not the
 *   default focus, so Enter cannot delete an account.
 * - **blocked** — the server refused (409) and *nothing was deleted*. Its reason
 *   is shown, and there is no destructive button at all. The shared teams the
 *   user owns are no reason: they pass to an owner of their organization.
 */
export function DeleteUserDialog({
  open,
  onOpenChange,
  user,
  refusal,
  deleting,
  onConfirm,
  onSuspendInstead,
  canSuspendInstead,
}: Readonly<DeleteUserDialogProps>) {
  const label = user.name || user.email
  const blocked = refusal !== null

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {blocked ? 'Cannot delete this user' : `Delete ${label}?`}
          </DialogTitle>
          <DialogDescription>
            {blocked
              ? 'Nothing was deleted. The account still exists.'
              : 'This deletes the account on the whole instance, not only in this organization. The account is removed and shown as Deleted user. It cannot be undone.'}
          </DialogDescription>
        </DialogHeader>

        {blocked ? (
          <Alert>
            <AlertTriangle className="size-4" />
            <AlertTitle>The delete was refused</AlertTitle>
            <AlertDescription>{refusal}</AlertDescription>
          </Alert>
        ) : (
          <div className="space-y-3 text-sm">
            <div>
              <p className="font-medium">This will remove:</p>
              <ul className="text-muted-foreground mt-1 list-inside list-disc space-y-1">
                <li>
                  the account <span className="font-mono">{user.email}</span>{' '}
                  and its sessions, API keys and tokens
                </li>
                <li>
                  their team memberships (the shared teams they own pass to an
                  owner of their organization)
                </li>
                <li>the share links to their prompts</li>
              </ul>
            </div>
            {/* The server keeps them for deletedAccountWorkspaceRetentionDays
                (backend/internal/repositories/postgres/account_purge.go, #1985);
                keep the 30 days here in step with that constant. */}
            <div>
              <p className="font-medium">Kept for 30 days:</p>
              <ul className="text-muted-foreground mt-1 list-inside list-disc space-y-1">
                <li>
                  their private workspaces and everything in them (prompts,
                  memories, artifacts and blueprints). Until then, the owners
                  and admins of each organization can transfer them from the
                  Removed tab of Members. After 30 days they are deleted.
                </li>
              </ul>
            </div>
            <div>
              <p className="font-medium">This stays:</p>
              <ul className="text-muted-foreground mt-1 list-inside list-disc space-y-1">
                <li>
                  everything they created in shared teams, without their name
                </li>
                <li>
                  their agents in shared teams, without the stored credentials
                </li>
              </ul>
            </div>
            {canSuspendInstead && (
              <Alert>
                <AlertTitle>Consider suspending instead</AlertTitle>
                <AlertDescription>
                  Suspending blocks every way this account can sign in —
                  sessions, API keys and tokens stop working immediately — and
                  can be undone at any time.
                </AlertDescription>
              </Alert>
            )}
          </div>
        )}

        <DialogFooter>
          <Button
            variant="outline"
            onClick={() => {
              onOpenChange(false)
            }}
            disabled={deleting}
          >
            {/* "Done" rather than "Close": DialogContent already renders an X
                with the accessible name "Close", and two controls sharing a name
                is a needless ambiguity for screen-reader users. */}
            {blocked ? 'Done' : 'Cancel'}
          </Button>
          {!blocked && canSuspendInstead && (
            <Button
              variant="secondary"
              onClick={onSuspendInstead}
              disabled={deleting}
            >
              Suspend instead
            </Button>
          )}
          {!blocked && (
            <Button
              variant="destructive"
              onClick={onConfirm}
              disabled={deleting}
            >
              {deleting ? 'Deleting…' : 'Delete permanently'}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
