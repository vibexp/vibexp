import { useEffect, useState } from 'react'
import { toast } from 'sonner'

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
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  type AdminOrganization,
  adminOrganizationService,
  type AdminOrganizationUpdateRequest,
} from '@/services/adminOrganizationService'
import { ApiError } from '@/types/errors'
import { getErrorMessage } from '@/utils/errorHandling'

import { organizationSlugError } from './organizationSlug'

const SLUG_ERROR_ID = 'edit-org-slug-error'

export interface EditOrganizationDialogProps {
  organization: AdminOrganization | null
  onOpenChange: (open: boolean) => void
  onUpdated: (organization: AdminOrganization) => void
}

/**
 * Changes an organization's name, its slug or both (#2034). Only the fields
 * that changed are sent, and a slug another organization has (409) is shown on
 * the slug field itself.
 */
export function EditOrganizationDialog({
  organization,
  onOpenChange,
  onUpdated,
}: Readonly<EditOrganizationDialogProps>) {
  const [name, setName] = useState('')
  const [slug, setSlug] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [slugError, setSlugError] = useState<string | null>(null)

  useEffect(() => {
    if (organization) {
      setName(organization.name)
      setSlug(organization.slug)
      setError(null)
      setSlugError(null)
      setSubmitting(false)
    }
  }, [organization])

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!organization) return
    const trimmedName = name.trim()
    const trimmedSlug = slug.trim()
    setError(null)
    setSlugError(null)

    if (!trimmedName) {
      setError('Organization name is required.')
      return
    }
    const invalidSlug = organizationSlugError(trimmedSlug)
    if (invalidSlug) {
      setSlugError(invalidSlug)
      return
    }

    const body: AdminOrganizationUpdateRequest = {}
    if (trimmedName !== organization.name) body.name = trimmedName
    if (trimmedSlug !== organization.slug) body.slug = trimmedSlug
    if (body.name === undefined && body.slug === undefined) {
      onOpenChange(false)
      return
    }

    setSubmitting(true)
    try {
      const updated = await adminOrganizationService.updateOrganization(
        organization.id,
        body
      )
      onUpdated(updated)
      onOpenChange(false)
      toast.success('Organization updated')
    } catch (err: unknown) {
      const message = getErrorMessage(err, 'Failed to update organization')
      if (err instanceof ApiError && err.status === 409) {
        setSlugError(message)
      } else {
        setError(message)
      }
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={organization !== null} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={e => void handleSubmit(e)}>
          <DialogHeader>
            <DialogTitle>Edit organization</DialogTitle>
            <DialogDescription>
              Change the name or slug of{' '}
              <span className="font-mono">{organization?.slug}</span>.
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4 py-4">
            {error && (
              <Alert variant="destructive">
                <AlertDescription>{error}</AlertDescription>
              </Alert>
            )}
            <div className="space-y-2">
              <Label htmlFor="edit-org-name">Name</Label>
              <Input
                id="edit-org-name"
                value={name}
                onChange={e => {
                  setName(e.target.value)
                }}
                maxLength={100}
                required
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="edit-org-slug">Slug</Label>
              <Input
                id="edit-org-slug"
                value={slug}
                onChange={e => {
                  setSlug(e.target.value)
                  setSlugError(null)
                }}
                maxLength={50}
                required
                className="font-mono"
                aria-invalid={slugError !== null}
                aria-describedby={slugError ? SLUG_ERROR_ID : undefined}
              />
              {slugError ? (
                <p id={SLUG_ERROR_ID} className="text-destructive text-xs">
                  {slugError}
                </p>
              ) : (
                <p className="text-muted-foreground text-xs">
                  Lowercase letters, digits and single hyphens, unique across
                  the instance.
                </p>
              )}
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
              {submitting ? 'Saving…' : 'Save'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
