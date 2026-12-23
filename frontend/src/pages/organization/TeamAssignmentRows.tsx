import { Plus, X } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import type { OrganizationInvitationRole } from '@/services/organizationInvitationService'

import type { TeamAssignmentRow } from './organizationInviteForm'
import { INVITATION_ROLE_LABELS } from './organizationInviteForm'
import type { OrganizationTeam } from './organizationMembersService'

interface TeamAssignmentRowsProps {
  rows: TeamAssignmentRow[]
  teams: OrganizationTeam[]
  disabled?: boolean
  onAdd: () => void
  onChange: (row: TeamAssignmentRow) => void
  onRemove: (key: number) => void
}

/**
 * The optional team assignments of an organization invitation: a team and a
 * team role per row. A team picked in one row is not offered in another, so
 * each team is assigned at most once.
 */
export function TeamAssignmentRows({
  rows,
  teams,
  disabled,
  onAdd,
  onChange,
  onRemove,
}: Readonly<TeamAssignmentRowsProps>) {
  const picked = new Set(rows.map(row => row.teamId))
  const canAdd = rows.length < teams.length

  return (
    <fieldset className="space-y-2" data-testid="invite-team-assignments">
      <legend className="text-sm font-medium">Teams (optional)</legend>
      {rows.length === 0 && (
        <p className="text-muted-foreground text-xs">
          Without a team, people start in their private workspace.
        </p>
      )}
      {rows.map((row, index) => {
        const position = String(index + 1)
        const options = teams.filter(
          team => team.id === row.teamId || !picked.has(team.id)
        )
        return (
          <div
            key={row.key}
            className="flex items-end gap-2"
            data-testid="invite-team-row"
          >
            <div className="min-w-0 flex-1 space-y-1">
              <Label htmlFor={`invite-team-${position}`} className="sr-only">
                Team {position}
              </Label>
              <Select
                value={row.teamId}
                disabled={disabled}
                onValueChange={teamId => {
                  onChange({ ...row, teamId })
                }}
              >
                <SelectTrigger
                  id={`invite-team-${position}`}
                  aria-label={`Team ${position}`}
                >
                  <SelectValue placeholder="Pick a team" />
                </SelectTrigger>
                <SelectContent>
                  {options.map(team => (
                    <SelectItem key={team.id} value={team.id}>
                      {team.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="w-28 space-y-1">
              <Label
                htmlFor={`invite-team-role-${position}`}
                className="sr-only"
              >
                Role in team {position}
              </Label>
              <Select
                value={row.role}
                disabled={disabled}
                onValueChange={role => {
                  onChange({ ...row, role: role as OrganizationInvitationRole })
                }}
              >
                <SelectTrigger
                  id={`invite-team-role-${position}`}
                  aria-label={`Role in team ${position}`}
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="member">
                    {INVITATION_ROLE_LABELS.member}
                  </SelectItem>
                  <SelectItem value="admin">
                    {INVITATION_ROLE_LABELS.admin}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={`Remove team ${position}`}
              disabled={disabled}
              onClick={() => {
                onRemove(row.key)
              }}
            >
              <X className="size-4" />
            </Button>
          </div>
        )
      })}
      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={disabled === true || !canAdd}
        onClick={onAdd}
        data-testid="invite-add-team"
      >
        <Plus className="size-4" />
        Add a team
      </Button>
    </fieldset>
  )
}
