import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import type { Mock } from 'vitest'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import {
  generatedClient,
  longRunningClient,
  unwrapWithResponse,
} from '@/lib/apiClientGenerated'

import { OrganizationAudit } from '../OrganizationAudit'
import { member, memberList, ORG_ID, organization } from './fixtures'

vi.mock('@/lib/apiClientGenerated', () => ({
  generatedClient: { GET: vi.fn() },
  longRunningClient: { GET: vi.fn() },
  unwrap: vi.fn(async (p: Promise<{ data: unknown }>) => (await p).data),
  unwrapWithResponse: vi.fn(),
}))
vi.mock('@/contexts/useAuth', () => ({ useAuth: () => ({ user: null }) }))
vi.mock('@/utils/downloadBlob', () => ({ downloadBlob: vi.fn() }))

const AUDIT = '/api/v1/organizations/{organization_id}/audit-events'
const MEMBERS = '/api/v1/organizations/{organization_id}/members'
const TEAMS = '/api/v1/organizations/{organization_id}/teams'

const get = generatedClient.GET as unknown as Mock
const event = {
  id: 'event-1',
  created_at: new Date().toISOString(),
  actor_user_id: 'user-ada',
  actor_email: 'ada@example.com',
  actor_name: 'Ada',
  actor_type: 'user',
  organization_id: ORG_ID,
  team_id: 't-1',
  team_name: 'Platform',
  project_id: null,
  project_name: null,
  operation: 'prompt.update',
  resource_type: 'prompt',
  resource_id: 'r-1',
  resource_name: 'Release notes',
  source: 'web',
  assistant_name: null,
  api_key_id: null,
  api_key_name: null,
  outcome: 'success',
  ip: null,
  user_agent: null,
  request_id: null,
  metadata: {},
}
const auditCalls = () =>
  get.mock.calls
    .filter(([path]) => path === AUDIT)
    .map(([, init]) => init.params)

function renderPage(permissions: Parameters<typeof organization>[0]) {
  render(
    <MemoryRouter initialEntries={['/organization/audit']}>
      <OrganizationAudit organization={organization(permissions)} />
    </MemoryRouter>
  )
}

beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn()
})

beforeEach(() => {
  vi.clearAllMocks()
  get.mockImplementation((path: string) =>
    Promise.resolve({
      data:
        path === AUDIT
          ? { items: [event], next_cursor: null }
          : path === MEMBERS
            ? memberList([member()])
            : { teams: [{ id: 't-1', name: 'Platform' }], total_pages: 1 },
    })
  )
})

describe('OrganizationAudit', () => {
  it('lists and filters the events of its organization', async () => {
    const user = userEvent.setup()
    renderPage({ permissions: ['org.audit.read', 'org.team.manage'] })

    expect(
      (await screen.findAllByText('Release notes')).length
    ).toBeGreaterThan(0)
    expect(auditCalls()[0].path).toEqual({ organization_id: ORG_ID })

    await user.click(screen.getByRole('combobox', { name: 'Filter by member' }))
    await user.click(await screen.findByRole('option', { name: /Ada/ }))
    await user.click(screen.getByRole('combobox', { name: 'Filter by team' }))
    await user.click(await screen.findByRole('option', { name: /Platform/ }))

    await waitFor(() => {
      expect(auditCalls().at(-1)).toMatchObject({
        path: { organization_id: ORG_ID },
        query: { actor_user_id: 'user-ada', team_id: 't-1' },
      })
    })
  })

  it('offers nothing that belongs to the instance', async () => {
    renderPage({ permissions: ['org.audit.read'] })
    await screen.findAllByText('Release notes')

    expect(
      screen.queryByRole('link', { name: 'Audit settings' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('combobox', { name: 'Filter by project' })
    ).not.toBeInTheDocument()
    // The team list needs a permission of its own.
    expect(
      screen.queryByRole('combobox', { name: 'Filter by team' })
    ).not.toBeInTheDocument()
    expect(get.mock.calls.some(([path]) => path === TEAMS)).toBe(false)
  })

  it('offers only operations an organization\u2019s log can contain', async () => {
    const user = userEvent.setup()
    renderPage({ permissions: ['org.audit.read'] })
    await screen.findAllByText('Release notes')

    await user.click(
      screen.getByRole('combobox', { name: 'Filter by operation' })
    )

    for (const offered of ['Prompt created', 'API key created']) {
      expect(screen.getByRole('option', { name: offered })).toBeInTheDocument()
    }
    for (const instanceOnly of ['Signed in', 'User deleted']) {
      expect(
        screen.queryByRole('option', { name: instanceOnly })
      ).not.toBeInTheDocument()
    }
    expect(screen.queryByText('Instance')).not.toBeInTheDocument()
  })

  it('exports the organization\u2019s events', async () => {
    const user = userEvent.setup()
    ;(unwrapWithResponse as Mock).mockResolvedValue({
      data: new Blob(['id']),
      response: new Response(null),
    })
    renderPage({ permissions: ['org.audit.read'] })
    await screen.findAllByText('Release notes')

    await user.click(screen.getByRole('button', { name: /export/i }))

    await waitFor(() => {
      expect(longRunningClient.GET).toHaveBeenCalledWith(
        `${AUDIT}/export`,
        expect.objectContaining({
          params: expect.objectContaining({
            path: { organization_id: ORG_ID },
          }),
        })
      )
    })
  })
})
