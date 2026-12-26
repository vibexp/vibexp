import { useEffect, useState } from 'react'
import { toast } from 'sonner'

import { CopyButton } from '@/components/CopyButton'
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
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { formatDate } from '@/lib/time'
import {
  type AdminOrganizationCreated,
  adminOrganizationService,
} from '@/services/adminOrganizationService'
import { getErrorMessage } from '@/utils/errorHandling'
import { invitationAcceptUrl } from '@/utils/invitationDisplay'

const SLUG_PATTERN = /^[a-z0-9]+(-[a-z0-9]+)*$/

function slugifyName(value: string): string {
  return value
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 50)
    .replace(/-+$/, '')
}

export interface CreateOrganizationDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated: (created: AdminOrganizationCreated) => void
}

export function CreateOrganizationDialog({
  open,
  onOpenChange,
  onCreated,
}: Readonly<CreateOrganizationDialogProps>) {
  const [name, setName] = useState('')
  const [slug, setSlug] = useState('')
  const [slugTouched, setSlugTouched] = useState(false)
  const [ownerEmail, setOwnerEmail] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [created, setCreated] = useState<AdminOrganizationCreated | null>(null)

  useEffect(() => {
    if (!open) {
      setName('')
      setSlug('')
      setSlugTouched(false)
      setOwnerEmail('')
      setSubmitting(false)
      setError(null)
      setCreated(null)
    }
  }, [open])

  const handleNameChange = (value: string) => {
    setName(value)
    if (!slugTouched) {
      setSlug(slugifyName(value))
    }
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    const trimmedName = name.trim()
    const trimmedSlug = slug.trim()
    const trimmedEmail = ownerEmail.trim()

    if (!trimmedName) {
      setError('Organization name is required.')
      return
    }
    if (!SLUG_PATTERN.test(trimmedSlug)) {
      setError(
        'Slug must contain lowercase letters, digits and single hyphens between them.'
      )
      return
    }
    if (!trimmedEmail) {
      setError('Owner email is required.')
      return
    }

    setSubmitting(true)
    setError(null)
    try {
      const result = await adminOrganizationService.createOrganization({
        name: trimmedName,
        slug: trimmedSlug,
        owner_email: trimmedEmail,
      })
      setCreated(result)
      onCreated(result)
      toast.success(`Organization "${result.organization.name}" created`)
    } catch (err: unknown) {
      setError(getErrorMessage(err, 'Failed to create organization'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        {created ? (
          <>
            <DialogHeader>
              <DialogTitle>Organization created</DialogTitle>
              <DialogDescription>
                An owner invitation was created for{' '}
                <span className="font-medium text-foreground">
                  {created.owner_invitation.invitee_email}
                </span>{' '}
                (expires {formatDate(created.owner_invitation.expires_at)}).
              </DialogDescription>
            </DialogHeader>
            <div className="space-y-3 py-2">
              <Alert>
                <AlertTitle>Share this invitation link if needed</AlertTitle>
                <AlertDescription>
                  This link is shown only once. If email delivery is not
                  configured or the message does not arrive, send this link
                  directly to the invited owner. Only an account with that email
                  address can accept it.
                </AlertDescription>
              </Alert>
              <div className="flex items-center gap-2">
                <Input
                  readOnly
                  value={invitationAcceptUrl(created.owner_invitation.token)}
                  aria-label="Owner invitation link"
                  data-testid="created-org-invitation-link"
                  className="font-mono text-xs"
                />
                <CopyButton
                  value={invitationAcceptUrl(created.owner_invitation.token)}
                  size="sm"
                  variant="outline"
                  label="Copy link"
                  testId="created-org-copy-link"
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
              <DialogTitle>Create organization</DialogTitle>
              <DialogDescription>
                Create a new organization and invite its first owner by email.
                You will not become a member of the organization.
              </DialogDescription>
            </DialogHeader>
            <div className="space-y-4 py-4">
              {error && (
                <Alert variant="destructive">
                  <AlertDescription>{error}</AlertDescription>
                </Alert>
              )}
              <div className="space-y-2">
                <Label htmlFor="create-org-name">Name</Label>
                <Input
                  id="create-org-name"
                  value={name}
                  onChange={e => {
                    handleNameChange(e.target.value)
                  }}
                  placeholder="Acme Corporation"
                  maxLength={100}
                  required
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="create-org-slug">Slug</Label>
                <Input
                  id="create-org-slug"
                  value={slug}
                  onChange={e => {
                    setSlugTouched(true)
                    setSlug(e.target.value)
                  }}
                  placeholder="acme"
                  maxLength={50}
                  required
                  className="font-mono"
                />
                <p className="text-muted-foreground text-xs">
                  Lowercase letters, digits and single hyphens. Cannot be
                  changed after creation.
                </p>
              </div>
              <div className="space-y-2">
                <Label htmlFor="create-org-owner-email">Owner email</Label>
                <Input
                  id="create-org-owner-email"
                  type="email"
                  value={ownerEmail}
                  onChange={e => {
                    setOwnerEmail(e.target.value)
                  }}
                  placeholder="owner@example.com"
                  maxLength={255}
                  required
                />
                <p className="text-muted-foreground text-xs">
                  Receives a 7-day owner invitation. They do not need an account
                  yet.
                </p>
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
                {submitting ? 'Creating…' : 'Create organization'}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}
