import type { OverrideGroup } from '@/services/organizationOverridePolicyService'

/** What the override page says about one setting group. */
export interface OverrideGroupInfo {
  group: OverrideGroup
  label: string
  /** The group inside a sentence, in the plural: "their own <noun>". */
  noun: string
  /** The effect on teams while they may override. */
  allowed: string
  /** The effect on teams while they may not. */
  refused: string
  /** What applies in place of the teams' own, for the warning. */
  instead: string
}

/** One entry per group of the policy, in the order of the settings hub. */
export const OVERRIDE_GROUPS: OverrideGroupInfo[] = [
  {
    group: 'model_providers',
    label: 'Model providers',
    noun: 'model providers',
    allowed:
      "Teams can add model providers of their own and use them instead of the organization's.",
    refused: "Every team uses the organization's model providers.",
    instead:
      "The organization's model providers apply instead. There is no instance default: until the organization has a default model provider, AI features that use the default stop working in every team.",
  },
  {
    group: 'search',
    label: 'Search',
    noun: 'search settings',
    allowed: 'Teams can choose their own search ranking.',
    refused: "Every team uses the organization's search ranking.",
    instead:
      "The organization's search settings apply instead. If it has none, the instance defaults apply.",
  },
  {
    group: 'ai_summary',
    label: 'AI summary',
    noun: 'AI summary settings',
    allowed: 'Teams can set up the AI summary of search results themselves.',
    refused: "Every team uses the organization's AI summary settings.",
    instead:
      "The organization's AI summary settings apply instead. If it has none, the instance defaults apply.",
  },
  {
    group: 'email',
    label: 'Email provider',
    noun: 'email providers',
    allowed:
      'Teams can send their mail through an email provider of their own.',
    refused:
      "Every team's mail goes through the organization's email provider.",
    instead:
      "The organization's email provider sends their mail instead. If it has none, the instance's provider does.",
  },
  {
    group: 'freshness',
    label: 'Resource freshness',
    noun: 'freshness settings and rules',
    allowed: 'Teams can set their own evaluation interval and freshness rules.',
    refused: "Every team uses the organization's freshness settings and rules.",
    instead:
      "The organization's settings and rules apply instead, from the next evaluation run on. If it has no settings, the instance defaults apply. If it has no rules, no resource is marked as stale.",
  },
  {
    group: 'github',
    label: 'GitHub App',
    noun: 'GitHub Apps',
    allowed: 'Teams can connect GitHub through a GitHub App of their own.',
    refused:
      "Every team uses the organization's GitHub App. Private workspaces have no GitHub access.",
    instead:
      "The organization's GitHub App is used instead. If it has none, no team has GitHub access. Private workspaces never use the organization's App, so they lose GitHub access in any case.",
  },
]
