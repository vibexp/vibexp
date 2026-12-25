import {
  BookOpen,
  Building2,
  FileText,
  HardDrive,
  Home,
  type LucideIcon,
  Package,
  Plug,
  Rss,
  Search as SearchIcon,
  Settings as SettingsIcon,
  Users,
  UsersRound,
} from 'lucide-react'

export interface NavItem {
  label: string
  href: string
  icon: LucideIcon
  children?: { label: string; href: string }[]
  /** Shown only to a user who belongs to an organization. */
  requiresOrganization?: boolean
}

/**
 * Sidebar navigation, grouped into design-system style sections. Each group
 * renders an uppercase muted label above its links (mirrors the DS docs
 * sidebar: "GET STARTED / FOUNDATIONS / LIBRARY"). Group labels are hidden in
 * the collapsed icon rail (md–lg) where there's no room for them.
 */
export interface NavGroup {
  label: string
  items: NavItem[]
}

export const NAV_GROUPS: NavGroup[] = [
  {
    label: 'General',
    items: [
      { label: 'Dashboard', href: '/', icon: Home },
      { label: 'Search', href: '/search', icon: SearchIcon },
      { label: 'AI Feeds', href: '/feeds', icon: Rss },
    ],
  },
  {
    label: 'Workspace',
    items: [
      {
        label: 'Prompts',
        href: '/prompts',
        icon: FileText,
        children: [
          { label: 'My Prompts', href: '/prompts' },
          { label: 'Prompt Gallery', href: '/prompt-gallery' },
        ],
      },
      { label: 'Artifacts', href: '/artifacts', icon: Package },
      { label: 'Blueprints', href: '/blueprints', icon: BookOpen },
      { label: 'Memories', href: '/memories', icon: HardDrive },
      { label: 'Agents', href: '/agents', icon: Users },
    ],
  },
  {
    label: 'System',
    items: [
      // One entry for every way of connecting a tool (MCP, CLI, REST API, API
      // client): setup pages visited once, which used to take four rows of
      // their own. The tabs live on the page.
      { label: 'Connect', href: '/connect', icon: Plug },
      // `UsersRound`, not `Users`: the Agents entry above already uses `Users`,
      // and the collapsed icon rail (md-lg) shows icons only - two identical
      // glyphs would be indistinguishable there.
      { label: 'Teams', href: '/teams', icon: UsersRound },
      // The organization area (#1749): the user's one organization, so no
      // switcher and no id in the address.
      {
        label: 'Organization',
        href: '/organization',
        icon: Building2,
        requiresOrganization: true,
      },
      { label: 'Settings', href: '/settings', icon: SettingsIcon },
    ],
  },
]

/**
 * The groups as a given user sees them: entries that need an organization are
 * dropped for a user with none, and a group left empty goes with them.
 */
export function navGroupsFor(hasOrganization: boolean): NavGroup[] {
  if (hasOrganization) return NAV_GROUPS
  return NAV_GROUPS.map(g => ({
    ...g,
    items: g.items.filter(i => !i.requiresOrganization),
  })).filter(g => g.items.length > 0)
}

/**
 * Flattened list of all nav items, preserving group order. Kept for consumers
 * that need a single sequence (e.g. breadcrumb route matching) and for
 * backwards compatibility with components that don't care about grouping.
 */
export const NAV_ITEMS: NavItem[] = NAV_GROUPS.flatMap(g => g.items)

/**
 * Pages that sit under a section (or under none) at a fixed address and have
 * no data to name them with — the breadcrumb's last crumb for each. A page
 * about one thing (a resource, a team) names itself with `useBreadcrumbLeaf`
 * instead.
 */
export const STATIC_PAGE_LEAVES: ReadonlyMap<string, string> = new Map([
  ['/notifications', 'Notifications'],
  ['/settings/account', 'Account settings'],
  ['/settings/activities', 'Activities'],
  ['/settings/notifications', 'Notification preferences'],
  ['/settings/api-keys', 'API keys'],
  ['/prompt-gallery', 'Prompt Gallery'],
  ['/organization/members', 'Members'],
  ['/organization/teams', 'Teams'],
  ['/organization/projects', 'Projects'],
  ['/organization/audit', 'Audit log'],
  ['/organization/settings', 'Settings'],
  ['/organization/settings/model-providers', 'Model providers'],
  ['/organization/settings/embedding-provider', 'Embedding provider'],
  ['/organization/settings/github', 'GitHub App'],
  ['/organization/settings/artifact-types', 'Artifact types'],
  ['/organization/settings/statuses', 'Statuses'],
  ['/organization/settings/search', 'Search settings'],
  ['/organization/settings/ai-summary', 'AI summary'],
  ['/organization/settings/email-provider', 'Email provider'],
  ['/organization/settings/freshness', 'Resource freshness'],
  ['/organization/settings/overrides', 'Team overrides'],
])
