/**
 * AdminService — the wire contract for the instance-admin pages.
 *
 * A param dropped on the way to the client is invisible in a page test that
 * mocks the service. These assertions are about exactly what reaches
 * `generatedClient`.
 */
import type { AdminUserDetail } from '../../src/services/adminService'

// Mock the generated client; `unwrap` stays real so these exercise the same
// success/error resolution production uses.
const mockGeneratedClient = vi.hoisted(() => ({
  GET: vi.fn(),
  POST: vi.fn(),
  PATCH: vi.fn(),
  PUT: vi.fn(),
  DELETE: vi.fn(),
}))

vi.mock('../../src/lib/apiClientGenerated', async () => {
  const actual = await vi.importActual<
    typeof import('../../src/lib/apiClientGenerated')
  >('../../src/lib/apiClientGenerated')
  return {
    ...actual,
    generatedClient: mockGeneratedClient,
  }
})

import { adminService, toCsvExport } from '../../src/services/adminService'

const okResponse = { ok: true, status: 200, statusText: 'OK' } as Response
const success = <T>(data: T) => Promise.resolve({ data, response: okResponse })

beforeEach(() => {
  vi.clearAllMocks()
})

describe('saved filter presets (#1148)', () => {
  const presets = {
    list: 'audit' as const,
    presets: [{ id: 'p1', name: 'Dormant', query: { kind: 'shared' } }],
    version: 3,
  }

  it('getSavedFilters sends the list as a path param', async () => {
    mockGeneratedClient.GET.mockReturnValue(success(presets))

    await expect(adminService.getSavedFilters('audit')).resolves.toEqual(
      presets
    )
    expect(mockGeneratedClient.GET).toHaveBeenCalledWith(
      '/api/v1/admin/saved-filters/{list}',
      { params: { path: { list: 'audit' } } }
    )
  })

  it('replaceSavedFilters PUTs the whole list with the version', async () => {
    mockGeneratedClient.PUT.mockReturnValue(success(presets))
    const body = {
      presets: [{ name: 'Dormant', query: { kind: 'shared' } }],
      version: 2,
    }

    await expect(
      adminService.replaceSavedFilters('audit', body)
    ).resolves.toEqual(presets)
    expect(mockGeneratedClient.PUT).toHaveBeenCalledWith(
      '/api/v1/admin/saved-filters/{list}',
      { params: { path: { list: 'audit' } }, body }
    )
  })

  it('replaceSavedFilters surfaces a stale version as a 409 ApiError', async () => {
    mockGeneratedClient.PUT.mockReturnValue(
      Promise.resolve({
        error: {
          type: 'about:blank',
          title: 'Conflict',
          status: 409,
          detail: 'version is stale',
          code: 'CONFLICT',
          request_id: 'r1',
          timestamp: '2026-01-01T00:00:00Z',
        },
        response: {
          ok: false,
          status: 409,
          statusText: 'Conflict',
        } as Response,
      })
    )

    await expect(
      adminService.replaceSavedFilters('audit', { presets: [], version: 1 })
    ).rejects.toMatchObject({ status: 409 })
  })
})

const activeUser: AdminUserDetail = {
  id: 'u1',
  email: 'ada@example.com',
  name: 'Ada',
  idp_provider: 'google',
  status: 'active',
  created_at: '2026-01-01T00:00:00Z',
  organizations: [],
  sign_in_methods: ['google'],
  has_password: false,
  password_disabled: false,
  pending_setup: false,
}

describe('the user mutations', () => {
  it('creates a user, omitting an unset provider', async () => {
    mockGeneratedClient.POST.mockReturnValue(success(activeUser))

    await adminService.createUser({ email: 'ada@example.com', name: 'Ada' })

    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/admin/users',
      { body: { email: 'ada@example.com', name: 'Ada' } }
    )
  })

  it('updates the name via PATCH', async () => {
    mockGeneratedClient.PATCH.mockReturnValue(
      success({ ...activeUser, name: 'Ada L' })
    )

    const result = await adminService.updateUser('u1', { name: 'Ada L' })

    expect(mockGeneratedClient.PATCH).toHaveBeenCalledWith(
      '/api/v1/admin/users/{id}',
      { params: { path: { id: 'u1' } }, body: { name: 'Ada L' } }
    )
    expect(result.name).toBe('Ada L')
  })

  it('suspends and reactivates through their own endpoints', async () => {
    mockGeneratedClient.POST.mockReturnValue(
      success({ ...activeUser, status: 'suspended' })
    )
    const suspended = await adminService.suspendUser('u1')
    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/admin/users/{id}/suspend',
      { params: { path: { id: 'u1' } } }
    )
    expect(suspended.status).toBe('suspended')

    mockGeneratedClient.POST.mockReturnValue(success(activeUser))
    await adminService.reactivateUser('u1')
    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/admin/users/{id}/reactivate',
      { params: { path: { id: 'u1' } } }
    )
  })
})

