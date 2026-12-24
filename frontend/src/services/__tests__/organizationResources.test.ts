import { beforeEach, describe, expect, it, vi } from 'vitest'

import {
  organizationGitHubConnectionApi,
  teamGitHubConnectionApi,
} from '../githubConnectionApi'
import { organizationStatusApi, teamStatusApi } from '../statusApi'
import { organizationTypeApi, teamTypeApi } from '../typeApi'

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
const ORG = '/api/v1/organizations/{organization_id}/settings'
const path = { organization_id: 'org-1' }
const params = { path }
const team = { path: { team_id: 'team-1' } }

beforeEach(() => {
  vi.clearAllMocks()
  for (const method of Object.values(client)) {
    method.mockResolvedValue({
      data: { statuses: ['s'], types: ['t'] },
      response: ok,
    })
  }
})

describe('statuses', () => {
  const request = { resource_type: 'prompt' as const, slug: 's', name: 'S' }

  it('uses the organization’s paths', async () => {
    const api = organizationStatusApi('org-1')
    await expect(api.list('prompt')).resolves.toEqual(['s'])
    await api.create(request)
    await api.rename('id-1', 'New')
    await api.remove('id-1')

    const one = { params: { path: { ...path, id: 'id-1' } } }
    expect(client.GET).toHaveBeenCalledWith(`${ORG}/statuses`, {
      params: { path, query: { resource_type: 'prompt' } },
    })
    expect(client.POST).toHaveBeenCalledWith(`${ORG}/statuses`, {
      params,
      body: request,
    })
    expect(client.PATCH).toHaveBeenCalledWith(`${ORG}/statuses/{id}`, {
      ...one,
      body: { name: 'New' },
    })
    expect(client.DELETE).toHaveBeenCalledWith(`${ORG}/statuses/{id}`, one)
  })

  it('leaves a team on its own paths', async () => {
    await teamStatusApi('team-1').create(request)
    expect(client.POST).toHaveBeenCalledWith('/api/v1/{team_id}/statuses', {
      params: team,
      body: request,
    })
  })
})

describe('types', () => {
  const request = { resource_type: 'artifacts', slug: 't', name: 'T' }

  it('uses the organization’s paths', async () => {
    const api = organizationTypeApi('org-1')
    await expect(api.list('artifacts')).resolves.toEqual(['t'])
    await api.create(request)
    await api.remove('id-1')

    expect(client.GET).toHaveBeenCalledWith(`${ORG}/types`, {
      params: { path, query: { resource_type: 'artifacts' } },
    })
    expect(client.POST).toHaveBeenCalledWith(`${ORG}/types`, {
      params,
      body: request,
    })
    expect(client.DELETE).toHaveBeenCalledWith(`${ORG}/types/{id}`, {
      params: { path: { ...path, id: 'id-1' } },
    })
  })

  it('leaves a team on its own paths', async () => {
    await teamTypeApi('team-1').create(request)
    expect(client.POST).toHaveBeenCalledWith('/api/v1/{team_id}/types', {
      params: team,
      body: request,
    })
  })
})

describe('GitHub', () => {
  const app = {
    app_id: '1',
    app_slug: 'a',
    client_id: 'c',
    client_secret: 's',
    private_key: 'k',
  }
  const callback = { installation_id: 5, state: 'st', code: 'co' }

  it('uses the organization’s paths', async () => {
    const api = organizationGitHubConnectionApi('org-1')
    await api.getStatus()
    await api.getInstallUrl()
    await api.getApp()
    await api.handleCallback(callback)
    await api.createApp(app)
    await api.validateApp()
    await api.rotateWebhookToken()
    await api.updateApp({ app_slug: 'b' })
    await api.disconnect()
    await api.removeApp()

    const base = `${ORG}/integrations/github`
    expect(client.GET.mock.calls).toEqual([
      [`${base}/status`, { params }],
      [`${base}/install-url`, { params }],
      [`${base}/app`, { params }],
    ])
    expect(client.POST.mock.calls).toEqual([
      [`${base}/callback`, { params, body: callback }],
      [`${base}/app`, { params, body: app }],
      [`${base}/app/validate`, { params }],
      [`${base}/app/rotate-webhook-token`, { params }],
    ])
    expect(client.PUT.mock.calls).toEqual([
      [`${base}/app`, { params, body: { app_slug: 'b' } }],
    ])
    expect(client.DELETE.mock.calls).toEqual([
      [`${base}/disconnect`, { params }],
      [`${base}/app`, { params }],
    ])
  })

  it('leaves a team on its own paths', async () => {
    const api = teamGitHubConnectionApi('team-1')
    await api.disconnect()
    await api.removeApp()
    expect(client.DELETE.mock.calls).toEqual([
      ['/api/v1/{team_id}/integrations/github/disconnect', { params: team }],
      ['/api/v1/{team_id}/settings/github-app', { params: team }],
    ])
  })
})
