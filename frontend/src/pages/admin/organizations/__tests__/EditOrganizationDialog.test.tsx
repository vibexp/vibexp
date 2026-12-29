import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import {
  type AdminOrganization,
  adminOrganizationService,
} from '@/services/adminOrganizationService'
import { ApiError } from '@/types/errors'

import { EditOrganizationDialog } from '../EditOrganizationDialog'

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

vi.mock('@/services/adminOrganizationService', () => ({
  adminOrganizationService: { updateOrganization: vi.fn() },
}))

const mockService = vi.mocked(adminOrganizationService)

const org: AdminOrganization = {
  id: 'org-default',
  name: 'Default Org',
  slug: 'default',
  status: 'active',
  purge_after: null,
  is_default: true,
  owners: [],
  pending_owner_invitations: [],
  usage: {
    members: 1,
    teams: 1,
    projects: 0,
    resources: 0,
    attachment_bytes: 0,
  },
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
}

function conflict(detail: string) {
  return new ApiError({
    type: 'about:blank',
    title: 'Conflict',
    status: 409,
    detail,
    code: 'RESOURCE_CONFLICT',
    request_id: 'r1',
    timestamp: '2026-12-29T00:00:00Z',
    instance: '/api/v1/admin/organizations/org-default',
  })
}

function renderDialog() {
  const onOpenChange = vi.fn()
  const onUpdated = vi.fn()
  render(
    <EditOrganizationDialog
      organization={org}
      onOpenChange={onOpenChange}
      onUpdated={onUpdated}
    />
  )
  return { onOpenChange, onUpdated }
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('EditOrganizationDialog', () => {
  it('prefills name and slug, including on the default organization', () => {
    renderDialog()
    expect(screen.getByLabelText('Name')).toHaveValue('Default Org')
    expect(screen.getByLabelText('Slug')).toHaveValue('default')
  })

  it('sends only the slug when only the slug changed', async () => {
    const user = userEvent.setup()
    mockService.updateOrganization.mockResolvedValue({
      ...org,
      slug: 'main',
    })
    const { onOpenChange, onUpdated } = renderDialog()

    const slug = screen.getByLabelText('Slug')
    await user.clear(slug)
    await user.type(slug, 'main')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(mockService.updateOrganization).toHaveBeenCalledWith('org-default', {
      slug: 'main',
    })
    expect(onUpdated).toHaveBeenCalledWith({ ...org, slug: 'main' })
    expect(onOpenChange).toHaveBeenCalledWith(false)
    expect(toast.success).toHaveBeenCalledWith('Organization updated')
  })

  it('sends both fields when both changed', async () => {
    const user = userEvent.setup()
    mockService.updateOrganization.mockResolvedValue({
      ...org,
      name: 'Main Org',
      slug: 'main',
    })
    renderDialog()

    const name = screen.getByLabelText('Name')
    await user.clear(name)
    await user.type(name, '  Main Org ')
    const slug = screen.getByLabelText('Slug')
    await user.clear(slug)
    await user.type(slug, 'main')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(mockService.updateOrganization).toHaveBeenCalledWith('org-default', {
      name: 'Main Org',
      slug: 'main',
    })
  })

  it('closes without a request when nothing changed', async () => {
    const user = userEvent.setup()
    const { onOpenChange } = renderDialog()

    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(mockService.updateOrganization).not.toHaveBeenCalled()
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('rejects an invalid slug on the slug field without calling the server', async () => {
    const user = userEvent.setup()
    renderDialog()

    const slug = screen.getByLabelText('Slug')
    await user.clear(slug)
    await user.type(slug, 'Not--Valid')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(mockService.updateOrganization).not.toHaveBeenCalled()
    expect(slug).toHaveAttribute('aria-invalid', 'true')
    expect(slug).toHaveAccessibleDescription(
      'Slug must contain lowercase letters, digits and single hyphens between them.'
    )
  })

  it('requires a name', async () => {
    const user = userEvent.setup()
    renderDialog()

    const name = screen.getByLabelText('Name')
    await user.clear(name)
    await user.type(name, '   ')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(mockService.updateOrganization).not.toHaveBeenCalled()
    expect(
      screen.getByText('Organization name is required.')
    ).toBeInTheDocument()
  })

  it('shows a taken slug (409) inline on the slug field and keeps the dialog open', async () => {
    const user = userEvent.setup()
    mockService.updateOrganization.mockRejectedValue(
      conflict('An organization with this slug already exists.')
    )
    const { onOpenChange, onUpdated } = renderDialog()

    const slug = screen.getByLabelText('Slug')
    await user.clear(slug)
    await user.type(slug, 'acme')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(
      await screen.findByText('An organization with this slug already exists.')
    ).toBeInTheDocument()
    expect(slug).toHaveAttribute('aria-invalid', 'true')
    expect(slug).toHaveAccessibleDescription(
      'An organization with this slug already exists.'
    )
    expect(onUpdated).not.toHaveBeenCalled()
    expect(onOpenChange).not.toHaveBeenCalledWith(false)

    // Typing again clears the field error.
    await user.type(slug, 'x')
    expect(slug).toHaveAttribute('aria-invalid', 'false')
  })

  it('shows any other failure above the form', async () => {
    const user = userEvent.setup()
    mockService.updateOrganization.mockRejectedValue(new Error('boom'))
    renderDialog()

    const name = screen.getByLabelText('Name')
    await user.type(name, '!')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('boom')
    expect(screen.getByLabelText('Slug')).toHaveAttribute(
      'aria-invalid',
      'false'
    )
  })
})
