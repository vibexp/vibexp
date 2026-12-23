import type { Mock } from 'vitest'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { generatedClient } from '@/lib/apiClientGenerated'
import { organizationInvitationService } from '@/services/organizationInvitationService'

import { ORG_ID } from './fixtures'

vi.mock('@/lib/apiClientGenerated', () => ({
  generatedClient: { GET: vi.fn(), POST: vi.fn(), DELETE: vi.fn() },
  unwrap: vi.fn(async (p: Promise<{ data: unknown }>) => (await p).data),
}))

const client = generatedClient as unknown as Record<string, Mock>
const ok = (data: unknown) => Promise.resolve({ data })
const LIST_PATH = '/api/v1/organizations/{organization_id}/invitations'
const ONE_PATH =
  '/api/v1/organizations/{organization_id}/invitations/{invitation_id}'
const path = { organization_id: ORG_ID, invitation_id: 'inv-1' }

beforeEach(() => {
  vi.clearAllMocks()
})

describe('organizationInvitationService', () => {
  it('lists a page of invitations', async () => {
    client.GET.mockReturnValue(ok({ invitations: [] }))
    await organizationInvitationService.list(ORG_ID, 2, 20)
    expect(client.GET).toHaveBeenCalledWith(LIST_PATH, {
      params: {
        path: { organization_id: ORG_ID },
        query: { page: 2, limit: 20 },
      },
    })
  })

  it('creates invitations with the request body', async () => {
    const body = {
      emails: ['a@example.com'],
      role: 'member' as const,
      team_assignments: [{ team_id: 'team-1', role: 'admin' as const }],
    }
    client.POST.mockReturnValue(ok({ invitations: [], already_invited: [] }))
    await organizationInvitationService.create(ORG_ID, body)
    expect(client.POST).toHaveBeenCalledWith(LIST_PATH, {
      params: { path: { organization_id: ORG_ID } },
      body,
    })
  })

  it('resends one invitation', async () => {
    client.POST.mockReturnValue(ok({ id: 'inv-1' }))
    await organizationInvitationService.resend(ORG_ID, 'inv-1')
    expect(client.POST).toHaveBeenCalledWith(`${ONE_PATH}/resend`, {
      params: { path },
    })
  })

  it('revokes one invitation', async () => {
    client.DELETE.mockReturnValue(ok(undefined))
    await organizationInvitationService.revoke(ORG_ID, 'inv-1')
    expect(client.DELETE).toHaveBeenCalledWith(ONE_PATH, { params: { path } })
  })
})
