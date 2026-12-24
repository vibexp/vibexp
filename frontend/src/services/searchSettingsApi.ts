import type { Inheritance } from '@/lib/settingInheritance'

import { generatedClient, unwrap } from '../lib/apiClientGenerated'
import {
  searchSettingsService,
  type TeamSearchSettings,
  type TeamSearchSettingsValues,
} from './searchSettingsService'

/** A ranking profile with where it comes from, for a team or an organization. */
export interface SearchSettingsView extends Inheritance<TeamSearchSettingsValues> {
  source: TeamSearchSettings['source']
  values: TeamSearchSettingsValues
  instance_defaults: TeamSearchSettingsValues
  /** Null for an organization, whose response does not carry the cap. */
  rank_candidate_cap: number | null
}

/**
 * The search settings operations of one owner. A team and an organization
 * (#1764) have the same ones on different paths, so the form is written against
 * this and works for both.
 */
export interface SearchSettingsApi {
  get: () => Promise<SearchSettingsView>
  update: (values: TeamSearchSettingsValues) => Promise<SearchSettingsView>
  reset: () => Promise<void>
}

const teamView = (settings: TeamSearchSettings): SearchSettingsView => ({
  source: settings.source,
  values: {
    recency_ranking_enabled: settings.recency_ranking_enabled,
    rank_weight_relevance: settings.rank_weight_relevance,
    rank_weight_created: settings.rank_weight_created,
    rank_weight_updated: settings.rank_weight_updated,
    rank_half_life_days: settings.rank_half_life_days,
  },
  instance_defaults: settings.instance_defaults,
  rank_candidate_cap: settings.rank_candidate_cap,
  organization_defaults: settings.organization_defaults,
  team_override_allowed: settings.team_override_allowed,
})

export function teamSearchSettingsApi(teamId: string): SearchSettingsApi {
  return {
    get: async () =>
      teamView(await searchSettingsService.getSearchSettings(teamId)),
    update: async values =>
      teamView(
        await searchSettingsService.updateSearchSettings(teamId, values)
      ),
    reset: () => searchSettingsService.resetSearchSettings(teamId),
  }
}

const ORGANIZATION_PATH =
  '/api/v1/organizations/{organization_id}/settings/search'

/** Every operation needs `org.settings.update`, reading included. */
export function organizationSearchSettingsApi(
  organizationId: string
): SearchSettingsApi {
  const params = { path: { organization_id: organizationId } }
  return {
    get: async () => ({
      ...(await unwrap(generatedClient.GET(ORGANIZATION_PATH, { params }))),
      rank_candidate_cap: null,
    }),
    update: async values => ({
      ...(await unwrap(
        generatedClient.PUT(ORGANIZATION_PATH, { params, body: values })
      )),
      rank_candidate_cap: null,
    }),
    reset: async () => {
      await unwrap(generatedClient.DELETE(ORGANIZATION_PATH, { params }))
    },
  }
}
