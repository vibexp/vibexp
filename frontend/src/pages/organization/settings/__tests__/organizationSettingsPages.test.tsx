import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { organization } from '../../__tests__/fixtures'
import { OrganizationAiSummary } from '../OrganizationAiSummary'
import { OrganizationEmailProvider } from '../OrganizationEmailProvider'
import { OrganizationFreshness } from '../OrganizationFreshness'
import { OrganizationSearchSettings } from '../OrganizationSearchSettings'

// The HTTP client is the only thing replaced: these pages are the team forms
// on other endpoints, so what matters is what is read from and sent to them.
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
vi.mock('@/hooks/useErrorHandler', () => {
  const handleError = vi.fn()
  return { useErrorHandler: () => ({ handleError }) }
})
vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const ORG = '/api/v1/organizations/{organization_id}/settings'
const params = { path: { organization_id: 'org-1' } }
const respond = (data: unknown) => ({
  data,
  response: { ok: true, status: 200, statusText: 'OK' } as Response,
})

/** What each GET answers with, by path below the organization's settings. */
let stored: Record<string, unknown>

function open(page: ReactElement) {
  render(<MemoryRouter>{page}</MemoryRouter>)
  return userEvent.setup()
}

beforeEach(() => {
  vi.clearAllMocks()
  stored = {}
  client.GET.mockImplementation((path: string) => {
    const key = path.replace(`${ORG}/`, '')
    if (!(key in stored)) return Promise.reject(new Error(`no ${key}`))
    return Promise.resolve(respond(stored[key]))
  })
  client.DELETE.mockResolvedValue(respond(undefined))
})

describe('search', () => {
  const defaults = {
    recency_ranking_enabled: false,
    rank_weight_relevance: 0.5,
    rank_weight_created: 0.3,
    rank_weight_updated: 0.2,
    rank_half_life_days: 90,
  }
  const own = { ...defaults, recency_ranking_enabled: true }
  const page = <OrganizationSearchSettings organization={organization()} />

  it('says that the instance defaults apply, and saves its own', async () => {
    stored.search = {
      source: 'instance',
      values: defaults,
      instance_defaults: defaults,
    }
    client.PUT.mockResolvedValue(
      respond({
        source: 'organization',
        values: own,
        instance_defaults: defaults,
      })
    )
    const user = open(page)
    expect(await screen.findByText('Using instance defaults')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Reset to defaults' })
    ).not.toBeInTheDocument()

    await user.click(screen.getByLabelText('Balanced'))
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => {
      expect(client.PUT).toHaveBeenCalledWith(`${ORG}/search`, {
        params,
        body: own,
      })
    })
    expect(
      await screen.findByRole('button', { name: 'Reset to defaults' })
    ).toBeEnabled()
    expect(
      screen.queryByText('Using instance defaults')
    ).not.toBeInTheDocument()
  })

  it('shows the organization’s values, and resets them', async () => {
    stored.search = {
      source: 'organization',
      values: own,
      instance_defaults: defaults,
    }
    const user = open(page)
    expect(await screen.findByLabelText('Balanced')).toBeChecked()
    await user.click(screen.getByText('Advanced'))
    expect(screen.getByText(/re-ranks the top/)).toHaveTextContent(
      're-ranks the top matches — results beyond'
    )
    await user.click(screen.getByRole('button', { name: 'Reset to defaults' }))
    await waitFor(() => {
      expect(client.DELETE).toHaveBeenCalledWith(`${ORG}/search`, { params })
    })
  })
})

