import { beforeEach, describe, expect, it, vi } from 'vitest'

import { organizationAISummarySettingsApi } from '../aiSummarySettingsApi'
import { organizationEmailProviderApi } from '../emailProviderApi'
import { organizationFreshnessSettingsApi } from '../freshnessSettingsApi'
import { organizationOverridePolicyService } from '../organizationOverridePolicyService'
import {
  organizationSearchSettingsApi,
  teamSearchSettingsApi,
} from '../searchSettingsApi'

const client = vi.hoisted(() => ({
  GET: vi.fn(),
  POST: vi.fn(),
  PUT: vi.fn(),
  DELETE: vi.fn(),
}))
vi.mock('@/lib/apiClientGenerated', async () => ({
  ...(await vi.importActual('@/lib/apiClientGenerated')),
  generatedClient: client,
}))

const respond = (data: unknown) => ({
  data,
  response: { ok: true, status: 200, statusText: 'OK' } as Response,
})
const failure = {
  error: {
    type: 'https://api.vibexp.io/errors/INTERNAL',
    title: 'broken',
    status: 500,
    detail: 'broken',
    code: 'INTERNAL',
    request_id: 'req-1',
    timestamp: '2026-12-01T00:00:00Z',
  },
  response: { ok: false, status: 500, statusText: 'broken' } as Response,
}

const ORG = '/api/v1/organizations/{organization_id}/settings'
const path = { organization_id: 'org-1' }
const params = { path }

const ranking = {
  recency_ranking_enabled: true,
  rank_weight_relevance: 0.5,
  rank_weight_created: 0.3,
  rank_weight_updated: 0.2,
  rank_half_life_days: 90,
}

beforeEach(() => {
  vi.clearAllMocks()
  for (const method of Object.values(client)) {
    method.mockResolvedValue(respond({}))
  }
})

describe('search settings', () => {
  it('gives a team and an organization the same view', async () => {
    client.GET.mockResolvedValueOnce(
      respond({
        source: 'team',
        ...ranking,
        instance_defaults: ranking,
        organization_defaults: null,
        team_override_allowed: true,
        rank_candidate_cap: 200,
      })
    )
    await expect(teamSearchSettingsApi('team-1').get()).resolves.toEqual({
      source: 'team',
      values: ranking,
      instance_defaults: ranking,
      rank_candidate_cap: 200,
      organization_defaults: null,
      team_override_allowed: true,
    })

    client.GET.mockResolvedValueOnce(
      respond({
        source: 'organization',
        values: ranking,
        instance_defaults: ranking,
      })
    )
    await expect(organizationSearchSettingsApi('org-1').get()).resolves.toEqual(
      {
        source: 'organization',
        values: ranking,
        instance_defaults: ranking,
        rank_candidate_cap: null,
      }
    )
    expect(client.GET).toHaveBeenLastCalledWith(`${ORG}/search`, { params })
  })

  it('writes to the organization', async () => {
    const api = organizationSearchSettingsApi('org-1')
    await api.update(ranking)
    await api.reset()
    expect(client.PUT).toHaveBeenCalledWith(`${ORG}/search`, {
      params,
      body: ranking,
    })
    expect(client.DELETE).toHaveBeenCalledWith(`${ORG}/search`, { params })
  })
})

it('reads and writes the AI summary of the organization', async () => {
  const api = organizationAISummarySettingsApi('org-1')
  const values = {
    enabled: true,
    model_provider_id: null,
    top_n: 5,
    style: 'balanced' as const,
    max_output_tokens: 800,
  }
  // Teams may bring their own provider, so it is always available here.
  await expect(api.get()).resolves.toMatchObject({ available: true })
  await api.update(values)
  await api.reset()
  expect(client.GET).toHaveBeenCalledWith(`${ORG}/ai-summary`, { params })
  expect(client.PUT).toHaveBeenCalledWith(`${ORG}/ai-summary`, {
    params,
    body: values,
  })
  expect(client.DELETE).toHaveBeenCalledWith(`${ORG}/ai-summary`, { params })
})

