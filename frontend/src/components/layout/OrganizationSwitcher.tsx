import { Building2, Check, ChevronsUpDown } from 'lucide-react'
import { useState } from 'react'

import { Button } from '@/components/ui/button'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useOrganization } from '@/contexts/OrganizationContext'
import { cn } from '@/lib/utils'

interface OrganizationSwitcherProps {
  /** As in `TeamSwitcher`: `rail` is the icon-sized trigger of the collapsed sidebar. */
  variant?: 'full' | 'rail'
}

/**
 * The organization selector, above the team switcher. A user in one
 * organization has nothing to choose and never sees it.
 */
export function OrganizationSwitcher({
  variant = 'full',
}: Readonly<OrganizationSwitcherProps>) {
  const { organizations, currentOrganization, switchOrganization } =
    useOrganization()
  const [open, setOpen] = useState(false)
  const rail = variant === 'rail'

  if (organizations.length < 2 || !currentOrganization) return null

  const { name } = currentOrganization
  const trigger = (
    <PopoverTrigger asChild>
      <Button
        variant="outline"
        size="sm"
        role="combobox"
        aria-expanded={open}
        aria-label={`Organization: ${name}`}
        className={rail ? 'size-9 p-0' : 'h-9 w-full min-w-0 justify-between'}
        data-testid="organization-switcher"
      >
        {rail ? (
          <Building2 className="size-4" />
        ) : (
          <>
            <span className="flex min-w-0 items-center gap-2">
              <Building2 className="size-4 shrink-0 opacity-50" />
              <span className="truncate">{name}</span>
            </span>
            <ChevronsUpDown className="ml-2 size-4 shrink-0 opacity-50" />
          </>
        )}
      </Button>
    </PopoverTrigger>
  )

  return (
    <Popover open={open} onOpenChange={setOpen}>
      {rail ? (
        <Tooltip>
          <TooltipTrigger asChild>{trigger}</TooltipTrigger>
          <TooltipContent side="right">{name}</TooltipContent>
        </Tooltip>
      ) : (
        trigger
      )}
      <PopoverContent
        className="w-60 p-0"
        align="start"
        side={rail ? 'right' : 'bottom'}
      >
        <Command>
          <CommandInput placeholder="Search organization…" className="h-9" />
          <CommandList>
            <CommandEmpty>No organizations found.</CommandEmpty>
            <CommandGroup>
              {organizations.map(organization => (
                <CommandItem
                  key={organization.id}
                  // Two organizations may share a name; the slug is unique.
                  value={`${organization.name} ${organization.slug}`}
                  disabled={organization.status === 'suspended'}
                  onSelect={() => {
                    setOpen(false)
                    if (organization.id !== currentOrganization.id) {
                      switchOrganization(organization.id)
                    }
                  }}
                >
                  <Check
                    className={cn(
                      'mr-2 size-4',
                      organization.id === currentOrganization.id
                        ? 'opacity-100'
                        : 'opacity-0'
                    )}
                  />
                  <span className="truncate">{organization.name}</span>
                  {organization.status === 'suspended' && (
                    <span className="text-muted-foreground ml-auto text-xs">
                      Suspended
                    </span>
                  )}
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
