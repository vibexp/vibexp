import type { components } from '@vibexp/api-client'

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
>

/** A rule of a team or an organization; an organization's names no project. */
export type FreshnessRuleView = Pick<
  FreshnessRule,
  | 'id'
  | 'project_id'
  | 'resource_types'
  | 'mediums'
  | 'threshold_days'
  | 'enabled'
>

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
  getRules: () => Promise<FreshnessRuleView[]>
  createRule: (request: UpdateFreshnessRuleRequest) => Promise<unknown>
  updateRule: (
    ruleId: string,
    request: UpdateFreshnessRuleRequest
  ) => Promise<unknown>
  deleteRule: (ruleId: string) => Promise<void>
}

export function teamFreshnessSettingsApi(teamId: string): FreshnessSettingsApi {
  return {
    getSettings: () => freshnessService.getSettings(teamId),
    updateSettings: request => freshnessService.updateSettings(teamId, request),
    resetSettings: () => freshnessService.resetSettings(teamId),
    getRules: () => freshnessService.getRules(teamId),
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

// The server refuses a body with a `project_id`, null included.
const organizationRuleBody = (
  request: UpdateFreshnessRuleRequest
): components['schemas']['UpdateOrganizationFreshnessRuleRequest'] => ({
  resource_types: request.resource_types,
  mediums: request.mediums,
  threshold_days: request.threshold_days,
  enabled: request.enabled,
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
      return rules.map(rule => ({ ...rule, project_id: null }))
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
