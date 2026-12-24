/** Which level a setting in effect comes from. `instance` includes built-in values. */
export type SettingSource = 'team' | 'organization' | 'instance'

/**
 * What a team's settings say about the level above (#1766). An organization's
 * own settings leave both out: only the instance is above them.
 */
export interface Inheritance<Values> {
  /** False when the organization does not let teams have settings of their own. */
  team_override_allowed?: boolean
  /** What a reset lands on; null when the organization has none. */
  organization_defaults?: Values | null
}

export const canOverride = (settings: Inheritance<unknown>) =>
  settings.team_override_allowed !== false

export const resetTarget = (settings: Inheritance<unknown>) =>
  settings.organization_defaults
    ? "your organization's settings"
    : 'the instance defaults'

export const resetLabel = (settings: Inheritance<unknown>) =>
  settings.organization_defaults
    ? 'Use organization settings'
    : 'Reset to defaults'
