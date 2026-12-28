import type { components } from '@vibexp/api-client'

import type { Inheritance } from '@/lib/settingInheritance'

import { generatedClient, unwrap } from '../lib/apiClientGenerated'
import {
  type FreshnessRule,
  freshnessService,
  type TeamFreshnessSettings,
  type UpdateFreshnessRuleRequest,
  type UpdateTeamFreshnessSettingsRequest,
} from './freshnessService'

export type FreshnessSettingsView = Pick<
  TeamFreshnessSettings,
  'source' | 'interval_seconds' | 'reversibility_enabled' | 'defaults'
> &
  Inheritance<TeamFreshnessSettings['defaults']>

/** A rule of a team or an organization (#736, #1999). */
export type FreshnessRuleView = Pick<
  FreshnessRule,
  | 'id'
  | 'project_id'
  | 'resource_types'
  | 'mediums'
  | 'threshold_days'
  | 'enabled'
> & {
  team_id?: string | null
  team_name?: string | null
  project_name?: string | null
}

export type SaveFreshnessRuleRequest = UpdateFreshnessRuleRequest & {
  team_id?: string | null
}

export interface FreshnessRulesView {
  /** The owner's own rules, the only ones it can change. */
  rules: FreshnessRuleView[]
  /**
   * The rules of a team's organization. They apply only while the team has no
   * rule of its own, or may not use any.
   */
  organization_rules: FreshnessRuleView[]
  team_override_allowed?: boolean
}

/**
 * The freshness operations of one owner. A team and an organization (#1764) have
 * the same ones on different paths, so the settings and the rules are written
 * against this and work for both.
 */
export interface FreshnessSettingsApi {
  getSettings: () => Promise<FreshnessSettingsView>
  updateSettings: (
    request: UpdateTeamFreshnessSettingsRequest
  ) => Promise<FreshnessSettingsView>
  resetSettings: () => Promise<void>
  getRules: () => Promise<FreshnessRulesView>
  createRule: (request: SaveFreshnessRuleRequest) => Promise<unknown>
  updateRule: (
    ruleId: string,
    request: SaveFreshnessRuleRequest
  ) => Promise<unknown>
  deleteRule: (ruleId: string) => Promise<void>
}

const toOrganizationRuleView = (
  rule: components['schemas']['OrganizationFreshnessRule']
): FreshnessRuleView => ({
  id: rule.id,
  team_id: rule.team_id ?? null,
  team_name: rule.team_name ?? null,
  project_id: rule.project_id ?? null,
  project_name: rule.project_name ?? null,
  resource_types: rule.resource_types,
  mediums: rule.mediums,
  threshold_days: rule.threshold_days,
  enabled: rule.enabled,
})

export function teamFreshnessSettingsApi(teamId: string): FreshnessSettingsApi {
  return {
    getSettings: () => freshnessService.getSettings(teamId),
    updateSettings: request => freshnessService.updateSettings(teamId, request),
    resetSettings: () => freshnessService.resetSettings(teamId),
    getRules: async () => {
      const list = await freshnessService.getRules(teamId)
      return {
        ...list,
        organization_rules: list.organization_rules.map(toOrganizationRuleView),
      }
    },
    createRule: request => freshnessService.createRule(teamId, request),
    updateRule: (ruleId, request) =>
      freshnessService.updateRule(teamId, ruleId, request),
    deleteRule: ruleId => freshnessService.deleteRule(teamId, ruleId),
  }
}

const organizationSettingsView = ({
  source,
  values,
  instance_defaults,
}: components['schemas']['OrganizationFreshnessSettings']): FreshnessSettingsView => ({
  source,
  ...values,
  defaults: instance_defaults,
})

const organizationRuleBody = (
  request: SaveFreshnessRuleRequest
): components['schemas']['UpdateOrganizationFreshnessRuleRequest'] => ({
  resource_types: request.resource_types,
  mediums: request.mediums,
  threshold_days: request.threshold_days,
  enabled: request.enabled,
  team_id: request.team_id ?? null,
  project_id: request.project_id ?? null,
})

/** Every operation needs `org.settings.update`, reading included. */
export function organizationFreshnessSettingsApi(
  organizationId: string
): FreshnessSettingsApi {
  const path = { organization_id: organizationId }
  return {
    getSettings: async () =>
      organizationSettingsView(
        await unwrap(
          generatedClient.GET(
            '/api/v1/organizations/{organization_id}/settings/freshness',
            { params: { path } }
          )
        )
      ),
    updateSettings: async request =>
      organizationSettingsView(
        await unwrap(
          generatedClient.PUT(
            '/api/v1/organizations/{organization_id}/settings/freshness',
            { params: { path }, body: request }
          )
        )
      ),
    resetSettings: async () => {
      await unwrap(
        generatedClient.DELETE(
          '/api/v1/organizations/{organization_id}/settings/freshness',
          { params: { path } }
        )
      )
    },
    getRules: async () => {
      const { rules } = await unwrap(
        generatedClient.GET(
          '/api/v1/organizations/{organization_id}/settings/freshness/rules',
          { params: { path } }
        )
      )
      return {
        rules: rules.map(toOrganizationRuleView),
        organization_rules: [],
      }
    },
    createRule: request =>
      unwrap(
        generatedClient.POST(
          '/api/v1/organizations/{organization_id}/settings/freshness/rules',
          { params: { path }, body: organizationRuleBody(request) }
        )
      ),
    updateRule: (ruleId, request) =>
      unwrap(
        generatedClient.PUT(
          '/api/v1/organizations/{organization_id}/settings/freshness/rules/{rule_id}',
          {
            params: { path: { ...path, rule_id: ruleId } },
            body: organizationRuleBody(request),
          }
        )
      ),
    deleteRule: async ruleId => {
      await unwrap(
        generatedClient.DELETE(
          '/api/v1/organizations/{organization_id}/settings/freshness/rules/{rule_id}',
          { params: { path: { ...path, rule_id: ruleId } } }
        )
      )
    },
  }
}
