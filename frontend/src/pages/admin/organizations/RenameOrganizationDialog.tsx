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
} from '@/services/adminOrganizationService'
import { getErrorMessage } from '@/utils/errorHandling'

export interface RenameOrganizationDialogProps {
  organization: AdminOrganization | null
  onOpenChange: (open: boolean) => void
  onRenamed: (organization: AdminOrganization) => void
}

export function RenameOrganizationDialog({
  organization,
  onOpenChange,
  onRenamed,
}: Readonly<RenameOrganizationDialogProps>) {
  const [name, setName] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (organization) {
      setName(organization.name)
      setError(null)
      setSubmitting(false)
    }
  }, [organization])

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!organization) return
    const trimmed = name.trim()
    if (!trimmed) {
      setError('Organization name is required.')
      return
    }
    setSubmitting(true)
    setError(null)
    try {
      const updated = await adminOrganizationService.updateOrganization(
        organization.id,
        { name: trimmed }
      )
      onRenamed(updated)
      onOpenChange(false)
      toast.success('Organization renamed')
    } catch (err: unknown) {
      setError(getErrorMessage(err, 'Failed to rename organization'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={organization !== null} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={e => void handleSubmit(e)}>
          <DialogHeader>
            <DialogTitle>Rename organization</DialogTitle>
            <DialogDescription>
              Change the display name of{' '}
              <span className="font-mono">{organization?.slug}</span>. The slug
              cannot be changed.
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4 py-4">
            {error && (
              <Alert variant="destructive">
                <AlertDescription>{error}</AlertDescription>
              </Alert>
            )}
            <div className="space-y-2">
              <Label htmlFor="rename-org-name">Name</Label>
              <Input
                id="rename-org-name"
                value={name}
                onChange={e => {
                  setName(e.target.value)
                }}
                maxLength={100}
                required
              />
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