it('reads, writes and tests the email provider of the organization', async () => {
  const api = organizationEmailProviderApi('org-1')
  const request = {
    provider_type: 'sendgrid' as const,
    from_address: 'a@b.test',
    secret: 's',
  }
  client.GET.mockResolvedValueOnce(
    respond({
      configured: false,
      source: 'instance',
      effective_from_address: '',
      provider_type: null,
      settings: null,
      has_credential: false,
      from_address: null,
      from_name: null,
      reply_to: null,
      is_healthy: null,
    })
  )
  await expect(api.get()).resolves.toMatchObject({
    configured: false,
    settings: undefined,
    is_healthy: undefined,
  })
  await api.save(request)
  await api.test(request)
  await api.remove()
  const base = `${ORG}/email-provider`
  expect(client.GET).toHaveBeenCalledWith(base, { params })
  expect(client.PUT).toHaveBeenCalledWith(base, { params, body: request })
  expect(client.POST).toHaveBeenCalledWith(`${base}/test`, {
    params,
    body: request,
  })
  expect(client.DELETE).toHaveBeenCalledWith(base, { params })
})

describe('freshness', () => {
  const api = organizationFreshnessSettingsApi('org-1')
  const values = { interval_seconds: 3600, reversibility_enabled: false }

  it('reads and writes the settings', async () => {
    client.GET.mockResolvedValueOnce(
      respond({ source: 'organization', values, instance_defaults: values })
    )
    await expect(api.getSettings()).resolves.toEqual({
      source: 'organization',
      ...values,
      defaults: values,
    })
    await api.updateSettings(values)
    await api.resetSettings()
    const base = `${ORG}/freshness`
    expect(client.GET).toHaveBeenCalledWith(base, { params })
    expect(client.PUT).toHaveBeenCalledWith(base, { params, body: values })
    expect(client.DELETE).toHaveBeenCalledWith(base, { params })
  })

  it('preserves and sends optional team and project targets on rules (#1999, #2002)', async () => {
    const rule = {
      resource_types: ['artifact' as const],
      mediums: [],
      threshold_days: 90,
      enabled: true,
    }
    client.GET.mockResolvedValueOnce(
      respond({
        rules: [
          {
            id: 'r',
            team_id: 'team-1',
            team_name: 'Platform',
            project_id: 'proj-1',
            project_name: 'Core API',
            ...rule,
          },
        ],
      })
    )
    await expect(api.getRules()).resolves.toEqual({
      rules: [
        {
          id: 'r',
          team_id: 'team-1',
          team_name: 'Platform',
          project_id: 'proj-1',
          project_name: 'Core API',
          ...rule,
        },
      ],
      organization_rules: [],
    })
    await api.createRule({ ...rule, team_id: 'team-1', project_id: 'proj-1' })
    await api.updateRule('r', { ...rule, team_id: null, project_id: null })
    await api.deleteRule('r')
    const base = `${ORG}/freshness/rules`
    const one = { params: { path: { ...path, rule_id: 'r' } } }
    expect(client.POST).toHaveBeenCalledWith(base, {
      params,
      body: { ...rule, team_id: 'team-1', project_id: 'proj-1' },
    })
    expect(client.PUT).toHaveBeenCalledWith(`${base}/{rule_id}`, {
      ...one,
      body: { ...rule, team_id: null, project_id: null },
    })
    expect(client.DELETE).toHaveBeenCalledWith(`${base}/{rule_id}`, one)
  })
})

describe('organizationOverridePolicyService', () => {
  const policy = {
    model_providers: true,
    search: true,
    ai_summary: true,
    email: true,
    github: true,
    freshness: true,
  }

  it('changes one group of the policy that is stored now', async () => {
    client.GET.mockResolvedValueOnce(respond({ ...policy, email: false }))
    await organizationOverridePolicyService.setGroup('org-1', 'search', false)
    expect(client.PUT).toHaveBeenCalledWith(`${ORG}/overrides`, {
      params,
      body: { ...policy, email: false, search: false },
    })
  })

  it('writes nothing when the policy cannot be read', async () => {
    client.GET.mockResolvedValueOnce(failure)
    await expect(
      organizationOverridePolicyService.setGroup('org-1', 'search', false)
    ).rejects.toThrow('broken')
    expect(client.PUT).not.toHaveBeenCalled()
  })
})
