import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { Mocked } from 'vitest'

import { toast } from '@/lib/toast'
import type {
  EmbeddingCoverageResponse,
  EmbeddingProviderResponse,
} from '@/services/embeddingProviderService'
import { embeddingProviderService } from '@/services/embeddingProviderService'
import type { Team } from '@/services/teamService'

import { EmbeddingProviders } from './EmbeddingProviders'

// The team TeamScopeLayout resolved from the URL (#584). Module-stable so a
// fresh identity per render cannot loop an effect keyed on it.
const urlTeam = {
  id: 'team-1',
  name: 'Team',
  permissions: ['team.update'],
} as unknown as Team

const renderPage = (team: Team = urlTeam) =>
  render(<EmbeddingProviders team={team} />)

const mockUseTeam = vi.hoisted(() => vi.fn())
vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => mockUseTeam(),
}))

// Stable handleError reference (like the real useCallback-backed hook) so
// loadProviders isn't recreated every render — an unstable one loops the mount
// effect and remounts the section under test.
vi.mock('@/hooks/useErrorHandler', () => {
  const handleError = vi.fn()
  return { useErrorHandler: () => ({ handleError }) }
})

vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: 'user-1' } }),
}))

vi.mock('@/services/embeddingProviderService', async () => ({
  // Keep types + EMBEDDING_VECTOR_DIMENSIONS real; only mock the singleton.
  ...(await vi.importActual('@/services/embeddingProviderService')),
  embeddingProviderService: {
    getEmbeddingProviders: vi.fn(),
    getEmbeddingCoverage: vi.fn(),
    reprocessEmbeddingProvider: vi.fn(),
    clearEmbeddings: vi.fn(),
  },
}))

const service = embeddingProviderService as Mocked<
  typeof embeddingProviderService
>
const mockedToast = toast as Mocked<typeof toast>

const provider: EmbeddingProviderResponse = {
  id: 'provider-1',
  user_id: 'user-1',
  name: 'OpenAI',
  provider_type: 'openai',
  model: 'text-embedding-3-small',
  chunk_size: 1000,
  chunk_overlap: 200,
  concurrency: 1,
  batch_size: 32,
  request_timeout_seconds: 30,
  is_default: true,
  base_url: 'https://api.openai.com/v1',
  configuration: '{}',
  created_at: '2023-01-01T00:00:00Z',
  updated_at: '2023-01-01T00:00:00Z',
  version: 1,
  has_api_key: true,
}

const coverage: EmbeddingCoverageResponse = {
  has_active_provider: true,
  switch_over: null,
  active_model: 'text-embedding-3-small',
  // Aggregate is deliberately distinct from every per-type value so the summary
  // cards can be asserted with plain text queries: embedded 160 / total 200 /
  // pending 40 / 80%, while per-type rows read 90% and 70%.
  coverage: [
    {
      entity_type: 'prompt',
      total: 100,
      embedded: 90,
      pending: 10,
      embedded_percent: 90,
    },
    {
      entity_type: 'artifact',
      total: 100,
      embedded: 70,
      pending: 30,
      embedded_percent: 70,
    },
  ],
}

beforeEach(() => {
  vi.clearAllMocks()
  mockUseTeam.mockReturnValue({
    currentTeam: urlTeam,
    teams: [urlTeam],
  })
  service.getEmbeddingProviders.mockResolvedValue([provider])
  service.getEmbeddingCoverage.mockResolvedValue(coverage)
  service.reprocessEmbeddingProvider.mockResolvedValue(undefined)
  service.clearEmbeddings.mockResolvedValue({ deleted_count: 160 })
})

