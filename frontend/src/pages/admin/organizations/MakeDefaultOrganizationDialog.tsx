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
import {
  type AdminOrganization,
  adminOrganizationService,
} from '@/services/adminOrganizationService'
import { getErrorMessage } from '@/utils/errorHandling'

export interface MakeDefaultOrganizationDialogProps {
  organization: AdminOrganization | null
  onOpenChange: (open: boolean) => void
  onChanged: (organization: AdminOrganization) => void
}

/**
 * Confirms making an organization the instance's default (#2034). A refusal
 * (409: suspended, deletion scheduled, no active owner) stays in the dialog as
 * the server's own message, and nothing else changes.
 */
export function MakeDefaultOrganizationDialog({
  organization,
  onOpenChange,
  onChanged,
}: Readonly<MakeDefaultOrganizationDialogProps>) {
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (organization) {
      setError(null)
      setSubmitting(false)
    }
  }, [organization])

  const handleConfirm = async () => {
    if (!organization) return
    setSubmitting(true)
    setError(null)
    try {
      const updated = await adminOrganizationService.makeDefault(
        organization.id
      )
      onChanged(updated)
      onOpenChange(false)
      toast.success(`"${updated.name}" is now the default organization`)
    } catch (err: unknown) {
      setError(
        getErrorMessage(err, 'Failed to change the default organization')
      )
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={organization !== null} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            Make &quot;{organization?.name}&quot; the default organization?
          </DialogTitle>
          <DialogDescription>
            Only the default flag moves: members, teams and settings stay where
            they are. From then on this organization cannot be suspended or
            deleted, and the current default can.
          </DialogDescription>
        </DialogHeader>
        {error && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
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
          <Button
            type="button"
            disabled={submitting}
            onClick={() => void handleConfirm()}
          >
            {submitting ? 'Working…' : 'Make default'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
