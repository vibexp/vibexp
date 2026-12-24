import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, it, vi } from 'vitest'

import type { ModelProviderResponse } from '@/services/modelProviderService'

import { organization } from '../../__tests__/fixtures'
import { OrganizationModelProviders } from '../OrganizationModelProviders'

const api = vi.hoisted(() => ({
  list: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  remove: vi.fn(),
  validate: vi.fn(),
  listModels: vi.fn(),
}))
const forOrganization = vi.hoisted(() => vi.fn())
vi.mock('@/services/modelProviderApi', () => ({
  organizationModelProviderApi: forOrganization,
}))
vi.mock('@/hooks/useErrorHandler', () => {
  const handleError = vi.fn()
  return { useErrorHandler: () => ({ handleError }) }
})
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const saved: ModelProviderResponse = {
  id: 'p-1',
  user_id: 'user-me',
  organization_id: 'org-1',
  name: 'Company LLM',
  provider_type: 'openai_compatible',
  model: 'm1',
  is_default: true,
  base_url: 'https://llm.test/v1',
  configuration: '{}',
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:00:00Z',
  version: 1,
  has_api_key: true,
  inherited: false,
}

beforeEach(() => {
  vi.clearAllMocks()
  forOrganization.mockReturnValue(api)
})

it('adds a provider to the organization as its default', async () => {
  const user = userEvent.setup()
  api.list.mockResolvedValueOnce([]).mockResolvedValue([saved])
  api.validate.mockResolvedValue({ is_valid: true, message: 'ok' })
  api.create.mockResolvedValue(saved)
  render(<OrganizationModelProviders organization={organization()} />)

  await screen.findByText('No model providers yet')
  await user.click(screen.getAllByRole('button', { name: 'Add provider' })[0])
  await user.type(screen.getByLabelText('Name'), 'Company LLM')
  await user.type(screen.getByLabelText('Model'), 'm1')
  await user.type(screen.getByLabelText('Base URL'), 'https://llm.test/v1')
  await user.click(screen.getByLabelText('Use as default'))
  await user.click(screen.getByRole('button', { name: 'Add provider' }))

  await waitFor(() => {
    expect(api.create).toHaveBeenCalledWith(
      expect.objectContaining({ name: 'Company LLM', is_default: true })
    )
  })
  expect(forOrganization).toHaveBeenCalledWith('org-1')
  expect(await screen.findByText('Company LLM')).toBeInTheDocument()
  expect(screen.getByText('Default')).toBeInTheDocument()
})
