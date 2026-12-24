import { beforeEach, describe, expect, it, vi } from 'vitest'

import { organizationEmbeddingService } from '@/pages/organization/settings/embeddingProviderService'

import {
  organizationModelProviderApi,
  teamModelProviderApi,
} from '../modelProviderApi'

const client = vi.hoisted(() => ({
  GET: vi.fn(),
  POST: vi.fn(),
  PUT: vi.fn(),
  PATCH: vi.fn(),
  DELETE: vi.fn(),
}))
vi.mock('@/lib/apiClientGenerated', async () => ({
  ...(await vi.importActual('@/lib/apiClientGenerated')),
  generatedClient: client,
}))

const ok = { ok: true, status: 200, statusText: 'OK' } as Response
const problem = (status: number, code: string) => ({
  error: {
    type: `https://api.vibexp.io/errors/${code}`,
    title: code,
    status,
    detail: code,
    code,
    request_id: 'req-1',
    timestamp: '2026-12-01T00:00:00Z',
  },
  response: { ok: false, status, statusText: code } as Response,
})

const ORG = '/api/v1/organizations/{organization_id}/settings'
const path = { organization_id: 'org-1' }

beforeEach(() => {
  vi.clearAllMocks()
  for (const method of Object.values(client)) {
    method.mockResolvedValue({ data: {}, response: ok })
  }
})

describe('organizationModelProviderApi', () => {
  const api = organizationModelProviderApi('org-1')
  const connection = {
    provider_type: 'openai_compatible',
    base_url: 'https://api.openai.com/v1',
  }

  it('uses the organization’s paths, and PATCH to update', async () => {
    const created = { ...connection, name: 'P', model: 'm' }
    await api.list()
    await api.create(created)
    await api.update('p-1', { name: 'New' })
    await api.remove('p-1')
    await api.validate({ ...connection, model: 'm' })
    await api.listModels(connection)

    const base = `${ORG}/model-providers`
    expect(client.GET).toHaveBeenCalledWith(base, { params: { path } })
    expect(client.POST.mock.calls).toEqual([
      [base, { params: { path }, body: created }],
      [
        `${base}/validate`,
        { params: { path }, body: { ...connection, model: 'm' } },
      ],
      [`${base}/models`, { params: { path }, body: connection }],
    ])
    const one = { params: { path: { ...path, provider_id: 'p-1' } } }
    expect(client.PATCH).toHaveBeenCalledWith(`${base}/{provider_id}`, {
      ...one,
      body: { name: 'New' },
    })
    expect(client.DELETE).toHaveBeenCalledWith(`${base}/{provider_id}`, one)
  })

  it('leaves a team on its own paths', async () => {
    await teamModelProviderApi('team-1').list()
    expect(client.GET).toHaveBeenCalledWith(
      '/api/v1/{team_id}/settings/model-providers',
      { params: { path: { team_id: 'team-1' } } }
    )
  })
})

describe('organizationEmbeddingService', () => {
  it('reads having no provider as null, and nothing else', async () => {
    client.GET.mockResolvedValueOnce(problem(404, 'PROVIDER_NOT_FOUND'))
    await expect(organizationEmbeddingService.get('org-1')).resolves.toBeNull()

    client.GET.mockResolvedValueOnce(problem(404, 'RESOURCE_NOT_FOUND'))
    await expect(organizationEmbeddingService.get('org-1')).rejects.toThrow(
      'RESOURCE_NOT_FOUND'
    )
  })

  it('starts the switch of all teams with an explicit null', async () => {
    await organizationEmbeddingService.startSwitchOver('org-1', null)
    expect(client.POST).toHaveBeenCalledWith(
      `${ORG}/embedding-provider/switch-over`,
      { params: { path }, body: { team_ids: null } }
    )
  })
})
