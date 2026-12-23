import { useState } from 'react'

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
import { Textarea } from '@/components/ui/textarea'
import { useTeam } from '@/contexts/TeamContext'
import { useAuth } from '@/contexts/useAuth'
import { toast } from '@/lib/toast'
import { getErrorMessage } from '@/utils/errorHandling'

import type { TeamFormErrors } from './createTeamForm'
import { DESCRIPTION_MAX, NAME_MAX, validateTeamForm } from './createTeamForm'
import type { OrganizationMember } from './organizationMembersService'
import type { Team } from './organizationTeamsService'
import { organizationTeamsService } from './organizationTeamsService'
import { TeamOwnerPicker } from './TeamOwnerPicker'

interface CreateOrganizationTeamDialogProps {
  open: boolean
  organizationId: string
  onClose: () => void
  onCreated: (team: Team) => void
}

/**
 * The one create-team form of the app (#1751), opened from `/teams` and from
 * the organization's Teams page. Shown only with `org.team.create`; the owner
 * defaults to the caller and may be any active member of the organization.
 */
export function CreateOrganizationTeamDialog({
  open,
  organizationId,
  onClose,
  onCreated,
}: Readonly<CreateOrganizationTeamDialogProps>) {
  const { user } = useAuth()
  const { refreshTeams } = useTeam()
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [owner, setOwner] = useState<OrganizationMember | null>(null)
  const [errors, setErrors] = useState<TeamFormErrors>({})
  const [submitting, setSubmitting] = useState(false)

  const reset = () => {
    setName('')
    setDescription('')
    setOwner(null)
    setErrors({})
  }

  const close = () => {
    reset()
    onClose()
  }

  const submit = async () => {
    const found = validateTeamForm(name, description)
    setErrors(found)
    if (Object.keys(found).length > 0) return

    setSubmitting(true)
    try {
      const team = await organizationTeamsService.create({
        organizationId,
        name: name.trim(),
        description: description.trim(),
        ownerId: owner?.user_id,
      })
      toast.success(
        owner
          ? `Team created with ${owner.name} as owner`
          : 'Team created successfully'
      )
      // The caller is in the team only when they own it, and only then does
      // it belong in their team switcher.
      if (!owner) await refreshTeams()
      onCreated(team)
      close()
    } catch (error) {
      toast.error(getErrorMessage(error, 'Failed to create team'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={next => {
        if (!next && !submitting) close()
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Create New Team</DialogTitle>
          <DialogDescription>
            The owner manages the team and its members.
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="team-name">
              Team Name <span className="text-destructive">*</span>
            </Label>
            <Input
              id="team-name"
              data-testid="team-name-input"
              value={name}
              onChange={e => {
                setName(e.target.value)
              }}
              placeholder="Enter team name"
              maxLength={NAME_MAX}
              disabled={submitting}
              aria-invalid={!!errors.name}
            />
            {errors.name && (
              <p className="text-destructive text-sm">{errors.name}</p>
            )}
            <p className="text-muted-foreground text-xs">
              {name.length}/{NAME_MAX} characters
            </p>
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="team-description">Description (Optional)</Label>
            <Textarea
              id="team-description"
              value={description}
              onChange={e => {
                setDescription(e.target.value)
              }}
              placeholder="Enter team description"
              rows={4}
              maxLength={DESCRIPTION_MAX}
              disabled={submitting}
              aria-invalid={!!errors.description}
            />
            {errors.description && (
              <p className="text-destructive text-sm">{errors.description}</p>
            )}
            <p className="text-muted-foreground text-xs">
              {description.length}/{DESCRIPTION_MAX} characters
            </p>
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="team-owner">Owner</Label>
            <TeamOwnerPicker
              id="team-owner"
              organizationId={organizationId}
              currentUserId={user?.id}
              value={owner}
              onChange={setOwner}
              disabled={submitting}
            />
          </div>
        </div>

        <DialogFooter className="gap-2 sm:gap-2">
          <Button variant="outline" onClick={close} disabled={submitting}>
            Cancel
          </Button>
          <Button
            data-testid="submit-create-team-button"
            onClick={() => {
              void submit()
            }}
            disabled={submitting}
          >
            {submitting ? 'Creating…' : 'Create Team'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
