/**
 * What the team settings pages say about settings the team's organization
 * provides or insists on (#1766).
 */
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { Team } from '@/services/teamService'

import { EmailProvider } from '../email-provider/EmailProvider'
import { EmbeddingProviders } from '../embedding-providers/EmbeddingProviders'
import { SWITCH_REFRESH_MS } from '../embedding-providers/useSwitchOverRefresh'
import { FreshnessRulesTab } from '../freshness/FreshnessRulesTab'
import { ModelProviders } from '../model-providers/ModelProviders'
import { SearchSettings } from '../search/SearchSettings'
import { TeamSettings } from '../TeamSettings'

const client = vi.hoisted(() => ({
  GET: vi.fn(),
  POST: vi.fn(),
  PUT: vi.fn(),
  DELETE: vi.fn(),
}))
vi.mock('@/lib/apiClientGenerated', async () => ({
  ...(await vi.importActual('@/lib/apiClientGenerated')),
  generatedClient: client,
}))
vi.mock('@/contexts/TeamContext', () => ({
  useTeam: () => ({ currentTeam: null, teams: [] }),
}))
vi.mock('@/contexts/useAuth', () => ({
  useAuth: () => ({ user: { id: 'user-1' } }),
}))
vi.mock('@/hooks/useErrorHandler', () => {
  const handleError = vi.fn()
  return { useErrorHandler: () => ({ handleError }) }
})
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const T = '/api/v1/{team_id}'

const team = {
  id: 'team-1',
  name: 'Sales',
  permissions: ['team.update', 'team.settings.update', 'resource.create'],
} as unknown as Team
const memberTeam = { ...team, permissions: [] } as unknown as Team

/** GET responses by path. */
let responses: Record<string, unknown> = {}

const respond = (data: unknown) => ({
  data,
  response: { ok: true, status: 200, statusText: 'OK' } as Response,
})

const policy = (allowed: boolean) => ({
  model_providers: allowed,
  search: allowed,
  ai_summary: allowed,
  email: allowed,
  github: allowed,
  freshness: allowed,
})

const show = (page: React.ReactNode) =>
  render(<MemoryRouter>{page}</MemoryRouter>)

beforeEach(() => {
  vi.clearAllMocks()
  responses = { [`${T}/projects`]: { projects: [] } }
  client.GET.mockImplementation((path: string) =>
    path in responses
      ? Promise.resolve(respond(responses[path]))
      : Promise.reject(new Error(`no response for ${path}`))
  )
  client.DELETE.mockResolvedValue(respond(undefined))
})

