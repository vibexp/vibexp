import { Bot, Cpu } from 'lucide-react'

import type { SettingItem } from '@/components/settings/SettingsGrid'

const BASE = '/organization/settings'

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
]
