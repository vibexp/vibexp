import { beforeEach, describe, expect, it, vi } from 'vitest'

import { organizationSettingsMigrationService } from '../organizationSettingsMigrationService'

const client = vi.hoisted(() => ({
  GET: vi.fn(),
  POST: vi.fn(),
}))

vi.mock('@/lib/apiClientGenerated', () => ({
  generatedClient: client,
  unwrap: async <T>(promise: Promise<{ data?: T }>) => {
    const res = await promise
    return res.data as T
  },
}))

const ORG = '/api/v1/organizations/{organization_id}/settings'
const path = { organization_id: 'org-1' }

beforeEach(() => {
  vi.clearAllMocks()
  client.GET.mockResolvedValue({ data: { ok: true } })
  client.POST.mockResolvedValue({ data: { ok: true } })
})

describe('organizationSettingsMigrationService (#2001)', () => {
  it('fetches team usage', async () => {
    await organizationSettingsMigrationService.getTeamUsage('org-1')
    expect(client.GET).toHaveBeenCalledWith(`${ORG}/team-usage`, {
      params: { path },
    })
  })

  it('copies search, ai-summary, freshness defaults, and email provider from a team', async () => {
    await organizationSettingsMigrationService.copySearchFromTeam(
      'org-1',
      'team-1',
      true
    )
    await organizationSettingsMigrationService.copyAiSummaryFromTeam(
      'org-1',
      'team-1',
      false
    )
    await organizationSettingsMigrationService.copyFreshnessDefaultsFromTeam(
      'org-1',
      'team-1',
      true
    )
    await organizationSettingsMigrationService.copyEmailProviderFromTeam(
      'org-1',
      'team-1',
      false
    )

    expect(client.POST).toHaveBeenCalledWith(`${ORG}/search/copy-from-team`, {
      params: { path },
      body: { source_team_id: 'team-1', replace: true },
    })
    expect(client.POST).toHaveBeenCalledWith(
      `${ORG}/ai-summary/copy-from-team`,
      {
        params: { path },
        body: { source_team_id: 'team-1', replace: false },
      }
    )
    expect(client.POST).toHaveBeenCalledWith(
      `${ORG}/freshness/copy-from-team`,
      {
        params: { path },
        body: { source_team_id: 'team-1', replace: true },
      }
    )
    expect(client.POST).toHaveBeenCalledWith(
      `${ORG}/email-provider/copy-from-team`,
      {
        params: { path },
        body: { source_team_id: 'team-1', replace: false },
      }
    )
  })

  it('copies model providers and previews/moves GitHub App without replace', async () => {
    await organizationSettingsMigrationService.copyModelProvidersFromTeam(
      'org-1',
      'team-1',
      { providerIds: ['p-1'], replace: true }
    )
    await organizationSettingsMigrationService.getGitHubMigrationPreview(
      'org-1',
      'team-1'
    )
    await organizationSettingsMigrationService.getGitHubMigrationPreview(
      'org-1'
    )
    await organizationSettingsMigrationService.moveGitHubAppFromTeam(
      'org-1',
      'team-1'
    )

    expect(client.POST).toHaveBeenCalledWith(
      `${ORG}/model-providers/copy-from-team`,
      {
        params: { path },
        body: {
          source_team_id: 'team-1',
          provider_ids: ['p-1'],
          replace: true,
        },
      }
    )
    expect(client.GET).toHaveBeenCalledWith(
      `${ORG}/integrations/github/migration-preview`,
      {
        params: { path, query: { source_team_id: 'team-1' } },
      }
    )
    expect(client.GET).toHaveBeenCalledWith(
      `${ORG}/integrations/github/migration-preview`,
      {
        params: { path, query: undefined },
      }
    )
    expect(client.POST).toHaveBeenCalledWith(
      `${ORG}/integrations/github/app/move-from-team`,
      {
        params: { path },
        body: { source_team_id: 'team-1' },
      }
    )
  })
})
