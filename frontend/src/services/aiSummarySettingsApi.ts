import type { components } from '@vibexp/api-client'

import type { Inheritance } from '@/lib/settingInheritance'

import { generatedClient, unwrap } from '../lib/apiClientGenerated'
import {
  aiSummarySettingsService,
  type TeamAISummarySettings,
  type TeamAISummarySettingsValues,
} from './aiSummarySettingsService'

/** An AI summary profile with where it comes from, for a team or an organization. */
export type AISummarySettingsView = Pick<
  TeamAISummarySettings,
  'source' | 'values' | 'instance_defaults' | 'available'
> &
  Inheritance<TeamAISummarySettingsValues>

/**
 * The AI summary settings operations of one owner. A team and an organization
 * (#1764) have the same ones on different paths, so the card is written against
 * this and works for both.
 */
export interface AISummarySettingsApi {
  get: () => Promise<AISummarySettingsView>
  update: (
    values: TeamAISummarySettingsValues
  ) => Promise<AISummarySettingsView>
  reset: () => Promise<void>
}

export function teamAISummarySettingsApi(teamId: string): AISummarySettingsApi {
  return {
    get: () => aiSummarySettingsService.getAISummarySettings(teamId),
    update: values =>
      aiSummarySettingsService.updateAISummarySettings(teamId, values),
    reset: () => aiSummarySettingsService.resetAISummarySettings(teamId),
  }
}

const ORGANIZATION_PATH =
  '/api/v1/organizations/{organization_id}/settings/ai-summary'

// An organization without a model provider still has settings worth editing:
// its teams may run the summary on providers of their own.
const organizationView = (
  settings: components['schemas']['OrganizationAISummarySettings']
): AISummarySettingsView => ({ ...settings, available: true })

/** Every operation needs `org.settings.update`, reading included. */
export function organizationAISummarySettingsApi(
  organizationId: string
): AISummarySettingsApi {
  const params = { path: { organization_id: organizationId } }
  return {
    get: async () =>
      organizationView(
        await unwrap(generatedClient.GET(ORGANIZATION_PATH, { params }))
      ),
    update: async values =>
      organizationView(
        await unwrap(
          generatedClient.PUT(ORGANIZATION_PATH, { params, body: values })
        )
      ),
    reset: async () => {
      await unwrap(generatedClient.DELETE(ORGANIZATION_PATH, { params }))
    },
  }
}
