import { ChevronRight } from 'lucide-react'
import { NavLink, useLocation } from 'react-router'

import { type NavItem } from '@/components/layout/nav-items'
import { useShell } from '@/components/layout/ShellContext'
import { SidebarBrand } from '@/components/layout/SidebarBrand'
import { SidebarProductMark } from '@/components/layout/SidebarProductMark'
import { TeamSwitcher } from '@/components/layout/TeamSwitcher'
import { useNavGroups } from '@/components/layout/useNavGroups'
import { useNavLinkActive } from '@/components/layout/useNavLinkActive'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { ScrollArea } from '@/components/ui/scroll-area'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

import { OrganizationSwitcher } from './OrganizationSwitcher'

/**
 * Responsive, collapsible sidebar (#886).
 *
 * - `< md` (< 768px): hidden. Header renders a mobile drawer.
 * - `md`–`lg` (768–1024px): 60px icon rail. Labels hidden, tooltips on
 *   hover. Collapsible groups flatten to a single icon-link that
 *   navigates to the parent's href.
 * - `lg+` (≥ 1024px): 264px expanded with labels, collapsible children and
 *   chevrons — unless the user folded it from the header, in which case it
 *   stays in the icon-rail form at every size.
 *
 * `expanded` below means "the lg+ expanded form is allowed"; every `lg:`
 * class that widens the rail is gated on it so a folded sidebar renders
 * exactly like the md rail.
 */
const rowClass = (active: boolean, expanded: boolean) =>
  cn(
    'flex items-center gap-[9px] rounded-md py-[7px] text-sm font-normal transition-colors',
    'justify-center px-0',
    expanded && 'lg:justify-start lg:px-2.5',
    active
      ? 'bg-sidebar-accent text-sidebar-accent-foreground font-semibold'
      : 'text-sidebar-foreground hover:bg-sidebar-accent/50'
  )

function RailLinkWithTooltip({
  item,
  expanded,
}: Readonly<{ item: NavItem; expanded: boolean }>) {
  const Icon = item.icon
  const end = item.href === '/'
  // Computed outside the NavLink so it can take a plain STRING `className`,
  // which is what makes it safe to slot directly into `TooltipTrigger asChild`
  // (see the note on the trigger below). The hook mirrors NavLink's own
  // `isActive`, so the highlight is identical.
  const active = useNavLinkActive(item.href, end)
  return (
    <Tooltip>
      {/* The slotted child IS the popper's anchor: Radix renders the trigger as
          `PopperPrimitive.Anchor asChild`. It must therefore have a real box --
          a `display: contents` wrapper generates no principal box, so
          `getBoundingClientRect()` is 0x0 at (0,0) and every tooltip lands on
          the logo in the top-left corner (#891). Slot also string-joins
          `className`, so NavLink's function form must not be used here. */}
      <TooltipTrigger asChild>
        <NavLink
          to={item.href}
          end={end}
          className={rowClass(active, expanded)}
        >
          <Icon className="size-[15px] shrink-0 opacity-85" aria-hidden />
          <span className={expanded ? 'hidden lg:inline' : 'hidden'}>
            {item.label}
          </span>
        </NavLink>
      </TooltipTrigger>
      {/* Only surface the tooltip where labels are hidden. In the expanded
          desktop form the tooltip would repeat the label text. */}
      <TooltipContent side="right" className={expanded ? 'lg:hidden' : ''}>
        {item.label}
      </TooltipContent>
    </Tooltip>
  )
}

function RailGroupLink({
  item,
  pathname,
  expanded,
}: Readonly<{
  item: NavItem
  pathname: string
  expanded: boolean
}>) {
  const Icon = item.icon
  const isActive =
    pathname === item.href ||
    pathname.startsWith(item.href + '/') ||
    (item.children ?? []).some(c => pathname.startsWith(c.href))
  return (
    <Tooltip>
      {/* Slotted directly, for the same reason as `RailLinkWithTooltip`: the
          trigger is the popper's anchor and needs a real box. `isActive` is
          already a boolean here, so the className is already a string. */}
      <TooltipTrigger asChild>
        <NavLink
          to={item.href}
          className={cn(
            'flex items-center justify-center gap-2 rounded-md px-0 py-2 text-sm transition-colors',
            expanded && 'lg:hidden',
            isActive
              ? 'bg-sidebar-accent text-sidebar-accent-foreground'
              : 'hover:bg-sidebar-accent/50'
          )}
        >
          <Icon className="size-[15px] shrink-0 opacity-85" aria-hidden />
        </NavLink>
      </TooltipTrigger>
      <TooltipContent side="right">{item.label}</TooltipContent>
    </Tooltip>
  )
}

