import { generatedClient } from '@/lib/apiClientGenerated'

import { teamService } from '../teamService'

vi.mock('@/lib/apiClientGenerated', async importOriginal => ({
  ...(await importOriginal<typeof import('@/lib/apiClientGenerated')>()),
  generatedClient: { GET: vi.fn() },
}))

const get = vi.mocked(generatedClient.GET)

/** Answers with `sizes[page - 1]` teams out of `total`. */
function pages(sizes: number[], total: number) {
  get.mockImplementation(((
    _path: string,
    init: { params: { query: { page: number } } }
  ) => {
    const { page } = init.params.query
    const teams = Array.from({ length: sizes.at(page - 1) ?? 0 }, (_, i) => ({
      id: `${String(page)}-${String(i)}`,
    }))
    return Promise.resolve({
      data: { teams, total_count: total },
      response: new Response('{}', { status: 200 }),
    })
  }) as never)
}

describe('teamService.getTeams', () => {
  beforeEach(() => {
    get.mockReset()
  })

  it('reads every page of the organization', async () => {
    pages([100, 100, 5], 205)
    expect(await teamService.getTeams('org-1')).toHaveLength(205)
    expect((get.mock.calls as unknown[][]).map(call => call[1])).toEqual(
      [1, 2, 3].map(page => ({
        params: { query: { page, page_size: 100, organization_id: 'org-1' } },
      }))
    )
  })

  it('stops at an empty page, whatever the total says', async () => {
    pages([100], 205)
    expect(await teamService.getTeams()).toHaveLength(100)
    expect(get).toHaveBeenCalledTimes(2)
  })
})
