import {
  Bot,
  Cpu,
  History,
  Mail,
  Shapes,
  SlidersHorizontal,
  Timer,
  Workflow,
} from 'lucide-react'

import { GitHubIcon } from '@/components/icons/GitHubIcon'
import type { SettingItem } from '@/components/settings/SettingsGrid'
import type { TeamPermission } from '@/hooks/usePermissions'
import type { TeamOverridePolicy } from '@/services/teamOverridePolicyService'

/**
 * A hub card, plus the permission the card's page requires.
 *
 * `SettingItem` itself stays permission-free: it is shared with the personal
 * settings hub (#537), which has no team to gate against. Cards without a
 * `permission` are shown to every member, which is every card the relocation
 * (#540) brought over — their pages fail closed on their own writes.
 */
export interface TeamSettingsCard extends SettingItem {
  permission?: TeamPermission
  /**
   * The setting groups the page changes, when it does nothing else. With all of
   * them set by the organization, a team can only look at the page (#1766).
   */
  groups?: (keyof TeamOverridePolicy)[]
}

/**
 * The cards shown on the team settings hub, for one team (#539, populated #540).
 *
 * A sibling data module rather than a const inside `TeamSettings.tsx`, for the
 * same two reasons as `team-tabs.ts`: a `.tsx` exporting a component and a
 * value trips `react-refresh/only-export-components`, and keeping the data
 * separate makes it testable — and mockable — without rendering the page.
 *
 * Icons and copy are carried over verbatim from `pages/settings/Settings.tsx` so
 * the relocated cards are recognisably the same ones. "Artifact Types" keeps its
 * title — `customization` is only the route segment.
 *
 * #543 removes the corresponding cards from the personal hub.
 */
export function teamSettingsCardsFor(teamId: string): TeamSettingsCard[] {
  const base = `/teams/${teamId}/settings`
  return [
    {
      title: 'Search Settings',
      description: 'Choose how search results are ranked for your team.',
      icon: SlidersHorizontal,
      href: `${base}/search`,
      groups: ['search'],
    },
    {
      title: 'Resource Freshness',
      description: 'Flag resources your team has stopped using.',
      icon: Timer,
      href: `${base}/freshness`,
    },
    {
      title: 'Model Providers',
      description:
        'Configure OpenAI-compatible LLM providers for your AI applications.',
      icon: Bot,
      href: `${base}/model-providers`,
      groups: ['model_providers', 'ai_summary'],
    },
    {
      title: 'Embedding Providers',
      description:
        "See the provider behind your team's semantic search, and its coverage.",
      icon: Cpu,
      href: `${base}/embedding-providers`,
    },
    {
      title: 'Email Provider',
      description: "Send your team's email through your own provider.",
      icon: Mail,
      href: `${base}/email-provider`,
      groups: ['email'],
    },
    {
      title: 'GitHub Integration',
      description: 'Connect GitHub repositories to your team workspace.',
      icon: GitHubIcon,
      href: `${base}/integrations/github`,
    },
    {
      title: 'Artifact Types',
      description: 'Create and manage custom categories for your artifacts.',
      icon: Shapes,
      href: `${base}/customization`,
    },
    {
      // No `permission`: every member may see the team's statuses. The page
      // gates its own write controls on `team.settings.update` (#1269).
      title: 'Statuses',
      description: 'Add custom statuses for your prompts and other resources.',
      icon: Workflow,
      href: `${base}/statuses`,
    },
    {
      // The compensating control for cross-team copy (epic #827): configuration
      // can arrive from outside the team, so its owners need to see what came
      // in and who brought it. Owner/admin only, matching the endpoint's own
      // `team.settings.update` gate (#832) — the hub hides the card, and the
      // page repeats the check for anyone deep-linking straight to it. The log
      // also records custom status changes (#1265), hence "or changed".
      title: 'Audit',
      description:
        'See what configuration was copied in or changed, and by whom.',
      icon: History,
      href: `${base}/audit`,
      permission: 'team.settings.update',
    },
  ]
}