describe('deleteUser', () => {
  const noContent = {
    ok: true,
    status: 204,
    statusText: 'No Content',
  } as Response

  it('resolves on a successful delete', async () => {
    mockGeneratedClient.DELETE.mockReturnValue(
      Promise.resolve({ data: undefined, response: noContent })
    )

    await expect(adminService.deleteUser('u1')).resolves.toBeUndefined()
    expect(mockGeneratedClient.DELETE).toHaveBeenCalledWith(
      '/api/v1/admin/users/{id}',
      { params: { path: { id: 'u1' } } }
    )
  })

  it('throws a refusal as a 409 ApiError that carries the reason', async () => {
    // Every refusal is a problem document (#1783): there is no list of teams
    // any more, the shared teams the user owns pass to an owner instead.
    mockGeneratedClient.DELETE.mockReturnValue(
      Promise.resolve({
        error: {
          type: 'about:blank',
          title: 'Resource Conflict',
          status: 409,
          detail: 'an instance admin cannot delete their own account',
          code: 'RESOURCE_CONFLICT',
          request_id: 'r1',
          timestamp: '2026-07-25T00:00:00Z',
        },
        response: {
          ok: false,
          status: 409,
          statusText: 'Conflict',
        } as Response,
      })
    )

    await expect(adminService.deleteUser('u1')).rejects.toMatchObject({
      status: 409,
      message: 'an instance admin cannot delete their own account',
    })
  })

  it('throws for a non-409 failure, like any other call', async () => {
    mockGeneratedClient.DELETE.mockReturnValue(
      Promise.resolve({
        error: {
          type: 'about:blank',
          title: 'Not Found',
          status: 404,
          detail: 'user not found',
          code: 'NOT_FOUND',
          request_id: 'r1',
          timestamp: '2026-07-25T00:00:00Z',
        },
        response: {
          ok: false,
          status: 404,
          statusText: 'Not Found',
        } as Response,
      })
    )

    await expect(adminService.deleteUser('missing')).rejects.toThrow(
      'user not found'
    )
  })

  it('looks up a user by exact email via POST /api/v1/admin/users/lookup', async () => {
    mockGeneratedClient.POST.mockReturnValue(success(activeUser))

    await expect(adminService.lookupUser('ada@example.com')).resolves.toEqual(
      activeUser
    )
    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/admin/users/lookup',
      { body: { email: 'ada@example.com' } }
    )
  })

  it('surfaces a 404 from lookupUser as an ApiError', async () => {
    mockGeneratedClient.POST.mockReturnValue(
      Promise.resolve({
        error: {
          type: 'about:blank',
          title: 'Not Found',
          status: 404,
          detail: 'Account not found',
          code: 'RESOURCE_NOT_FOUND',
          request_id: 'r1',
          timestamp: '2026-07-25T00:00:00Z',
        },
        response: {
          ok: false,
          status: 404,
          statusText: 'Not Found',
        } as Response,
      })
    )

    await expect(
      adminService.lookupUser('nobody@example.com')
    ).rejects.toMatchObject({ status: 404 })
  })
})

describe('the other admin reads', () => {
  it('gets a user by id as a path param', async () => {
    mockGeneratedClient.GET.mockReturnValue(
      success({
        id: 'u1',
        email: 'a@example.com',
        name: 'Ada',
        status: 'active',
        created_at: '2026-01-01T00:00:00Z',
        memberships: [],
      })
    )

    await adminService.getUser('u1')

    expect(mockGeneratedClient.GET).toHaveBeenCalledWith(
      '/api/v1/admin/users/{id}',
      { params: { path: { id: 'u1' } } }
    )
  })
})

