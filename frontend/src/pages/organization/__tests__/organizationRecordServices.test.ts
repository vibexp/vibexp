/** What the organization's record pages (#1777) put on the wire. */
const client = vi.hoisted(() => ({ GET: vi.fn(), POST: vi.fn() }))
vi.mock('@/lib/apiClientGenerated', async importActual => ({
  ...(await importActual<typeof import('@/lib/apiClientGenerated')>()),
  generatedClient: client,
}))

import { organizationMemberDetailService as members } from '../members/organizationMemberDetailService'
import { organizationProjectsService as projects } from '../projects/organizationProjectsService'
import { organizationTeamConfigService as config } from '../teams/organizationTeamConfigService'

const ORG = '/api/v1/organizations/{organization_id}'
const range = { from: 'a', to: 'b', granularity: 'week' as const }

beforeEach(() => {
  vi.clearAllMocks()
  const answer = { data: { ok: 1 }, response: { ok: true, status: 200 } }
  client.GET.mockResolvedValue(answer)
  client.POST.mockResolvedValue(answer)
})

describe('a team’s configuration', () => {
  it.each([
    ['getSearch', 'search'],
    ['getAISummary', 'ai-summary'],
    ['getFreshness', 'freshness'],
    ['getArtifactTypes', 'artifact-types'],
    ['getModelProviders', 'model-providers'],
    ['getEmbeddingProviders', 'embedding-providers'],
    ['getEmailProvider', 'email-provider'],
    ['getGitHub', 'github'],
  ] as const)('%s reads %s', async (method, section) => {
    await expect(config[method]('o', 't')).resolves.toEqual({ ok: 1 })
    expect(client.GET).toHaveBeenCalledWith(
      `${ORG}/teams/{team_id}/config/${section}`,
      { params: { path: { organization_id: 'o', team_id: 't' } } }
    )
  })

  it('reads every page of the members', async () => {
    const pageOf = (ids: string[]) => ({
      data: { members: ids.map(user_id => ({ user_id })), total_count: 3 },
      response: { ok: true, status: 200 },
    })
    client.GET.mockResolvedValueOnce(pageOf(['a', 'b'])).mockResolvedValueOnce(
      pageOf(['c'])
    )
    const members = await config.listMembers('t')
    expect(members.map(m => m.user_id)).toEqual(['a', 'b', 'c'])
    expect(client.GET).toHaveBeenCalledTimes(2)
    expect(client.GET).toHaveBeenLastCalledWith('/api/v1/teams/{id}/members', {
      params: { path: { id: 't' }, query: { page: 2, page_size: 100 } },
    })
  })

  it('pages the settings audit', async () => {
    await config.listSettingsAudit('o', 't', { page: 2, limit: 20 })
    expect(client.GET).toHaveBeenCalledWith(
      `${ORG}/teams/{team_id}/config/settings-audit`,
      {
        params: {
          path: { organization_id: 'o', team_id: 't' },
          query: { page: 2, limit: 20 },
        },
      }
    )
  })
})

describe('projects', () => {
  const path = { organization_id: 'o', project_id: 'p' }

  it('lists with the query', async () => {
    await projects.list('o', { page: 2, search: 'x' })
    expect(client.GET).toHaveBeenCalledWith(`${ORG}/projects`, {
      params: {
        path: { organization_id: 'o' },
        query: { page: 2, search: 'x' },
      },
    })
  })

  it('reads one and its configuration', async () => {
    await projects.get('o', 'p')
    expect(client.GET).toHaveBeenCalledWith(`${ORG}/projects/{project_id}`, {
      params: { path },
    })
    await projects.getConfig('o', 'p')
    expect(client.GET).toHaveBeenCalledWith(
      `${ORG}/projects/{project_id}/config`,
      { params: { path } }
    )
  })

  it.each([
    ['getCreationMetrics', 'resource-creation-metrics'],
    ['getAccessMetrics', 'resource-access-metrics'],
  ] as const)('%s sends the range', async (method, last) => {
    await projects[method]('o', 'p', range)
    expect(client.GET).toHaveBeenCalledWith(
      `${ORG}/projects/{project_id}/${last}`,
      { params: { path, query: range } }
    )
  })
})

describe('one member', () => {
  const path = { organization_id: 'o', user_id: 'u' }

  it.each([
    ['get', ''],
    ['getInsights', '/insights'],
  ] as const)('%s reads', async (method, last) => {
    await members[method]('o', 'u')
    expect(client.GET).toHaveBeenCalledWith(`${ORG}/members/{user_id}${last}`, {
      params: { path },
    })
  })

  it.each([
    ['getCreationMetrics', 'resource-creation-metrics'],
    ['getAccessMetrics', 'resource-access-metrics'],
  ] as const)('%s sends the range', async (method, last) => {
    await members[method]('o', 'u', range)
    expect(client.GET).toHaveBeenCalledWith(
      `${ORG}/members/{user_id}/${last}`,
      { params: { path, query: range } }
    )
  })

  it.each([
    ['emailSetupLink', 'setup-link'],
    ['emailResetLink', 'reset-link'],
  ] as const)('%s posts', async (method, last) => {
    await members[method]('o', 'u')
    expect(client.POST).toHaveBeenCalledWith(
      `${ORG}/members/{user_id}/${last}`,
      { params: { path } }
    )
  })
})
