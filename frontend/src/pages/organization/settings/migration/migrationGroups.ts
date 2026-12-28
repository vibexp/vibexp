import type {
  OrganizationSettingGroupUsage,
  OrganizationSettingsTeamUsage,
  SwitchableSettingGroup,
} from '@/services/organizationSettingsMigrationService'

export interface MigrationGroupMeta {
  group: SwitchableSettingGroup
  label: string
  noun: string
  href: string
  copyActionLabel: string
  copyDialogTitle: string
  /** Warning shown when switching while the organization has no value yet. */
  missingOrgValueWarning: string
  /** Whether the group still needs a default value specifically (model providers). */
  requiresDefault?: boolean
}

const BASE = '/organization/settings'

export const MIGRATION_GROUPS: Record<
  SwitchableSettingGroup,
  MigrationGroupMeta
> = {
  model_providers: {
    group: 'model_providers',
    label: 'Model providers',
    noun: 'model providers',
    href: `${BASE}/model-providers`,
    copyActionLabel: 'Copy from a team',
    copyDialogTitle: 'Copy model providers from a team',
    missingOrgValueWarning:
      'Your organization has no default model provider yet. AI features that use the default model provider will stop working across every team until you configure one.',
    requiresDefault: true,
  },
  search: {
    group: 'search',
    label: 'Search settings',
    noun: 'search settings',
    href: `${BASE}/search`,
    copyActionLabel: 'Copy from a team',
    copyDialogTitle: 'Copy search settings from a team',
    missingOrgValueWarning:
      'Your organization has no search settings yet, so all teams will fall back to the instance defaults.',
  },
  ai_summary: {
    group: 'ai_summary',
    label: 'AI summary',
    noun: 'AI summary settings',
    href: `${BASE}/ai-summary`,
    copyActionLabel: 'Copy from a team',
    copyDialogTitle: 'Copy AI summary settings from a team',
    missingOrgValueWarning:
      'Your organization has no AI summary settings yet, so all teams will fall back to the instance defaults.',
  },
  email: {
    group: 'email',
    label: 'Email provider',
    noun: 'email provider',
    href: `${BASE}/email-provider`,
    copyActionLabel: 'Copy from a team',
    copyDialogTitle: 'Copy email provider from a team',
    missingOrgValueWarning:
      'Your organization has no email provider yet, so all teams will fall back to the instance email provider.',
  },
  github: {
    group: 'github',
    label: 'GitHub App',
    noun: 'GitHub App',
    href: `${BASE}/github`,
    copyActionLabel: 'Move from a team',
    copyDialogTitle: 'Move GitHub App from a team',
    missingOrgValueWarning:
      'Your organization has no GitHub App yet, so GitHub integration will stop working for every team until you connect one.',
  },
  freshness: {
    group: 'freshness',
    label: 'Resource freshness',
    noun: 'freshness settings and rules',
    href: `${BASE}/freshness`,
    copyActionLabel: 'Copy defaults from a team',
    copyDialogTitle: 'Copy freshness defaults from a team',
    missingOrgValueWarning:
      'Your organization has no freshness defaults yet, so evaluation settings will fall back to the instance defaults (and no resources are flagged stale without organization rules).',
  },
}

export const SWITCHABLE_GROUP_ORDER: SwitchableSettingGroup[] = [
  'model_providers',
  'github',
  'search',
  'ai_summary',
  'email',
  'freshness',
]

export interface OverviewPendingItem {
  key: string
  label: string
  href: string
  teamNames: string[]
  privateWorkspacesCount: number
}

export function formatPrivateWorkspaceCount(count: number): string {
  if (count <= 0) return ''
  return count === 1
    ? '1 private workspace'
    : `${String(count)} private workspaces`
}

export function getSwitchableGroupUsage(
  usage: OrganizationSettingsTeamUsage,
  group: SwitchableSettingGroup
): OrganizationSettingGroupUsage {
  switch (group) {
    case 'model_providers':
      return usage.model_providers
    case 'search':
      return usage.search
    case 'ai_summary':
      return usage.ai_summary
    case 'email':
      return usage.email
    case 'github':
      return usage.github
    case 'freshness':
      return usage.freshness
  }
}

export function getMigrationGroupMeta(
  group: SwitchableSettingGroup
): MigrationGroupMeta {
  switch (group) {
    case 'model_providers':
      return MIGRATION_GROUPS.model_providers
    case 'search':
      return MIGRATION_GROUPS.search
    case 'ai_summary':
      return MIGRATION_GROUPS.ai_summary
    case 'email':
      return MIGRATION_GROUPS.email
    case 'github':
      return MIGRATION_GROUPS.github
    case 'freshness':
      return MIGRATION_GROUPS.freshness
  }
}

export function collectPendingOverviewItems(
  usage: OrganizationSettingsTeamUsage
): OverviewPendingItem[] {
  const items: OverviewPendingItem[] = []
  for (const group of SWITCHABLE_GROUP_ORDER) {
    const groupUsage = getSwitchableGroupUsage(usage, group)
    if (groupUsage.nothing_left_to_move) continue
    const meta = getMigrationGroupMeta(group)
    items.push({
      key: group,
      label: meta.label,
      href: meta.href,
      teamNames: groupUsage.teams.map(t => t.team_name),
      privateWorkspacesCount: groupUsage.private_workspaces_count,
    })
  }
  if (!usage.statuses.nothing_left_to_move) {
    items.push({
      key: 'statuses',
      label: 'Statuses',
      href: `${BASE}/statuses`,
      teamNames: usage.statuses.teams.map(t => t.team_name),
      privateWorkspacesCount: usage.statuses.private_workspaces_count,
    })
  }
  if (!usage.artifact_types.nothing_left_to_move) {
    items.push({
      key: 'artifact_types',
      label: 'Artifact types',
      href: `${BASE}/artifact-types`,
      teamNames: usage.artifact_types.teams.map(t => t.team_name),
      privateWorkspacesCount: usage.artifact_types.private_workspaces_count,
    })
  }
  return items
}
