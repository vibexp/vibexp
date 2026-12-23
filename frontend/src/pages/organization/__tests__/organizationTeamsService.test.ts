import type { Mock } from 'vitest'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { generatedClient } from '@/lib/apiClientGenerated'

import { organizationTeamsService } from '../organizationTeamsService'
import { member, ORG_ID } from './fixtures'

vi.mock('@/lib/apiClientGenerated', () => ({
  generatedClient: { GET: vi.fn(), POST: vi.fn() },
  unwrap: vi.fn(async (p: Promise<{ data: unknown }>) => (await p).data),
}))

const client = generatedClient as unknown as Record<string, Mock>
const ok = (data: unknown) => Promise.resolve({ data })

beforeEach(() => {
  vi.clearAllMocks()
})

describe('organizationTeamsService', () => {
  it('lists a page of teams with the search, leaving an empty one out', async () => {
    client.GET.mockReturnValue(ok({ teams: [] }))
    await organizationTeamsService.list(ORG_ID, { page: 2, search: 'plat' })
    await organizationTeamsService.list(ORG_ID, { page: 1, search: '' })
    expect(client.GET).toHaveBeenNthCalledWith(
      1,
      '/api/v1/organizations/{organization_id}/teams',
      {
        params: {
          path: { organization_id: ORG_ID },
          query: { page: 2, limit: 20, search: 'plat' },
        },
      }
    )
    expect(client.GET.mock.calls[1][1].params.query.search).toBeUndefined()
  })

  it('creates a team for another owner', async () => {
    client.POST.mockReturnValue(ok({ id: 't-1' }))
    await organizationTeamsService.create({
      organizationId: ORG_ID,
      name: 'Platform',
      description: 'Core',
      ownerId: 'user-ada',
    })
    expect(client.POST).toHaveBeenCalledWith('/api/v1/teams', {
      body: {
        name: 'Platform',
        description: 'Core',
        organization_id: ORG_ID,
        owner_id: 'user-ada',
      },
    })
  })

  it('leaves the owner out when the caller owns the team', async () => {
    client.POST.mockReturnValue(ok({ id: 't-1' }))
    await organizationTeamsService.create({
      organizationId: ORG_ID,
      name: 'Platform',
      description: '',
    })
    const body = client.POST.mock.calls[0][1].body as Record<string, unknown>
    expect(body).not.toHaveProperty('owner_id')
  })

  it('searches active members for the owner picker', async () => {
    client.GET.mockReturnValue(ok({ members: [member()] }))
    await expect(
      organizationTeamsService.searchMembers(ORG_ID, 'ada')
    ).resolves.toEqual([member()])
    expect(client.GET).toHaveBeenCalledWith(
      '/api/v1/organizations/{organization_id}/members',
      {
        params: {
          path: { organization_id: ORG_ID },
          query: { status: 'active', page: 1, limit: 20, search: 'ada' },
        },
      }
    )
  })
})
