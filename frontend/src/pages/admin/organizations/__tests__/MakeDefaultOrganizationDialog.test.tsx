import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import {
  type AdminOrganization,
  adminOrganizationService,
} from '@/services/adminOrganizationService'
import { ApiError } from '@/types/errors'

import { MakeDefaultOrganizationDialog } from '../MakeDefaultOrganizationDialog'

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

vi.mock('@/services/adminOrganizationService', () => ({
  adminOrganizationService: { makeDefault: vi.fn() },
}))

const mockService = vi.mocked(adminOrganizationService)

const org: AdminOrganization = {
  id: 'org-acme',
  name: 'Acme Corp',
  slug: 'acme',
  status: 'active',
  purge_after: null,
  is_default: false,
  owners: [],
  pending_owner_invitations: [],
  usage: {
    members: 0,
    teams: 0,
    projects: 0,
    resources: 0,
    attachment_bytes: 0,
  },
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
}

function renderDialog() {
  const onOpenChange = vi.fn()
  const onChanged = vi.fn()
  render(
    <MakeDefaultOrganizationDialog
      organization={org}
      onOpenChange={onOpenChange}
      onChanged={onChanged}
    />
  )
  return { onOpenChange, onChanged }
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('MakeDefaultOrganizationDialog', () => {
  it('says only the flag moves and that the former default becomes suspendable and deletable', () => {
    renderDialog()
    expect(
      screen.getByRole('heading', {
        name: 'Make "Acme Corp" the default organization?',
      })
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        /only the default flag moves: members, teams and settings stay where they are/i
      )
    ).toBeInTheDocument()
    expect(screen.getByText(/the current default can\./i)).toBeInTheDocument()
  })

  it('makes the organization the default and closes', async () => {
    const user = userEvent.setup()
    mockService.makeDefault.mockResolvedValue({ ...org, is_default: true })
    const { onOpenChange, onChanged } = renderDialog()

    await user.click(screen.getByRole('button', { name: 'Make default' }))

    expect(mockService.makeDefault).toHaveBeenCalledWith('org-acme')
    expect(onChanged).toHaveBeenCalledWith({ ...org, is_default: true })
    expect(onOpenChange).toHaveBeenCalledWith(false)
    expect(toast.success).toHaveBeenCalledWith(
      '"Acme Corp" is now the default organization'
    )
  })

  it.each([
    'The organization is suspended.',
    'The organization is scheduled for deletion.',
    'The organization has no active owner.',
  ])(
    'shows the server message of a 409 (%s) in the dialog and changes nothing',
    async detail => {
      const user = userEvent.setup()
      mockService.makeDefault.mockRejectedValue(
        new ApiError({
          type: 'about:blank',
          title: 'Conflict',
          status: 409,
          detail,
          code: 'RESOURCE_CONFLICT',
          request_id: 'r1',
          timestamp: '2026-12-29T00:00:00Z',
          instance: '/api/v1/admin/organizations/org-acme/default',
        })
      )
      const { onOpenChange, onChanged } = renderDialog()

      await user.click(screen.getByRole('button', { name: 'Make default' }))

      expect(await screen.findByRole('alert')).toHaveTextContent(detail)
      expect(onChanged).not.toHaveBeenCalled()
      expect(onOpenChange).not.toHaveBeenCalledWith(false)
      expect(toast.success).not.toHaveBeenCalled()
    }
  )

  it('cancels without calling the server', async () => {
    const user = userEvent.setup()
    const { onOpenChange } = renderDialog()

    await user.click(screen.getByRole('button', { name: 'Cancel' }))

    expect(mockService.makeDefault).not.toHaveBeenCalled()
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })
})
