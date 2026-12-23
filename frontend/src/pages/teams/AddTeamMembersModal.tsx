import { AlertCircle, Loader2, Search, UserPlus, X } from 'lucide-react'
import { useEffect, useState } from 'react'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Avatar, AvatarFallback, AvatarImage } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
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
import { cn } from '@/lib/utils'
import type { OrganizationMember } from '@/pages/organization/organizationMembersService'
import { organizationTeamsService } from '@/pages/organization/organizationTeamsService'
import type { AddTeamMemberRole, Team } from '@/services/teamService'
import { teamService } from '@/services/teamService'

const SEARCH_DEBOUNCE_MS = 300
/** The spec's `maxItems` on `AddTeamMembersRequest.user_ids`. */
export const MAX_MEMBERS_PER_REQUEST = 50

const ROLE_OPTIONS: { value: AddTeamMemberRole; label: string }[] = [
  { value: 'member', label: 'Member' },
  { value: 'admin', label: 'Admin' },
]

interface AddTeamMembersModalProps {
  isOpen: boolean
  team: Team
  /** User ids already in the team: shown, but not selectable. */
  existingMemberIds: ReadonlySet<string>
  onClose: () => void
  /** The members were added; `count` is how many the server added. */
  onAdded: (count: number) => void
}

/**
 * Adds people who are already in the team's organization straight into the
 * team (#1816), replacing the deprecated invite-by-email dialog (#1742).
 *
 * The directory is searched on the server, 20 at a time, so a large
 * organization is never loaded whole. The selection is kept across searches
 * and across a failed submit, so a refusal can be corrected rather than
 * re-entered.
 */
