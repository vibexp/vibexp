import type { Mock } from 'vitest'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { generatedClient } from '@/lib/apiClientGenerated'

import { organizationMembersService } from '../organizationMembersService'
import { ORG_ID, team } from './fixtures'

vi.mock('@/lib/apiClientGenerated', () => ({
  generatedClient: {
    GET: vi.fn(),
    POST: vi.fn(),
    PATCH: vi.fn(),
    DELETE: vi.fn(),
  },
  unwrap: vi.fn(async (p: Promise<{ data: unknown }>) => (await p).data),
}))

const client = generatedClient as unknown as Record<string, Mock>
const ok = (data: unknown) => Promise.resolve({ data })
const MEMBER_PATH = '/api/v1/organizations/{organization_id}/members/{user_id}'
const path = { organization_id: ORG_ID, user_id: 'user-ada' }

beforeEach(() => {
  vi.clearAllMocks()
})

describe('organizationMembersService', () => {
  it('lists members, leaving an empty search out', async () => {
    client.GET.mockReturnValue(ok({ members: [] }))
    await organizationMembersService.listMembers(ORG_ID, {
      status: 'removed',
      page: 2,
      limit: 20,
      search: '',
    })
    expect(client.GET).toHaveBeenCalledWith(
      '/api/v1/organizations/{organization_id}/members',
      {
        params: {
          path: { organization_id: ORG_ID },
          query: { status: 'removed', page: 2, limit: 20, search: undefined },
        },
      }
    )
  })

  it('updates a role', async () => {
    client.PATCH.mockReturnValue(ok({}))
    await organizationMembersService.updateRole(ORG_ID, 'user-ada', 'admin')
    expect(client.PATCH).toHaveBeenCalledWith(MEMBER_PATH, {
      params: { path },
      body: { role: 'admin' },
    })
  })

  it('removes a member, with or without a new team owner', async () => {
    client.DELETE.mockReturnValue(ok(undefined))
    await organizationMembersService.removeMember(ORG_ID, 'user-ada')
    expect(client.DELETE).toHaveBeenLastCalledWith(MEMBER_PATH, {
      params: { path, query: undefined },
    })
    await organizationMembersService.removeMember(
      ORG_ID,
      'user-ada',
      'user-grace'
    )
    expect(client.DELETE).toHaveBeenLastCalledWith(MEMBER_PATH, {
      params: { path, query: { new_team_owner_id: 'user-grace' } },
    })
  })

  it('restores a member and transfers a workspace', async () => {
    client.POST.mockReturnValue(ok({}))
    await organizationMembersService.restoreMember(ORG_ID, 'user-ada')
    expect(client.POST).toHaveBeenCalledWith(`${MEMBER_PATH}/restore`, {
      params: { path },
    })
    await organizationMembersService.transferWorkspace(ORG_ID, 'user-ada', {
      name: 'Notes',
    })
    expect(client.POST).toHaveBeenCalledWith(
      `${MEMBER_PATH}/transfer-workspace`,
      {
        params: { path },
        body: { name: 'Notes' },
      }
    )
  })

  it('pages through every team to find the ones a member owns', async () => {
    const other = { user_id: 'user-x', name: 'X', email: 'x@example.com' }
    client.GET.mockReturnValueOnce(
      ok({ teams: [team(), team({ id: 't2', owner: other })], total_pages: 2 })
    ).mockReturnValueOnce(
      ok({ teams: [team({ id: 't3', name: 'Research' })], total_pages: 2 })
    )

    const owned = await organizationMembersService.listOwnedTeams(
      ORG_ID,
      'user-ada'
    )

    expect(owned.map(t => t.id)).toEqual(['team-1', 't3'])
    expect(client.GET).toHaveBeenCalledTimes(2)
    expect(client.GET).toHaveBeenLastCalledWith(
      '/api/v1/organizations/{organization_id}/teams',
      {
        params: {
          path: { organization_id: ORG_ID },
          query: { page: 2, limit: 100 },
        },
      }
    )
  })
})
