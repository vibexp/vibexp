import { beforeEach, describe, expect, it, vi } from 'vitest'

const mockGeneratedClient = vi.hoisted(() => ({
  GET: vi.fn(),
  POST: vi.fn(),
  PATCH: vi.fn(),
  DELETE: vi.fn(),
}))

vi.mock('@/lib/apiClientGenerated', () => ({
  generatedClient: mockGeneratedClient,
  unwrap: async <T>(promise: Promise<{ data?: T; error?: unknown }>) => {
    const res = await promise
    if (res.error) throw new Error('mock error')
    return res.data
  },
}))

import { adminOrganizationService } from '../adminOrganizationService'

const ok = <T>(data: T) => Promise.resolve({ data })

beforeEach(() => {
  vi.clearAllMocks()
})

describe('adminOrganizationService', () => {
  it('lists organizations with pagination params', async () => {
    const payload = {
      organizations: [],
      total_count: 0,
      page: 2,
      per_page: 20,
      total_pages: 1,
    }
    mockGeneratedClient.GET.mockReturnValue(ok(payload))

    await expect(
      adminOrganizationService.listOrganizations({ page: 2, limit: 20 })
    ).resolves.toEqual(payload)
    expect(mockGeneratedClient.GET).toHaveBeenCalledWith(
      '/api/v1/admin/organizations',
      { params: { query: { page: 2, limit: 20 } } }
    )
  })

  it('creates, renames, suspends, reactivates, schedules/cancels deletion, appoints owner, and moves team', async () => {
    mockGeneratedClient.POST.mockReturnValue(ok({ ok: true }))
    mockGeneratedClient.PATCH.mockReturnValue(ok({ ok: true }))
    mockGeneratedClient.DELETE.mockReturnValue(ok({ ok: true }))

    await adminOrganizationService.createOrganization({
      name: 'Acme',
      slug: 'acme',
      owner_email: 'owner@acme.test',
    })
    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/admin/organizations',
      {
        body: { name: 'Acme', slug: 'acme', owner_email: 'owner@acme.test' },
      }
    )

    await adminOrganizationService.updateOrganization('org-1', {
      name: 'Acme Corp',
    })
    expect(mockGeneratedClient.PATCH).toHaveBeenCalledWith(
      '/api/v1/admin/organizations/{organization_id}',
      {
        params: { path: { organization_id: 'org-1' } },
        body: { name: 'Acme Corp' },
      }
    )

    await adminOrganizationService.suspendOrganization('org-1')
    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/admin/organizations/{organization_id}/suspend',
      { params: { path: { organization_id: 'org-1' } } }
    )

    await adminOrganizationService.reactivateOrganization('org-1')
    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/admin/organizations/{organization_id}/reactivate',
      { params: { path: { organization_id: 'org-1' } } }
    )

    await adminOrganizationService.scheduleDeletion('org-1')
    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/admin/organizations/{organization_id}/deletion',
      { params: { path: { organization_id: 'org-1' } } }
    )

    await adminOrganizationService.cancelDeletion('org-1')
    expect(mockGeneratedClient.DELETE).toHaveBeenCalledWith(
      '/api/v1/admin/organizations/{organization_id}/deletion',
      { params: { path: { organization_id: 'org-1' } } }
    )

    await adminOrganizationService.appointOwner('org-1', {
      email: 'new@acme.test',
      demote_current_owners: true,
    })
    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/admin/organizations/{organization_id}/owners',
      {
        params: { path: { organization_id: 'org-1' } },
        body: { email: 'new@acme.test', demote_current_owners: true },
      }
    )

    await adminOrganizationService.moveTeam('org-1', 'team-1', {
      destination_organization_id: 'org-2',
      dry_run: true,
    })
    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/admin/organizations/{organization_id}/teams/{team_id}/move',
      {
        params: { path: { organization_id: 'org-1', team_id: 'team-1' } },
        body: { destination_organization_id: 'org-2', dry_run: true },
      }
    )
  })
})
