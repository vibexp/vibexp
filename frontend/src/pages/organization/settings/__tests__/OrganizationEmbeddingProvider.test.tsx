import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { Mocked } from 'vitest'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { organization } from '../../__tests__/fixtures'
import { organizationEmbeddingService } from '../embeddingProviderService'
import { OrganizationEmbeddingProvider } from '../OrganizationEmbeddingProvider'
import { embeddingProvider } from './embeddingFixtures'

vi.mock('@/hooks/useErrorHandler', () => {
  const handleError = vi.fn()
  return { useErrorHandler: () => ({ handleError }) }
})
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock('../EmbeddingSwitchOverCard', () => ({
  EmbeddingSwitchOverCard: () => <div data-testid="switch-over" />,
}))
vi.mock('../embeddingProviderService', () => ({
  organizationEmbeddingService: {
    get: vi.fn(),
    save: vi.fn(),
    remove: vi.fn(),
    validate: vi.fn(),
  },
}))
const service = organizationEmbeddingService as Mocked<
  typeof organizationEmbeddingService
>

const renderPage = () =>
  render(<OrganizationEmbeddingProvider organization={organization()} />)

describe('OrganizationEmbeddingProvider', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('offers to add a provider, and has nothing to switch, without one', async () => {
    service.get.mockResolvedValue(null)
    renderPage()

    expect(
      await screen.findByText('No embedding provider yet')
    ).toBeInTheDocument()
    expect(screen.queryByTestId('switch-over')).toBeNull()
  })

  it('shows the provider with the switch of the teams', async () => {
    service.get.mockResolvedValue(embeddingProvider())
    renderPage()

    expect(await screen.findByText('Company embeddings')).toBeInTheDocument()
    expect(screen.getByText('text-embedding-3-small')).toBeInTheDocument()
    expect(screen.getByTestId('switch-over')).toBeInTheDocument()
  })

  it('does not mistake a failed read for having no provider', async () => {
    const user = userEvent.setup()
    service.get.mockRejectedValueOnce(new Error('boom'))
    service.get.mockResolvedValueOnce(embeddingProvider())
    renderPage()

    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(screen.queryByText('No embedding provider yet')).toBeNull()

    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('Company embeddings')).toBeInTheDocument()
  })

  it('saves an edit and shows the stored provider', async () => {
    const user = userEvent.setup()
    service.get.mockResolvedValue(embeddingProvider())
    service.save.mockResolvedValue(
      embeddingProvider({ name: 'Renamed', updated_at: '2026-12-02T10:00:00Z' })
    )
    renderPage()

    await user.click(await screen.findByRole('button', { name: 'Edit' }))
    const name = screen.getByLabelText('Name')
    await user.clear(name)
    await user.type(name, 'Renamed')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    expect(await screen.findByText('Renamed')).toBeInTheDocument()
    expect(service.save).toHaveBeenCalledWith(
      'org-1',
      expect.objectContaining({ name: 'Renamed' })
    )
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('deletes the provider after a confirmation', async () => {
    const user = userEvent.setup()
    service.get.mockResolvedValue(embeddingProvider())
    service.remove.mockResolvedValue(undefined)
    renderPage()

    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    expect(service.remove).not.toHaveBeenCalled()
    await user.click(
      within(screen.getByRole('alertdialog')).getByRole('button', {
        name: 'Delete',
      })
    )

    await waitFor(() => {
      expect(service.remove).toHaveBeenCalledWith('org-1')
    })
    expect(
      await screen.findByText('No embedding provider yet')
    ).toBeInTheDocument()
  })
})
