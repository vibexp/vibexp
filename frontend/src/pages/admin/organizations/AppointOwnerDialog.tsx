import { useEffect, useState } from 'react'
import { toast } from 'sonner'

import { CopyButton } from '@/components/CopyButton'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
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
import { formatDate } from '@/lib/time'
import {
  type AdminOrganization,
  type AdminOrganizationOwnerInvitation,
  adminOrganizationService,
} from '@/services/adminOrganizationService'
import { getErrorMessage } from '@/utils/errorHandling'
import { invitationAcceptUrl } from '@/utils/invitationDisplay'

export interface AppointOwnerDialogProps {
  organization: AdminOrganization | null
  onOpenChange: (open: boolean) => void
  onAppointed: (organization: AdminOrganization) => void
}

export function AppointOwnerDialog({
  organization,
  onOpenChange,
  onAppointed,
}: Readonly<AppointOwnerDialogProps>) {
  const [email, setEmail] = useState('')
  const [demoteCurrentOwners, setDemoteCurrentOwners] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [invitation, setInvitation] =
    useState<AdminOrganizationOwnerInvitation | null>(null)

  useEffect(() => {
    if (!organization) {
      setEmail('')
      setDemoteCurrentOwners(false)
      setSubmitting(false)
      setError(null)
      setInvitation(null)
    }
  }, [organization])

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!organization) return
    const trimmedEmail = email.trim()
    if (!trimmedEmail) {
      setError('Email address is required.')
      return
    }
    setSubmitting(true)
    setError(null)
    try {
      const result = await adminOrganizationService.appointOwner(
        organization.id,
        {
          email: trimmedEmail,
          demote_current_owners: demoteCurrentOwners,
        }
      )
      onAppointed(result.organization)
      if (result.owner_invitation) {
        setInvitation(result.owner_invitation)
        toast.success(`Owner invitation sent to ${trimmedEmail}`)
      } else {
        onOpenChange(false)
        toast.success(`${trimmedEmail} is now an owner`)
      }
    } catch (err: unknown) {
      setError(getErrorMessage(err, 'Failed to appoint owner'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={organization !== null} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        {invitation ? (
          <>
            <DialogHeader>
              <DialogTitle>Owner invitation created</DialogTitle>
              <DialogDescription>
                An owner invitation was created for{' '}
                <span className="font-medium text-foreground">
                  {invitation.invitee_email}
                </span>{' '}
                (expires {formatDate(invitation.expires_at)}).
              </DialogDescription>
            </DialogHeader>
            <div className="space-y-3 py-2">
              <Alert>
                <AlertTitle>Share this invitation link if needed</AlertTitle>
                <AlertDescription>
                  This link is shown only once. Pass it directly to the invited
                  owner if email does not arrive.
                </AlertDescription>
              </Alert>
              <div className="flex items-center gap-2">
                <Input
                  readOnly
                  value={invitationAcceptUrl(invitation.token)}
                  aria-label="Owner invitation link"
                  data-testid="appointed-owner-invitation-link"
                  className="font-mono text-xs"
                />
                <CopyButton
                  value={invitationAcceptUrl(invitation.token)}
                  size="sm"
                  variant="outline"
                  label="Copy link"
                  testId="appointed-owner-copy-link"
                />
              </div>
            </div>
            <DialogFooter>
              <Button
                type="button"
                onClick={() => {
                  onOpenChange(false)
                }}
              >
                Done
              </Button>
            </DialogFooter>
          </>
        ) : (
          <form onSubmit={e => void handleSubmit(e)}>
            <DialogHeader>
              <DialogTitle>Appoint an owner</DialogTitle>
              <DialogDescription>
                Appoint an owner for{' '}
                <span className="font-medium text-foreground">
                  {organization?.name}
                </span>
                . An active member becomes an owner immediately; anyone else
                receives a 7-day owner invitation.
              </DialogDescription>
            </DialogHeader>
            <div className="space-y-4 py-4">
              {error && (
                <Alert variant="destructive">
                  <AlertDescription>{error}</AlertDescription>
                </Alert>
              )}
              <div className="space-y-2">
                <Label htmlFor="appoint-owner-email">Email address</Label>
                <Input
                  id="appoint-owner-email"
                  type="email"
                  value={email}
                  onChange={e => {
                    setEmail(e.target.value)
                  }}
                  placeholder="owner@example.com"
                  maxLength={255}
                  required
                />
              </div>
              <div className="flex items-start gap-2.5">
                <Checkbox
                  id="demote-current-owners"
                  checked={demoteCurrentOwners}
                  onCheckedChange={checked => {
                    setDemoteCurrentOwners(checked === true)
                  }}
                />
                <div className="space-y-1 leading-none">
                  <Label htmlFor="demote-current-owners">
                    Demote current owners to admins
                  </Label>
                  <p className="text-muted-foreground text-xs">
                    Only allowed when this email already belongs to an active
                    member of the organization, so it never loses its last
                    owner.
                  </p>
                </div>
              </div>
            </div>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={submitting}
                onClick={() => {
                  onOpenChange(false)
                }}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={submitting}>
                {submitting ? 'Appointing…' : 'Appoint owner'}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}
