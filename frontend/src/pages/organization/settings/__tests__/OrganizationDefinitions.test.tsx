import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { StatusDefinition } from '@/services/statusService'
import type { Type } from '@/services/typeService'
import { ApiError } from '@/types/errors'

import { organization } from '../../__tests__/fixtures'
import { OrganizationArtifactTypes } from '../OrganizationArtifactTypes'
import { OrganizationStatuses } from '../OrganizationStatuses'

const statusApi = vi.hoisted(() => ({
  owner: 'organization',
  list: vi.fn(),
  create: vi.fn(),
  rename: vi.fn(),
  remove: vi.fn(),
}))
const forStatuses = vi.hoisted(() => vi.fn())
vi.mock('@/services/statusApi', () => ({ organizationStatusApi: forStatuses }))

const typeApi = vi.hoisted(() => ({
  owner: 'organization',
  list: vi.fn(),
  create: vi.fn(),
  remove: vi.fn(),
}))
const forTypes = vi.hoisted(() => vi.fn())
vi.mock('@/services/typeApi', () => ({ organizationTypeApi: forTypes }))

const handleError = vi.hoisted(() => vi.fn(() => ({})))
vi.mock('@/hooks/useErrorHandler', () => ({
  useErrorHandler: () => ({ handleError }),
}))
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const conflict = (detail: string) =>
  new ApiError({
    status: 409,
    code: 'RESOURCE_ALREADY_EXISTS',
    title: 'Conflict',
    detail,
    request_id: 'req-1',
    type: 'about:blank',
  } as ConstructorParameters<typeof ApiError>[0])

const reviewed: StatusDefinition = {
  id: 's-1',
  resource_type: 'prompt',
  slug: 'reviewed',
  name: 'Reviewed',
  is_system: false,
  source: 'organization',
  is_live: true,
  usage_count: 3,
}
const report: Type = {
  id: 't-1',
  resource_type: 'artifacts',
  slug: 'report',
  name: 'Report',
  is_system: false,
  source: 'organization',
  created_at: '2026-12-01T00:00:00Z',
}

beforeEach(() => {
  vi.clearAllMocks()
  forStatuses.mockReturnValue(statusApi)
  forTypes.mockReturnValue(typeApi)
})

describe('OrganizationStatuses', () => {
  it('creates, and deletes naming how many resources move', async () => {
    const user = userEvent.setup()
    statusApi.list.mockResolvedValueOnce([]).mockResolvedValue([reviewed])
    statusApi.create.mockResolvedValue(reviewed)
    statusApi.remove.mockResolvedValue({
      reassigned_count: 3,
      reassigned_to: 'draft',
    })
    render(<OrganizationStatuses organization={organization()} />)

    await user.click(await screen.findByTestId('create-status-button'))
    const form = within(screen.getByTestId('status-form'))
    await user.type(form.getByLabelText('Name'), 'Reviewed')
    await user.click(screen.getByTestId('submit-status-button'))

    await waitFor(() => {
      expect(statusApi.create).toHaveBeenCalledWith({
        resource_type: 'prompt',
        slug: 'reviewed',
        name: 'Reviewed',
      })
    })
    expect(forStatuses).toHaveBeenCalledWith('org-1')

    await user.click(await screen.findByTestId('delete-status-button'))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('3 prompts will move')
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    await waitFor(() => {
      expect(statusApi.remove).toHaveBeenCalledWith('s-1')
    })
  })

  it('shows on the slug field which team already uses it', async () => {
    const user = userEvent.setup()
    statusApi.list.mockResolvedValue([])
    statusApi.create.mockRejectedValue(conflict('Used by team Alpha'))
    render(<OrganizationStatuses organization={organization()} />)

    await user.click(await screen.findByTestId('create-status-button'))
    const form = within(screen.getByTestId('status-form'))
    await user.type(form.getByLabelText('Name'), 'Reviewed')
    await user.click(screen.getByTestId('submit-status-button'))

    expect(await form.findByText('Used by team Alpha')).toBeInTheDocument()
    expect(form.getByLabelText('Slug')).toBeInvalid()
  })
})

describe('OrganizationArtifactTypes', () => {
  it('creates and deletes a type, without copying from a team', async () => {
    const user = userEvent.setup()
    typeApi.list.mockResolvedValueOnce([]).mockResolvedValue([report])
    typeApi.create.mockResolvedValue(report)
    typeApi.remove.mockResolvedValue(undefined)
    render(<OrganizationArtifactTypes organization={organization()} />)

    await user.click(await screen.findByTestId('create-type-button'))
    await user.type(screen.getByTestId('type-name-input'), 'Report')
    await user.click(screen.getByTestId('submit-create-type-button'))
    await waitFor(() => {
      expect(typeApi.create).toHaveBeenCalledWith({
        resource_type: 'artifacts',
        slug: 'report',
        name: 'Report',
      })
    })
    expect(forTypes).toHaveBeenCalledWith('org-1')
    expect(screen.queryByTestId('copy-types-button')).toBeNull()

    await user.click(await screen.findByTestId('delete-type-button'))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('in any team will be moved to General')
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    await waitFor(() => {
      expect(typeApi.remove).toHaveBeenCalledWith('t-1')
    })
  })

  it('shows on the slug field which team already uses it', async () => {
    const user = userEvent.setup()
    typeApi.list.mockResolvedValue([report])
    typeApi.create.mockRejectedValue(conflict('Used by team Alpha'))
    render(<OrganizationArtifactTypes organization={organization()} />)

    await user.click(await screen.findByTestId('create-type-button'))
    await user.type(screen.getByTestId('type-name-input'), 'Notes')
    await user.click(screen.getByTestId('submit-create-type-button'))

    expect(await screen.findByText('Used by team Alpha')).toBeInTheDocument()
    expect(screen.getByTestId('type-slug-input')).toBeInvalid()
    expect(handleError).not.toHaveBeenCalled()
  })
})
