import { ApiError } from '../../types/errors'

const mockGeneratedClient = vi.hoisted(() => ({ POST: vi.fn() }))

vi.mock('../../lib/apiClientGenerated', async () => {
  const actual = await vi.importActual<
    typeof import('../../lib/apiClientGenerated')
  >('../../lib/apiClientGenerated')
  return { ...actual, generatedClient: mockGeneratedClient }
})

import { teamService } from '../teamService'

describe('TeamService.addMembers (#1816)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('POSTs the ids and the role to the team members endpoint', async () => {
    const members = [{ user_id: 'u-1' }, { user_id: 'u-2' }]
    mockGeneratedClient.POST.mockResolvedValue({
      data: { members },
      response: { ok: true, status: 201, statusText: 'Created' } as Response,
    })

    const result = await teamService.addMembers(
      'team-1',
      ['u-1', 'u-2'],
      'admin'
    )

    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/teams/{id}/members',
      {
        params: { path: { id: 'team-1' } },
        body: { user_ids: ['u-1', 'u-2'], role: 'admin' },
      }
    )
    expect(result).toEqual(members)
  })

  it('throws the server detail as an ApiError', async () => {
    mockGeneratedClient.POST.mockResolvedValue({
      error: {
        type: 'about:blank',
        title: 'Conflict',
        status: 409,
        code: 'RESOURCE_EXISTS',
        detail: 'Already a member',
        request_id: 'r',
        timestamp: '2026-12-23T00:00:00Z',
      },
      response: { ok: false, status: 409, statusText: 'Conflict' } as Response,
    })

    const call = teamService.addMembers('team-1', ['u-1'], 'member')
    await expect(call).rejects.toBeInstanceOf(ApiError)
    await expect(call).rejects.toThrow('Already a member')
  })
})