describe('AI summary', () => {
  const defaults = {
    enabled: false,
    model_provider_id: null,
    top_n: 5,
    style: 'balanced',
    max_output_tokens: 800,
  }
  const page = <OrganizationAiSummary organization={organization()} />

  it('can be set without a provider of the organization', async () => {
    stored['model-providers'] = []
    stored['ai-summary'] = {
      source: 'instance',
      values: defaults,
      instance_defaults: defaults,
    }
    client.PUT.mockResolvedValue(
      respond({
        source: 'organization',
        values: { ...defaults, enabled: true },
        instance_defaults: defaults,
      })
    )
    const user = open(page)
    expect(await screen.findByText('Using instance defaults')).toBeVisible()
    expect(
      screen.getByRole('link', { name: 'Set a default model provider' })
    ).toHaveAttribute('href', '/organization/settings/model-providers')

    await user.click(screen.getByLabelText('Enable AI Summary'))
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    expect(
      await screen.findByText('Customized for the organization')
    ).toBeInTheDocument()
    expect(client.PUT).toHaveBeenCalledWith(`${ORG}/ai-summary`, {
      params,
      body: { ...defaults, enabled: true },
    })
  })

  it.each([
    [true, 0],
    [false, 1],
  ])('warns when no provider is the default (%s)', async (isDefault, n) => {
    stored['model-providers'] = [
      { id: 'p-1', name: 'Company', model: 'm1', is_default: isDefault },
    ]
    stored['ai-summary'] = {
      source: 'instance',
      values: defaults,
      instance_defaults: defaults,
    }
    open(page)
    await screen.findByLabelText('Provider')
    expect(
      screen.queryAllByText('The organization has no default model provider')
    ).toHaveLength(n)
  })

  it('offers the organization’s providers', async () => {
    stored['model-providers'] = [
      { id: 'p-1', name: 'Company', model: 'm1', is_default: true },
    ]
    stored['ai-summary'] = {
      source: 'organization',
      values: { ...defaults, model_provider_id: 'p-1' },
      instance_defaults: defaults,
    }
    open(page)
    const select = await screen.findByLabelText('Provider')
    expect(select).toHaveValue('p-1')
    expect(
      within(select)
        .getAllByRole('option')
        .map(option => option.textContent)
    ).toEqual(["Each team's default", 'Company — m1'])
  })

  it('does not show settings when the providers cannot be loaded', async () => {
    open(page)
    expect(
      await screen.findByText('Could not load the model providers')
    ).toBeInTheDocument()
    expect(screen.queryByLabelText('Provider')).not.toBeInTheDocument()
  })
})