describe('whose provider it is (#1763)', () => {
  it('lists the provider the team still has, and offers no change to it', async () => {
    renderPage()

    await screen.findByText('OpenAI')
    expect(
      screen.queryByRole('button', { name: /add|edit|delete/i })
    ).toBeNull()
  })

  it('says so when the team uses its organization’s provider', async () => {
    service.getEmbeddingProviders.mockResolvedValue([])
    renderPage()

    expect(
      await screen.findByText(/uses its organization.s embedding provider/)
    ).toBeInTheDocument()
    expect(screen.getByText('Embedding coverage')).toBeInTheDocument()
    // The team could not embed again what it cleared.
    expect(
      screen.queryByRole('button', { name: /reprocess|clear all/i })
    ).toBeNull()
  })

  it('says that search matches keywords without any provider', async () => {
    service.getEmbeddingProviders.mockResolvedValue([])
    service.getEmbeddingCoverage.mockResolvedValue({
      has_active_provider: false,
      switch_over: null,
      active_model: null,
      coverage: [],
    })
    renderPage()

    expect(await screen.findByText('No embedding provider')).toBeInTheDocument()
    expect(screen.queryByText('Embedding coverage')).toBeNull()
  })

  it('claims nothing about the provider when the list cannot be read', async () => {
    const user = userEvent.setup()
    service.getEmbeddingProviders.mockRejectedValueOnce(new Error('boom'))
    renderPage()

    expect(
      await screen.findByText(/load the embedding provider/)
    ).toBeInTheDocument()
    expect(screen.queryByText(/uses its organization/)).toBeNull()

    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('OpenAI')).toBeInTheDocument()
  })

  it('claims nothing about the provider when the coverage cannot be read', async () => {
    service.getEmbeddingProviders.mockResolvedValue([])
    service.getEmbeddingCoverage.mockRejectedValue(new Error('boom'))
    renderPage()

    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(screen.queryByText('No embedding provider')).toBeNull()
  })
})

