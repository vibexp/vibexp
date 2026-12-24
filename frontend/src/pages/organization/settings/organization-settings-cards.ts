import {
  Bot,
  Cpu,
  Mail,
  Network,
  Shapes,
  SlidersHorizontal,
  Sparkles,
  Timer,
  Workflow,
} from 'lucide-react'

import { GitHubIcon } from '@/components/icons/GitHubIcon'
import type { SettingItem } from '@/components/settings/SettingsGrid'

const BASE = '/organization/settings'

/**
 * The GitHub App page. GitHub sends the admin back here after an install, and
 * the address is stored in the App's settings on github.com: moving the page
 * breaks every App registered before the move.
 */
export const ORGANIZATION_GITHUB_PATH = `${BASE}/github`

/**
 * The cards on the organization settings hub (#1763). Every page behind them
 * needs `org.settings.update`, as the whole section does, so a card carries no
 * permission of its own.
 */
export const ORGANIZATION_SETTINGS_CARDS: SettingItem[] = [
  {
    title: 'Model Providers',
    description: 'LLM providers every team of the organization can use.',
    icon: Bot,
    href: `${BASE}/model-providers`,
  },
  {
    title: 'Embedding Provider',
    description: 'The provider for semantic search, and which teams use it.',
    icon: Cpu,
    href: `${BASE}/embedding-provider`,
  },
  {
    title: 'GitHub App',
    description: 'One GitHub App for the teams that have none of their own.',
    icon: GitHubIcon,
    href: ORGANIZATION_GITHUB_PATH,
  },
  {
    title: 'Artifact Types',
    description: 'Custom artifact categories for every team.',
    icon: Shapes,
    href: `${BASE}/artifact-types`,
  },
  {
    title: 'Statuses',
    description:
      'Custom statuses for prompts and other resources in every team.',
    icon: Workflow,
    href: `${BASE}/statuses`,
  },
  {
    title: 'Search Settings',
    description: 'How search results are ranked in teams by default.',
    icon: SlidersHorizontal,
    href: `${BASE}/search`,
  },
  {
    title: 'AI Summary',
    description: 'How search summarizes its results in teams by default.',
    icon: Sparkles,
    href: `${BASE}/ai-summary`,
  },
  {
    title: 'Email Provider',
    description: "Send the organization's email through your own provider.",
    icon: Mail,
    href: `${BASE}/email-provider`,
  },
  {
    title: 'Resource Freshness',
    description: 'Flag resources that teams have stopped using.',
    icon: Timer,
    href: `${BASE}/freshness`,
  },
  {
    title: 'Team Overrides',
    description: 'Which settings a team may replace with its own.',
    icon: Network,
    href: `${BASE}/overrides`,
  },
]