describe('email', () => {
  const none = {
    configured: false,
    source: 'instance',
    effective_from_address: 'noreply@instance.test',
    provider_type: null,
    settings: null,
    has_credential: false,
    from_address: null,
    from_name: null,
    reply_to: null,
    is_healthy: null,
    last_success_at: null,
    last_error: null,
    last_error_at: null,
    updated_at: null,
  }
  const page = <OrganizationEmailProvider organization={organization()} />

  it('says that the instance’s provider sends, and sends a test without saving', async () => {
    stored['email-provider'] = none
    client.POST.mockResolvedValue(
      respond({
        is_valid: true,
        message: 'ok',
        recipient: 'me@acme.test',
        details: {},
      })
    )
    const user = open(page)
    expect(await screen.findByText('Using the instance default')).toBeVisible()
    expect(screen.getByText('noreply@instance.test')).toBeInTheDocument()
    expect(screen.queryByText(/this team/)).not.toBeInTheDocument()

    await user.click(screen.getByLabelText(/SendGrid/))
    await user.type(screen.getByLabelText('From address'), 'hi@acme.test')
    await user.type(screen.getByLabelText('API key'), 'key')
    await user.click(screen.getByRole('button', { name: 'Send test email' }))

    expect(await screen.findByText('Test email sent')).toBeInTheDocument()
    expect(client.POST).toHaveBeenCalledWith(`${ORG}/email-provider/test`, {
      params,
      body: {
        provider_type: 'sendgrid',
        from_address: 'hi@acme.test',
        secret: 'key',
      },
    })
    expect(client.PUT).not.toHaveBeenCalled()
  })

  it('says that no mail is sent when the instance has no provider either', async () => {
    stored['email-provider'] = { ...none, effective_from_address: '' }
    open(page)
    expect(await screen.findByText(/no mail is sent/)).toBeInTheDocument()
  })

  it('tests a stored provider without its credential, but not for another destination', async () => {
    stored['email-provider'] = {
      ...none,
      configured: true,
      source: 'organization',
      provider_type: 'smtp',
      settings: { smtp: { host: 'smtp.acme.test', port: '587' } },
      has_credential: true,
      from_address: 'hi@acme.test',
      effective_from_address: 'hi@acme.test',
    }
    client.POST.mockResolvedValue(
      respond({
        is_valid: true,
        message: 'ok',
        recipient: 'me@acme.test',
        details: {},
      })
    )
    const user = open(page)
    await user.click(
      await screen.findByRole('button', { name: 'Send test email' })
    )
    expect(await screen.findByText('Test email sent')).toBeInTheDocument()
    expect(client.POST).toHaveBeenCalledExactlyOnceWith(
      `${ORG}/email-provider/test`,
      {
        params,
        body: {
          provider_type: 'smtp',
          from_address: 'hi@acme.test',
          settings: { smtp: { host: 'smtp.acme.test', port: '587' } },
        },
      }
    )

    await user.type(screen.getByLabelText('Host'), '.other')
    for (const name of ['Send test email', 'Save changes']) {
      await user.click(screen.getByRole('button', { name }))
      expect(
        await screen.findByText(/only used for the destination/)
      ).toBeInTheDocument()
    }
    expect(client.POST).toHaveBeenCalledOnce()
    expect(client.PUT).not.toHaveBeenCalled()
  })

  it('shows the organization’s provider, and reverts it', async () => {
    stored['email-provider'] = {
      ...none,
      configured: true,
      source: 'organization',
      provider_type: 'sendgrid',
      has_credential: true,
      from_address: 'hi@acme.test',
      effective_from_address: 'hi@acme.test',
      is_healthy: false,
      last_error: 'refused',
    }
    const user = open(page)
    expect(await screen.findByText('Organization provider')).toBeVisible()
    expect(screen.getByText(/Mail of the organization/)).toBeInTheDocument()
    expect(screen.getByLabelText('From address')).toHaveValue('hi@acme.test')

    await user.click(
      screen.getByRole('button', { name: 'Revert to the instance default' })
    )
    await user.click(screen.getByRole('button', { name: 'Revert' }))
    await waitFor(() => {
      expect(client.DELETE).toHaveBeenCalledWith(`${ORG}/email-provider`, {
        params,
      })
    })
  })
})

describe('freshness', () => {
  const defaults = { interval_seconds: 86400, reversibility_enabled: true }
  const page = <OrganizationFreshness organization={organization()} />

  it('says that the instance defaults apply, and adds a rule without a project', async () => {
    stored.freshness = {
      source: 'instance',
      values: defaults,
      instance_defaults: defaults,
    }
    stored['freshness/rules'] = { rules: [] }
    client.POST.mockResolvedValue(respond({}))
    const user = open(page)
    expect(await screen.findByText('Using instance defaults')).toBeVisible()
    await user.click(screen.getByTestId('create-rule-button'))
    expect(screen.queryByLabelText('Project')).not.toBeInTheDocument()
    await user.click(screen.getByLabelText('Artifacts'))
    await user.click(screen.getByTestId('submit-rule-button'))
    await waitFor(() => {
      expect(client.POST).toHaveBeenCalledWith(`${ORG}/freshness/rules`, {
        params,
        body: {
          team_id: null,
          project_id: null,
          resource_types: ['artifact'],
          mediums: [],
          threshold_days: 90,
          enabled: true,
        },
      })
    })
  })

  it('shows and resets the organization’s settings, and lists its rules', async () => {
    stored.freshness = {
      source: 'organization',
      values: { interval_seconds: 3600, reversibility_enabled: true },
      instance_defaults: defaults,
    }
    stored['freshness/rules'] = {
      rules: [
        {
          id: 'r-1',
          organization_id: 'org-1',
          resource_types: ['memory'],
          mediums: [],
          threshold_days: 30,
          enabled: true,
        },
      ],
    }
    const user = open(page)
    expect(await screen.findByLabelText('Hourly')).toBeChecked()
    expect(
      screen.getByText(
        'Memories in any project not accessed via any medium for 30 days'
      )
    ).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Reset to defaults' }))
    await waitFor(() => {
      expect(client.DELETE).toHaveBeenCalledWith(`${ORG}/freshness`, { params })
    })
  })
})