describe('toCsvExport', () => {
  const csv = new Blob(['id,email\r\n'], { type: 'text/csv' })
  const response = (headers: Record<string, string>) =>
    ({ headers: new Headers(headers) }) as Response

  it('reads the name, the total and the cut-off from the headers', () => {
    expect(
      toCsvExport(
        csv,
        response({
          'Content-Disposition':
            'attachment; filename="admin-audit-20260925.csv"',
          'X-Export-Total-Count': '73210',
          'X-Export-Truncated': 'true',
        }),
        'audit'
      )
    ).toEqual({
      blob: csv,
      filename: 'admin-audit-20260925.csv',
      totalCount: 73210,
      truncated: true,
    })
  })

  it('falls back to a dated name without Content-Disposition', () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 8, 5, 12))
    try {
      expect(toCsvExport(csv, response({}), 'audit')).toMatchObject({
        filename: 'admin-audit-20260905.csv',
        totalCount: 0,
        truncated: false,
      })
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('instance email settings (#1191)', () => {
  const settings = {
    configured: false,
    provider_type: null,
    has_credential: false,
    is_healthy: null,
  }
  const body = {
    provider_type: 'smtp' as const,
    from_address: 'noreply@acme.test',
    settings: { smtp: { host: 'mailpit', port: '1025' } },
    secret: 'pw',
  }
  const noContent = {
    ok: true,
    status: 204,
    statusText: 'No Content',
  } as Response

  it('getInstanceEmailSettings reads the settings', async () => {
    mockGeneratedClient.GET.mockReturnValue(success(settings))

    await expect(adminService.getInstanceEmailSettings()).resolves.toEqual(
      settings
    )
    expect(mockGeneratedClient.GET).toHaveBeenCalledWith(
      '/api/v1/admin/settings/email'
    )
  })

  it('upsertInstanceEmailSettings PUTs the body', async () => {
    mockGeneratedClient.PUT.mockReturnValue(success(settings))

    await adminService.upsertInstanceEmailSettings(body)

    expect(mockGeneratedClient.PUT).toHaveBeenCalledWith(
      '/api/v1/admin/settings/email',
      { body }
    )
  })

  it('deleteInstanceEmailSettings DELETEs and resolves on 204', async () => {
    mockGeneratedClient.DELETE.mockReturnValue(
      Promise.resolve({ data: undefined, response: noContent })
    )

    await expect(
      adminService.deleteInstanceEmailSettings()
    ).resolves.toBeUndefined()
    expect(mockGeneratedClient.DELETE).toHaveBeenCalledWith(
      '/api/v1/admin/settings/email'
    )
  })

  it('deleteInstanceEmailSettings surfaces "nothing configured" as a 409 ApiError', async () => {
    mockGeneratedClient.DELETE.mockReturnValue(
      Promise.resolve({
        error: {
          type: 'about:blank',
          title: 'Conflict',
          status: 409,
          detail: 'No instance email provider is configured',
          code: 'INSTANCE_EMAIL_PROVIDER_NOT_CONFIGURED',
          request_id: 'r1',
          timestamp: '2026-01-01T00:00:00Z',
        },
        response: {
          ok: false,
          status: 409,
          statusText: 'Conflict',
        } as Response,
      })
    )

    await expect(
      adminService.deleteInstanceEmailSettings()
    ).rejects.toMatchObject({
      status: 409,
      code: 'INSTANCE_EMAIL_PROVIDER_NOT_CONFIGURED',
    })
  })

  it('testInstanceEmailSettings sends no body to test the stored configuration', async () => {
    mockGeneratedClient.POST.mockReturnValue(
      success({
        is_valid: true,
        message: 'sent',
        recipient: 'a@acme.test',
        details: {},
      })
    )

    await adminService.testInstanceEmailSettings()

    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/admin/settings/email/test',
      {}
    )
  })

  it('testInstanceEmailSettings sends a candidate configuration as the body', async () => {
    mockGeneratedClient.POST.mockReturnValue(
      success({
        is_valid: false,
        message: 'failed',
        recipient: 'a@acme.test',
        details: {},
      })
    )

    await expect(
      adminService.testInstanceEmailSettings(body)
    ).resolves.toMatchObject({ is_valid: false })
    expect(mockGeneratedClient.POST).toHaveBeenCalledWith(
      '/api/v1/admin/settings/email/test',
      { body }
    )
  })

  it('listInstanceEmailSettingsAudit forwards the cursor and limit', async () => {
    const page = { entries: [], next_cursor: null }
    mockGeneratedClient.GET.mockReturnValue(success(page))

    await expect(
      adminService.listInstanceEmailSettingsAudit({ cursor: 'c1', limit: 20 })
    ).resolves.toEqual(page)
    expect(mockGeneratedClient.GET).toHaveBeenCalledWith(
      '/api/v1/admin/settings/email/audit',
      { params: { query: { cursor: 'c1', limit: 20 } } }
    )
  })
})