function ExpandedGroup({
  item,
  pathname,
}: Readonly<{
  item: NavItem
  pathname: string
}>) {
  const Icon = item.icon
  const children = item.children ?? []
  const isGroupOpen =
    pathname === item.href ||
    pathname.startsWith(item.href + '/') ||
    children.some(c => pathname.startsWith(c.href))

  return (
    <Collapsible defaultOpen={isGroupOpen} className="hidden lg:block">
      <CollapsibleTrigger
        className={cn(
          rowClass(isGroupOpen, true),
          'w-full cursor-pointer justify-between'
        )}
      >
        <span className="flex items-center gap-[9px]">
          <Icon className="size-[15px] shrink-0 opacity-85" aria-hidden />
          <span>{item.label}</span>
        </span>
        <ChevronRight className="size-4 opacity-50 transition-transform data-[state=open]:rotate-90" />
      </CollapsibleTrigger>
      <CollapsibleContent className="ml-6 mt-0.5 flex flex-col gap-0.5 border-l pl-2">
        {children.map(child => (
          <NavLink
            key={child.href}
            to={child.href}
            className={({ isActive }) =>
              cn(
                'rounded-md px-3 py-1.5 text-sm transition-colors',
                isActive
                  ? 'bg-sidebar-accent text-sidebar-accent-foreground font-medium'
                  : 'text-muted-foreground hover:bg-sidebar-accent/50 hover:text-sidebar-foreground'
              )
            }
          >
            {child.label}
          </NavLink>
        ))}
      </CollapsibleContent>
    </Collapsible>
  )
}

export function Sidebar() {
  const { pathname } = useLocation()
  const navGroups = useNavGroups()
  const { navExpanded: expanded, isDesktop } = useShell()
  // The sidebar is only ever wide at `lg+`; below that it is the icon rail
  // whatever the stored preference says.
  const wide = expanded && isDesktop

  return (
    <TooltipProvider delayDuration={0}>
      <aside
        data-testid="app-sidebar"
        data-state={expanded ? 'expanded' : 'collapsed'}
        className={cn(
          // Sticky with a viewport-height box, like the details column: the
          // navigation stays put while a long article scrolls, and the nav
          // itself scrolls inside its ScrollArea if it is taller than the
          // viewport (#971).
          'bg-sidebar text-sidebar-foreground sticky top-0 hidden h-dvh shrink-0 border-r transition-[width] duration-200 md:flex md:flex-col',
          'w-rail-collapsed',
          expanded && 'lg:w-rail-expanded'
        )}
      >
        <SidebarBrand expanded={expanded} />
        {/* The workspace, directly under the brand: the scope of everything
            below it. The brand block itself is untouched. */}
        <div
          className={cn(
            'flex flex-col gap-1.5 px-2 pb-1',
            wide ? 'lg:px-3.5' : 'items-center'
          )}
          data-testid="sidebar-team-switcher"
        >
          <OrganizationSwitcher variant={wide ? 'full' : 'rail'} />
          <TeamSwitcher variant={wide ? 'full' : 'rail'} />
        </div>
        <ScrollArea className="flex-1">
          <nav
            className={cn(
              'flex flex-col gap-0.5 px-2 pb-2 pt-5',
              expanded && 'lg:px-3.5'
            )}
          >
            {navGroups.map(group => (
              <div key={group.label} className="mt-[18px] first:mt-0">
                <div
                  className={cn(
                    'text-muted-foreground hidden px-2.5 pb-[7px] text-xs font-bold tracking-wider uppercase',
                    expanded && 'lg:block'
                  )}
                >
                  {group.label}
                </div>
                {group.items.map(item => {
                  const hasChildren = !!item.children?.length
                  if (!hasChildren) {
                    return (
                      <RailLinkWithTooltip
                        key={item.href}
                        item={item}
                        expanded={expanded}
                      />
                    )
                  }
                  return (
                    <div key={item.href}>
                      {expanded && (
                        <ExpandedGroup item={item} pathname={pathname} />
                      )}
                      <RailGroupLink
                        item={item}
                        pathname={pathname}
                        expanded={expanded}
                      />
                    </div>
                  )
                })}
              </div>
            ))}
          </nav>
        </ScrollArea>
        <SidebarProductMark expanded={expanded} />
      </aside>
    </TooltipProvider>
  )
}