describe('search', () => {
  const values = (days: number) => ({
    recency_ranking_enabled: true,
    rank_weight_relevance: 0.5,
    rank_weight_created: 0.3,
    rank_weight_updated: 0.2,
    rank_half_life_days: days,
  })
  const settings = (overrides: object) => ({
    source: 'organization',
    ...values(30),
    instance_defaults: values(90),
    organization_defaults: values(30),
    team_override_allowed: true,
    rank_candidate_cap: 200,
    ...overrides,
  })

  it('names the organization, and is read-only when it insists', async () => {
    responses[`${T}/settings/search`] = settings({
      team_override_allowed: false,
    })
    show(<SearchSettings team={team} />)

    expect(await screen.findByText('From organization')).toBeInTheDocument()
    expect(screen.getByTestId('team-managed-by-org-notice')).toBeInTheDocument()
    expect(
      screen.getByRole('group', { name: 'Ranking profile' })
    ).toHaveAttribute('aria-disabled', 'true')
    expect(screen.queryByRole('button', { name: 'Save changes' })).toBeNull()
  })

  it('shows legacy team profile as read-only and lets it reset to what the organization has', async () => {
    const user = userEvent.setup()
    responses[`${T}/settings/search`] = settings({
      source: 'team',
      ...values(7),
    })
    show(<SearchSettings team={team} />)

    const reset = await screen.findByRole('button', {
      name: 'Use organization settings',
    })
    expect(screen.getByTestId('team-legacy-warning')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save changes' })).toBeNull()
    expect(screen.queryByText('From organization')).toBeNull()
    expect(
      screen.getByText(/Reset would restore your organization's settings/)
    ).toHaveTextContent('30')

    responses[`${T}/settings/search`] = settings({})
    await user.click(reset)
    expect(
      await screen.findByText("Reset to your organization's settings.")
    ).toBeInTheDocument()
    expect(screen.getByText('From organization')).toBeInTheDocument()
    expect(screen.queryByTestId('team-legacy-warning')).toBeNull()
    expect(screen.getByTestId('team-managed-by-org-notice')).toBeInTheDocument()
  })
})

describe('model providers', () => {
  const provider = (overrides: object) => ({
    id: 'own',
    name: 'Own LLM',
    provider_type: 'openai_compatible',
    model: 'm',
    is_default: true,
    base_url: 'https://own.test/v1',
    configuration: '{}',
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
    version: 1,
    has_api_key: true,
    inherited: false,
    ...overrides,
  })
  const summary = {
    enabled: true,
    model_provider_id: null,
    top_n: 5,
    style: 'balanced',
    max_output_tokens: 800,
  }

  const setUp = (allowed: boolean) => {
    responses[`${T}/settings/overrides`] = policy(allowed)
    responses[`${T}/model-providers`] = responses[
      `${T}/settings/model-providers`
    ] = [
      provider({}),
      provider({ id: 'org', name: 'Company LLM', inherited: true }),
    ]
    responses[`${T}/settings/ai-summary`] = {
      source: 'organization',
      values: summary,
      instance_defaults: summary,
      organization_defaults: summary,
      team_override_allowed: allowed,
      available: true,
    }
  }
  const row = async (name: string) => {
    const cell = (await screen.findAllByText(name)).find(e => e.closest('tr'))
    return within(cell?.closest('tr') as HTMLElement)
  }

  it('lets a team delete, but not edit or add, what it may not use', async () => {
    setUp(false)
    show(<ModelProviders team={team} />)

    const own = await row('Own LLM')
    expect(await own.findByText('Not in use')).toBeInTheDocument()
    expect(own.queryByText('Default')).toBeNull()
    expect(own.queryByRole('button', { name: 'Edit' })).toBeNull()
    expect(own.getByRole('button', { name: 'Delete' })).toBeInTheDocument()
    const inherited = await row('Company LLM')
    expect(inherited.getByText('Default')).toBeInTheDocument()
    expect(inherited.queryByRole('button')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Add provider' })).toBeNull()
    expect(screen.getAllByTestId('team-managed-by-org-notice')).toHaveLength(2)
    expect(
      screen.queryByRole('option', { name: /Own LLM/ })
    ).not.toBeInTheDocument()

    // The AI Summary card on the same page.
    expect(
      screen.getByRole('option', { name: 'Organization default' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('switch', { name: 'Enable AI Summary' })
    ).toHaveAttribute('aria-disabled', 'true')
    expect(screen.queryByRole('button', { name: 'Save changes' })).toBeNull()
  })

  it('resets the AI summary to what the organization has', async () => {
    setUp(true)
    responses[`${T}/settings/ai-summary`] = {
      source: 'team',
      values: { ...summary, top_n: 9 },
      instance_defaults: summary,
      organization_defaults: { ...summary, top_n: 3 },
      team_override_allowed: true,
      available: true,
    }
    show(<ModelProviders team={team} />)

    const preview = await screen.findByText(
      /Reset would restore your organization's settings/
    )
    expect(preview).toHaveTextContent(/\b3\b/)
    expect(preview).not.toHaveTextContent(/\b5\b/)
  })

  it('does not guess which provider is in use when it cannot be read', async () => {
    const log = vi.spyOn(console, 'error').mockImplementation(() => undefined)
    setUp(true)
    responses = Object.fromEntries(
      Object.entries(responses).filter(
        ([path]) => path !== `${T}/settings/overrides`
      )
    )
    show(<ModelProviders team={team} />)

    expect(await screen.findByRole('status')).toHaveTextContent(
      'cannot tell which ones are in use'
    )
    expect(screen.queryByTestId('team-legacy-warning')).toBeNull()
    for (const name of ['Own LLM', 'Company LLM']) {
      const provider = await row(name)
      expect(provider.queryByText('Default')).toBeNull()
      expect(provider.queryByText('Not in use')).toBeNull()
    }
    log.mockRestore()
  })

  it('prefers the default of the team while not switched, without offering Add provider', async () => {
    setUp(true)
    show(<ModelProviders team={team} />)

    expect((await row('Own LLM')).getByText('Default')).toBeInTheDocument()
    expect((await row('Own LLM')).getByText('Legacy')).toBeInTheDocument()
    expect((await row('Company LLM')).queryByText('Default')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Add provider' })).toBeNull()
  })

  it('offers a member no action the server refuses', async () => {
    setUp(true)
    show(<ModelProviders team={memberTeam} />)

    expect((await row('Own LLM')).queryByRole('button')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Add provider' })).toBeNull()
  })
})

describe('email', () => {
  const email = (overrides: object) => ({
    configured: false,
    source: 'organization',
    effective_from_address: 'mail@acme.test',
    provider_type: null,
    has_credential: false,
    team_override_allowed: true,
    organization_defaults: {
      from_address: 'mail@acme.test',
      from_name: null,
      reply_to: null,
    },
    ...overrides,
  })

  it('says that the organization sends the mail and shows no editable form', async () => {
    responses[`${T}/settings/email-provider`] = responses[
      `${T}/email-provider`
    ] = email({})
    show(<EmailProvider team={team} />)

    expect(
      await screen.findByText("Using the organization's provider")
    ).toBeInTheDocument()
    expect(screen.getAllByText('mail@acme.test').length).toBeGreaterThan(0)
    expect(screen.queryByText('Using the instance default')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Save changes' })).toBeNull()
    expect(screen.getByTestId('team-managed-by-org-notice')).toBeInTheDocument()
  })

  it('does not point a member to a form that is not there', async () => {
    responses[`${T}/settings/email-provider`] = email({})
    show(<EmailProvider team={memberTeam} />)

    expect(
      await screen.findByText("Using the organization's provider")
    ).toBeInTheDocument()
    expect(screen.queryByText(/Configure a provider below/)).toBeNull()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('does not name a sender when there is none', async () => {
    responses[`${T}/settings/email-provider`] = email({
      source: 'instance',
      effective_from_address: null,
      organization_defaults: null,
      team_override_allowed: false,
    })
    show(<EmailProvider team={team} />)

    expect(await screen.findByText('No email provider')).toBeInTheDocument()
    expect(screen.getByText(/so no mail is sent/)).toBeInTheDocument()
    expect(screen.queryByText(/instance operator configured/)).toBeNull()
  })

  it('has no form when the organization insists, but removes an unused provider', async () => {
    const user = userEvent.setup()
    responses[`${T}/settings/email-provider`] = responses[
      `${T}/email-provider`
    ] = email({
      configured: true,
      provider_type: 'smtp',
      from_address: 'old@team.test',
      has_credential: true,
      team_override_allowed: false,
    })
    show(<EmailProvider team={team} />)

    expect(await screen.findByText('Not in use')).toBeInTheDocument()
    expect(screen.getByTestId('team-managed-by-org-notice')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save changes' })).toBeNull()

    await user.click(
      screen.getByRole('button', { name: 'Remove it and its credential' })
    )
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('Mail is not affected')
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))
    await waitFor(() => {
      expect(client.DELETE).toHaveBeenCalledOnce()
    })
  })
})

describe('freshness', () => {
  const rule = (overrides: object) => ({
    id: 'r-1',
    team_id: 'team-1',
    project_id: null,
    resource_types: ['artifact'],
    mediums: [],
    threshold_days: 90,
    enabled: true,
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
    ...overrides,
  })
  const setUp = (
    allowed: boolean,
    rules: object[],
    organizationRules = [rule({ id: 'org-rule', threshold_days: 30 })],
    source = 'organization'
  ) => {
    const values = { interval_seconds: 86400, reversibility_enabled: true }
    const weekly = { ...values, interval_seconds: 604800 }
    responses[`${T}/settings/freshness`] = {
      source,
      ...(source === 'team' ? values : weekly),
      defaults: values,
      organization_defaults: weekly,
      team_override_allowed: allowed,
    }
    responses[`${T}/freshness/rules`] = {
      rules,
      organization_rules: organizationRules,
      source: rules.length > 0 && allowed ? 'team' : 'organization',
      team_override_allowed: allowed,
    }
  }

  it('shows inherited rules read-only with no create button', async () => {
    setUp(true, [])
    show(<FreshnessRulesTab team={team} />)

    const row = await screen.findByTestId('freshness-rule-row')
    expect(row).toHaveTextContent('30 days')
    expect(within(row).getByText('From organization')).toBeInTheDocument()
    expect(within(row).queryByRole('button')).toBeNull()
    expect(screen.queryByTestId('create-rule-button')).toBeNull()
  })

  it('warns that deleting the last own rule brings them back', async () => {
    const user = userEvent.setup()
    setUp(true, [rule({})])
    show(<FreshnessRulesTab team={team} />)

    const row = await screen.findByTestId('freshness-rule-row')
    expect(row).toHaveTextContent('90 days')
    await user.click(within(row).getByRole('button', { name: 'Delete rule' }))
    expect(await screen.findByRole('alertdialog')).toHaveTextContent(
      "your organization's rules apply from then on"
    )
  })

  it('only offers to delete own rules when the organization insists', async () => {
    setUp(false, [rule({})])
    show(<FreshnessRulesTab team={team} />)

    const [inherited, own] = await screen.findAllByTestId('freshness-rule-row')
    expect(within(inherited).queryByRole('button')).toBeNull()
    expect(within(own).getByText('Not in use')).toBeInTheDocument()
    expect(within(own).queryByRole('button', { name: 'Edit rule' })).toBeNull()
    expect(
      within(own).getByRole('button', { name: 'Delete rule' })
    ).toBeInTheDocument()
    expect(screen.queryByTestId('create-rule-button')).toBeNull()

    for (const radio of screen.getAllByRole('radio')) {
      expect(radio).toHaveAttribute('aria-disabled', 'true')
    }
    expect(screen.getByRole('switch')).toHaveAttribute('aria-disabled', 'true')
    expect(
      screen.queryByRole('button', { name: 'Save evaluation settings' })
    ).toBeNull()
  })

  it('resets the evaluation to what the organization has', async () => {
    setUp(true, [], [], 'team')
    show(<FreshnessRulesTab team={team} />)

    expect(
      await screen.findByText(/Reset would restore your organization's/)
    ).toHaveTextContent(/weekly/i)
    expect(
      screen.getByRole('button', { name: 'Use organization settings' })
    ).toBeInTheDocument()
  })

  it('does not ask a team for a rule only its organization can add', async () => {
    setUp(false, [], [])
    show(<FreshnessRulesTab team={team} />)

    expect(
      await screen.findByText(/until your organization adds one/)
    ).toBeInTheDocument()
    expect(
      screen.getByText('Your organization sets the rules for its teams.')
    ).toBeInTheDocument()
    expect(screen.queryByTestId('create-rule-button')).toBeNull()
  })
})

describe('embedding', () => {
  const coverage = (switchOver: object | null, active: string | null) => ({
    has_active_provider: active !== null,
    active_model: active,
    coverage: [],
    switch_over: switchOver,
  })
  const setUp = (switchOver: object | null, active: string | null) => {
    responses[`${T}/embedding-providers`] = responses[
      `${T}/settings/embedding-providers`
    ] = []
    responses[`${T}/embedding-providers/coverage`] = responses[
      `${T}/settings/embedding-providers/coverage`
    ] = coverage(switchOver, active)
  }
  const over = (overrides: object) => ({
    model: 'org-model',
    is_switched: false,
    status: 'not_started',
    embedded_count: 0,
    ...overrides,
  })

  it.each([
    [over({}), 'Your organization uses org-model'],
    [over({ status: 'pending' }), 'Waiting to switch to org-model'],
    [
      over({ status: 'running', embedded_count: 1 }),
      '1 document embedded so far. Search keeps working meanwhile.',
    ],
    [over({ status: 'failed' }), 'The switch to org-model did not finish'],
  ])('says where the switch stands: %o', async (state, text) => {
    setUp(state, null)
    show(<EmbeddingProviders team={team} />)
    expect(await screen.findByText(text)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /edit|add/i })).toBeNull()
  })

  it('follows a running switch until it is done', async () => {
    vi.useFakeTimers()
    try {
      setUp(over({ status: 'running' }), null)
      show(<EmbeddingProviders team={team} />)
      await act(() => vi.advanceTimersByTimeAsync(0))
      expect(screen.getByRole('status')).toHaveTextContent('Switching to')

      setUp(over({ status: 'done', is_switched: true }), 'org-model')
      await act(() => vi.advanceTimersByTimeAsync(SWITCH_REFRESH_MS))
      expect(screen.queryByRole('status')).toBeNull()
      expect(screen.getByText('From organization')).toBeInTheDocument()

      const reads = client.GET.mock.calls.length
      await act(() => vi.advanceTimersByTimeAsync(SWITCH_REFRESH_MS * 3))
      expect(client.GET).toHaveBeenCalledTimes(reads)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('the hub', () => {
  const section = (title: string) =>
    within(screen.getByRole('heading', { name: title }).closest('section')!)

  it('sets apart what only the organization can change', async () => {
    responses[`${T}/settings/overrides`] = policy(false)
    show(<TeamSettings team={team} />)

    await screen.findByRole('heading', { name: 'Set by your organization' })
    const theirs = section('Set by your organization')
    for (const card of [
      'Search Settings',
      'Model Providers',
      'Email Provider',
    ]) {
      expect(theirs.getByText(card)).toBeInTheDocument()
    }
    // These still have something to do or to follow.
    const ours = section('Configuration')
    for (const card of ['Resource Freshness', 'GitHub Integration']) {
      expect(ours.getByText(card)).toBeInTheDocument()
    }
  })

  it('keeps a page that still has one setting to change', async () => {
    responses[`${T}/settings/overrides`] = {
      ...policy(true),
      model_providers: false,
      search: false,
    }
    show(<TeamSettings team={team} />)

    await screen.findByRole('heading', { name: 'Set by your organization' })
    expect(
      section('Configuration').getByText('Model Providers')
    ).toBeInTheDocument()
  })
})