export function AddTeamMembersModal({
  isOpen,
  team,
  existingMemberIds,
  onClose,
  onAdded,
}: Readonly<AddTeamMembersModalProps>) {
  const [query, setQuery] = useState('')
  const [results, setResults] = useState<OrganizationMember[]>([])
  const [loading, setLoading] = useState(false)
  const [searchFailed, setSearchFailed] = useState(false)
  const [selected, setSelected] = useState<OrganizationMember[]>([])
  const [role, setRole] = useState<AddTeamMemberRole>('member')
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const organizationId = team.organization_id

  useEffect(() => {
    if (!isOpen) return
    let cancelled = false
    setLoading(true)
    const timer = setTimeout(() => {
      organizationTeamsService
        .searchMembers(organizationId, query.trim())
        .then(members => {
          if (cancelled) return
          setResults(members)
          setSearchFailed(false)
        })
        .catch((err: unknown) => {
          if (cancelled) return
          console.error('Failed to search the organization members:', err)
          setResults([])
          setSearchFailed(true)
        })
        .finally(() => {
          if (!cancelled) setLoading(false)
        })
    }, SEARCH_DEBOUNCE_MS)
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [isOpen, query, organizationId])

  const selectedIds = new Set(selected.map(m => m.user_id))
  const atLimit = selected.length >= MAX_MEMBERS_PER_REQUEST

  const toggle = (member: OrganizationMember) => {
    setSelected(current =>
      current.some(m => m.user_id === member.user_id)
        ? current.filter(m => m.user_id !== member.user_id)
        : [...current, member]
    )
  }

  const reset = () => {
    setQuery('')
    setResults([])
    setSelected([])
    setRole('member')
    setError(null)
    setSearchFailed(false)
  }

  const handleClose = () => {
    reset()
    onClose()
  }

  const handleSubmit = async (e: React.SubmitEvent) => {
    e.preventDefault()
    if (selected.length === 0 || isSubmitting) return
    setError(null)
    setIsSubmitting(true)
    try {
      const added = await teamService.addMembers(
        team.id,
        selected.map(m => m.user_id),
        role
      )
      reset()
      onAdded(added.length)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to add members')
    } finally {
      setIsSubmitting(false)
    }
  }

  const count = selected.length

  return (
    <Dialog
      open={isOpen}
      onOpenChange={open => {
        if (!open && !isSubmitting) handleClose()
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Add members</DialogTitle>
          <DialogDescription>
            Add people from your organization to{' '}
            <span className="text-foreground font-semibold">{team.name}</span>.
          </DialogDescription>
        </DialogHeader>

        <form
          onSubmit={e => {
            void handleSubmit(e)
          }}
          className="space-y-4"
        >
          <div className="relative">
            <Search className="text-muted-foreground absolute left-2.5 top-1/2 size-4 -translate-y-1/2" />
            <Input
              value={query}
              onChange={event => {
                setQuery(event.target.value)
              }}
              placeholder="Search by name or email…"
              aria-label="Search organization members"
              className="pl-8"
              disabled={isSubmitting}
              data-testid="add-members-search"
            />
          </div>

          {count > 0 && (
            <ul aria-label="Selected people" className="flex flex-wrap gap-1.5">
              {selected.map(member => (
                <li key={member.user_id}>
                  <Badge variant="secondary" className="gap-1 pr-1">
                    {member.name}
                    <button
                      type="button"
                      aria-label={`Remove ${member.name}`}
                      className="hover:bg-muted rounded-sm p-0.5"
                      disabled={isSubmitting}
                      onClick={() => {
                        toggle(member)
                      }}
                    >
                      <X className="size-3" />
                    </button>
                  </Badge>
                </li>
              ))}
            </ul>
          )}

          <div
            className="max-h-64 overflow-y-auto rounded-md border"
            data-testid="add-members-results"
          >
            {loading && (
              <div className="text-muted-foreground flex items-center justify-center gap-2 py-6 text-sm">
                <Loader2 className="size-4 animate-spin" />
                Searching…
              </div>
            )}
            {!loading && searchFailed && (
              <div className="text-destructive px-3 py-6 text-center text-sm">
                Failed to load the members
              </div>
            )}
            {!loading && !searchFailed && results.length === 0 && (
              <div className="text-muted-foreground px-3 py-6 text-center text-sm">
                No members found.
              </div>
            )}
            {!loading && !searchFailed && results.length > 0 && (
              <ul className="divide-y">
                {results.map(member => {
                  const inTeam = existingMemberIds.has(member.user_id)
                  const isSelected = selectedIds.has(member.user_id)
                  const disabled =
                    inTeam || isSubmitting || (atLimit && !isSelected)
                  const checkboxId = `add-member-${member.user_id}`
                  return (
                    <li
                      key={member.user_id}
                      className={cn(
                        'flex items-center gap-3 px-3 py-2',
                        disabled && 'opacity-60'
                      )}
                    >
                      <Checkbox
                        id={checkboxId}
                        checked={isSelected}
                        disabled={disabled}
                        onCheckedChange={() => {
                          toggle(member)
                        }}
                        aria-label={`Select ${member.name}`}
                      />
                      <Label
                        htmlFor={checkboxId}
                        className="flex min-w-0 flex-1 cursor-pointer items-center gap-3 font-normal"
                      >
                        <MemberAvatar member={member} />
                        <span className="flex min-w-0 flex-col">
                          <span className="truncate">{member.name}</span>
                          <span className="text-muted-foreground truncate text-xs">
                            {member.email}
                          </span>
                        </span>
                      </Label>
                      {inTeam && (
                        <span className="text-muted-foreground shrink-0 text-xs">
                          Already in team
                        </span>
                      )}
                    </li>
                  )
                })}
              </ul>
            )}
          </div>

          {atLimit && (
            <p className="text-muted-foreground text-xs">
              You can add at most {MAX_MEMBERS_PER_REQUEST} people at a time.
            </p>
          )}

          <fieldset className="space-y-1.5">
            <legend className="text-sm font-medium">Role</legend>
            <div className="flex gap-4">
              {ROLE_OPTIONS.map(option => (
                <label
                  key={option.value}
                  className="flex items-center gap-2 text-sm"
                >
                  <input
                    type="radio"
                    name="add-members-role"
                    value={option.value}
                    checked={role === option.value}
                    disabled={isSubmitting}
                    onChange={() => {
                      setRole(option.value)
                    }}
                    className="accent-primary size-4"
                  />
                  {option.label}
                </label>
              ))}
            </div>
          </fieldset>

          {error && (
            <Alert variant="destructive">
              <AlertCircle className="size-4" />
              <AlertDescription>{error}</AlertDescription>
            </Alert>
          )}

          <DialogFooter className="gap-2 sm:gap-2">
            <Button
              type="button"
              variant="outline"
              onClick={handleClose}
              disabled={isSubmitting}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              disabled={count === 0 || isSubmitting}
              data-testid="add-members-submit"
            >
              <UserPlus className="mr-2 size-4" />
              {isSubmitting ? 'Adding…' : `Add ${String(count)}`}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function MemberAvatar({ member }: Readonly<{ member: OrganizationMember }>) {
  return (
    <Avatar className="size-7">
      {member.avatar_url && <AvatarImage src={member.avatar_url} alt="" />}
      <AvatarFallback className="text-xs">
        {(member.name || member.email).charAt(0).toUpperCase()}
      </AvatarFallback>
    </Avatar>
  )
}
