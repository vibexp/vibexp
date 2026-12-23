import { NavLink } from 'react-router'

import { cn } from '@/lib/utils'

export interface OrganizationTab {
  label: string
  href: string
}

/**
 * The Organization area's sections (#1751), styled like the team scope's
 * `TeamTabs`. `NavLink`s, not Radix `Tabs`: each section is its own route, so
 * routing owns the active state and `aria-current="page"`.
 */
export function OrganizationTabs({
  tabs,
}: Readonly<{ tabs: OrganizationTab[] }>) {
  return (
    <nav aria-label="Organization sections" className="border-b">
      <ul className="-mb-px flex gap-6">
        {tabs.map(tab => (
          <li key={tab.href}>
            <NavLink
              to={tab.href}
              className={({ isActive }) =>
                cn(
                  'inline-block border-b-2 pb-3 text-sm transition-colors',
                  'focus-visible:ring-ring rounded-t-sm focus-visible:outline-none focus-visible:ring-2',
                  isActive
                    ? 'border-foreground text-foreground font-semibold'
                    : 'text-muted-foreground hover:text-foreground hover:border-muted-foreground border-transparent font-medium'
                )
              }
            >
              {tab.label}
            </NavLink>
          </li>
        ))}
      </ul>
    </nav>
  )
}