describe('EmbeddingProviders coverage', () => {
  it('offers no copy from another team', async () => {
    renderPage()

    await screen.findByText('OpenAI')
    expect(screen.queryByRole('button', { name: /copy/i })).toBeNull()
  })

  it('renders embedded / pending counts and % embedded for the active provider', async () => {
    renderPage()

    // Aggregate across types: 160 embedded of 200, 40 pending, 80%.
    expect(await screen.findByText('Embedding coverage')).toBeInTheDocument()
    expect(screen.getByText('Embedded')).toBeInTheDocument()
    expect(screen.getByText('160')).toBeInTheDocument()
    expect(screen.getByText('of 200 items')).toBeInTheDocument()
    expect(screen.getByText('Pending')).toBeInTheDocument()
    expect(screen.getByText('40')).toBeInTheDocument()
    expect(screen.getByText('% embedded')).toBeInTheDocument()
    expect(screen.getByText('80%')).toBeInTheDocument()

    // Per-type breakdown is present.
    expect(screen.getByText('Prompts')).toBeInTheDocument()
    expect(screen.getByText('Artifacts')).toBeInTheDocument()
    expect(screen.getByText('90%')).toBeInTheDocument()
    expect(screen.getByText('70%')).toBeInTheDocument()
  })

  it('shows 0% without NaN when there are no entities', async () => {
    service.getEmbeddingCoverage.mockResolvedValue({
      has_active_provider: true,
      switch_over: null,
      active_model: 'text-embedding-3-small',
      coverage: [
        {
          entity_type: 'prompt',
          total: 0,
          embedded: 0,
          pending: 0,
          embedded_percent: 0,
        },
      ],
    })

    renderPage()

    // Overall + the single per-type card both read 0% — no NaN anywhere.
    await screen.findByText('% embedded')
    expect(screen.getAllByText('0%').length).toBeGreaterThan(0)
    expect(screen.queryByText(/NaN/)).not.toBeInTheDocument()
  })

  it('reprocesses via the default provider, disables while running, and refetches coverage', async () => {
    const user = userEvent.setup()
    let resolveReprocess: () => void = () => {}
    service.reprocessEmbeddingProvider.mockReturnValue(
      new Promise<void>(resolve => {
        resolveReprocess = resolve
      })
    )

    renderPage()

    const button = await screen.findByRole('button', {
      name: /reprocess pending/i,
    })
    await waitFor(() => {
      expect(button).toBeEnabled()
    })

    await user.click(button)

    expect(service.reprocessEmbeddingProvider).toHaveBeenCalledWith(
      'team-1',
      'provider-1'
    )
    // Disabled + spinner while the request is in flight.
    expect(button).toBeDisabled()

    resolveReprocess()

    await waitFor(() => {
      expect(mockedToast.success).toHaveBeenCalledWith(
        'Reprocessing started',
        expect.any(Object)
      )
    })
    // Mount fetch + post-reprocess refetch.
    await waitFor(() => {
      expect(service.getEmbeddingCoverage).toHaveBeenCalledTimes(2)
    })
    await waitFor(() => {
      expect(button).toBeEnabled()
    })
  })

  it('clears all embeddings after confirmation and refetches coverage', async () => {
    const user = userEvent.setup()

    renderPage()

    const clearButton = await screen.findByRole('button', {
      name: /clear all embeddings/i,
    })
    // Enabled because the team has embedded content (160 embedded).
    await waitFor(() => {
      expect(clearButton).toBeEnabled()
    })

    await user.click(clearButton)

    // Confirmation dialog gates the destructive action.
    const confirm = await screen.findByRole('button', { name: /^clear all$/i })
    expect(service.clearEmbeddings).not.toHaveBeenCalled()

    await user.click(confirm)

    expect(service.clearEmbeddings).toHaveBeenCalledWith('team-1')
    await waitFor(() => {
      expect(mockedToast.success).toHaveBeenCalledWith(
        'Embeddings cleared',
        expect.any(Object)
      )
    })
    // Mount fetch + post-clear refetch.
    await waitFor(() => {
      expect(service.getEmbeddingCoverage).toHaveBeenCalledTimes(2)
    })
  })

  it('disables clear all embeddings when nothing is embedded', async () => {
    service.getEmbeddingCoverage.mockResolvedValue({
      has_active_provider: true,
      switch_over: null,
      active_model: 'text-embedding-3-small',
      coverage: [
        {
          entity_type: 'prompt',
          total: 10,
          embedded: 0,
          pending: 10,
          embedded_percent: 0,
        },
      ],
    })

    renderPage()

    const clearButton = await screen.findByRole('button', {
      name: /clear all embeddings/i,
    })
    expect(clearButton).toBeDisabled()
  })

  it('renders an inline error alert when coverage fails to load', async () => {
    service.getEmbeddingCoverage.mockRejectedValue(new Error('boom'))

    renderPage()

    expect(
      await screen.findByText(/couldn.t load embedding coverage/i)
    ).toBeInTheDocument()
    expect(screen.getByText('boom')).toBeInTheDocument()
    // Providers table still renders — a status hiccup must not blank the page.
    expect(screen.getByText('OpenAI')).toBeInTheDocument()
  })
})

// ---------------------------------------------------------------------------
// #584 — cold deep-link: act on the URL's team, never the ambient one
// ---------------------------------------------------------------------------
// React fires child effects before parent effects, so on a cold deep-link to
// /teams/B/... this page's load effect runs BEFORE TeamScopeLayout's
// setCurrentTeam sync and the ambient team is still A. These tests pin that the
// page reads the team from its prop by driving the two apart.

describe('cold deep-link (#584)', () => {
  const urlTeamB = {
    id: 'team-b',
    name: 'Team B',
    permissions: [],
  } as unknown as Team

  it('fetches providers and coverage for the URL team, never the ambient one', async () => {
    mockUseTeam.mockReturnValue({
      currentTeam: { id: 'team-a', name: 'Team A' },
      teams: [],
    })

    renderPage(urlTeamB)

    await waitFor(() => {
      expect(service.getEmbeddingProviders).toHaveBeenCalledWith('team-b')
    })
    await waitFor(() => {
      expect(service.getEmbeddingCoverage).toHaveBeenCalledWith('team-b')
    })
    expect(service.getEmbeddingProviders).not.toHaveBeenCalledWith('team-a')
    expect(service.getEmbeddingCoverage).not.toHaveBeenCalledWith('team-a')
  })
})
