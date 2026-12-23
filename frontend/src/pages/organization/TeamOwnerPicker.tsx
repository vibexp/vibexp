import { Check, ChevronsUpDown, Loader2 } from 'lucide-react'
import { useEffect, useState } from 'react'

import { Button } from '@/components/ui/button'
import {
  Command,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { cn } from '@/lib/utils'

import type { OrganizationMember } from './organizationMembersService'
import { organizationTeamsService } from './organizationTeamsService'

const SEARCH_DEBOUNCE_MS = 300
/** The item value for the caller; never a real id (those are uuids). */
const CALLER_VALUE = '__caller__'

interface TeamOwnerPickerProps {
  id: string
  organizationId: string
  currentUserId: string | undefined
  /** The chosen member, or `null` for the caller. */
  value: OrganizationMember | null
  onChange: (member: OrganizationMember | null) => void
  disabled?: boolean
}

/**
 * Picks a new team's owner from the organization's active members, searched
 * on the server. "You" comes first and is the default, which is also what the
 * server does when no owner is sent.
 *
 * A `Popover` + `Command` rather than a Radix `Select`: the directory can be
 * large, so it is searched rather than listed whole, and a `Select` inside a
 * `Dialog` exhausts jsdom's heap in the unit tests.
 */
export function TeamOwnerPicker({
  id,
  organizationId,
  currentUserId,
  value,
  onChange,
  disabled,
}: Readonly<TeamOwnerPickerProps>) {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [members, setMembers] = useState<OrganizationMember[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState(false)

  useEffect(() => {
    if (!open) return
    let cancelled = false
    setLoading(true)
    const timer = setTimeout(() => {
      organizationTeamsService
        .searchMembers(organizationId, query.trim())
        .then(result => {
          if (cancelled) return
          setMembers(result.filter(m => m.user_id !== currentUserId))
          setError(false)
        })
        .catch((err: unknown) => {
          if (cancelled) return
          console.error('Failed to search the organization members:', err)
          setMembers([])
          setError(true)
        })
        .finally(() => {
          if (!cancelled) setLoading(false)
        })
    }, SEARCH_DEBOUNCE_MS)
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [open, query, organizationId, currentUserId])

  const select = (member: OrganizationMember | null) => {
    onChange(member)
    setOpen(false)
  }

  return (
    <Popover
      open={open}
      onOpenChange={next => {
        setOpen(next)
        if (!next) setQuery('')
      }}
    >
      <PopoverTrigger asChild>
        <Button
          id={id}
          type="button"
          variant="outline"
          role="combobox"
          aria-expanded={open}
          disabled={disabled}
          data-testid="team-owner-picker"
          className="w-full justify-between font-normal"
        >
          <span className="truncate">
            {value ? `${value.name} (${value.email})` : 'You'}
          </span>
          <ChevronsUpDown className="ml-2 size-4 shrink-0 opacity-50" />
        </Button>
      </PopoverTrigger>
      <PopoverContent
        className="w-[var(--radix-popover-trigger-width)] p-0"
        align="start"
      >
        {/* shouldFilter={false}: the server already searched. */}
        <Command shouldFilter={false}>
          <CommandInput
            placeholder="Search name or email…"
            className="h-9"
            value={query}
            onValueChange={setQuery}
          />
          <CommandList className="max-h-64">
            <CommandItem
              value={CALLER_VALUE}
              onSelect={() => {
                select(null)
              }}
            >
              <Check className={cn('mr-2 size-4', value ? 'opacity-0' : '')} />
              You
            </CommandItem>
            {loading && (
              <div className="text-muted-foreground flex items-center justify-center gap-2 py-4 text-sm">
                <Loader2 className="size-4 animate-spin" />
                Searching…
              </div>
            )}
            {!loading && error && (
              <div className="text-destructive px-3 py-4 text-center text-sm">
                Failed to load the members
              </div>
            )}
            {!loading && !error && members.length === 0 && (
              // Not `CommandEmpty`: the "You" item always matches, so cmdk
              // would never show it.
              <div className="text-muted-foreground px-3 py-4 text-center text-sm">
                No other members found.
              </div>
            )}
            {!loading &&
              members.map(member => (
                <CommandItem
                  key={member.user_id}
                  value={member.user_id}
                  onSelect={() => {
                    select(member)
                  }}
                >
                  <Check
                    className={cn(
                      'mr-2 size-4 shrink-0',
                      value?.user_id === member.user_id ? '' : 'opacity-0'
                    )}
                  />
                  <span className="flex min-w-0 flex-col">
                    <span className="truncate">{member.name}</span>
                    <span className="text-muted-foreground truncate text-xs">
                      {member.email}
                    </span>
                  </span>
                </CommandItem>
              ))}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
