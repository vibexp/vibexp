import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { MockedFunction } from 'vitest'

import { toast } from '@/lib/toast'
import { teamModelProviderApi } from '@/services/modelProviderApi'
import { modelProviderService } from '@/services/modelProviderService'

import { ModelProviderDialog } from './ModelProviderDialog'

vi.mock('@/services/modelProviderService', async () => ({
  // Keep any other exports real; only the service singleton is mocked so
  // validate-on-save can be asserted.
  ...(await vi.importActual('@/services/modelProviderService')),
  modelProviderService: {
    validateModelProvider: vi.fn(),
    listProviderModels: vi.fn(),
  },
}))

// The real combobox (Popover + cmdk) is covered by ModelCombobox.test.tsx,
// outside a Dialog: Radix popper primitives inside a Dialog are the jsdom
// heap trap. Here a plain stub stands in so the dialog's wiring is testable.
vi.mock('./ModelCombobox', () => ({
  ModelCombobox: ({
    value,
    onChange,
    models,
  }: {
    value: string
    onChange: (model: string) => void
    models: { id: string }[]
  }) => (
    <div data-testid="model-combobox" data-value={value}>
      {models.map(model => (
        <button
          key={model.id}
          type="button"
          onClick={() => {
            onChange(model.id)
          }}
        >
          pick {model.id}
        </button>
      ))}
    </div>
  ),
}))

vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

// Radix Select relies on browser APIs jsdom doesn't implement.
beforeAll(() => {
  Element.prototype.scrollIntoView = vi.fn()
  Element.prototype.hasPointerCapture = vi.fn()
  Element.prototype.releasePointerCapture = vi.fn()
})

const api = teamModelProviderApi('team-1')

const mockedValidate =
  modelProviderService.validateModelProvider as MockedFunction<
    typeof modelProviderService.validateModelProvider
  >
const mockedListModels =
  modelProviderService.listProviderModels as MockedFunction<
    typeof modelProviderService.listProviderModels
  >
const mockedToastError = toast.error as MockedFunction<typeof toast.error>

const fillValidForm = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.type(
    screen.getByPlaceholderText('e.g., OpenAI GPT-4o'),
    'My Provider'
  )
  await user.type(
    screen.getByPlaceholderText('e.g., gpt-4o-mini'),
    'gpt-4o-mini'
  )
  await user.type(
    screen.getByPlaceholderText('https://api.openai.com/v1'),
    'https://api.openai.com/v1'
  )
  await user.type(screen.getByPlaceholderText('Enter API key'), 'sk-test')
}

const renderDialog = (onSubmit = vi.fn().mockResolvedValue(undefined)) => {
  render(
    <ModelProviderDialog
      api={api}
      open
      onOpenChange={vi.fn()}
      submitting={false}
      onSubmit={onSubmit}
    />
  )
  return onSubmit
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('ModelProviderDialog', () => {
  it('shows the model field and a masked (password) API key input', () => {
    renderDialog()
    expect(screen.getByPlaceholderText('e.g., gpt-4o-mini')).toBeInTheDocument()
    expect(screen.getByPlaceholderText('Enter API key')).toHaveAttribute(
      'type',
      'password'
    )
  })

  it('validates on save and submits when the provider is valid', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    const onSubmit = renderDialog()

    await fillValidForm(user)
    await user.click(screen.getByRole('button', { name: 'Add provider' }))

    await waitFor(() => {
      expect(mockedValidate).toHaveBeenCalledWith(
        'team-1',
        expect.objectContaining({ model: 'gpt-4o-mini' })
      )
    })
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({ model: 'gpt-4o-mini' })
    )
  })

  it('blocks submit and shows an error when validation fails', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({
      is_valid: false,
      message: 'Could not reach the provider',
    })
    const onSubmit = renderDialog()

    await fillValidForm(user)
    await user.click(screen.getByRole('button', { name: 'Add provider' }))

    await waitFor(() => {
      expect(mockedToastError).toHaveBeenCalledWith(
        'Could not reach the provider',
        expect.anything()
      )
    })
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('prefills the Base URL when a preset is selected', async () => {
    const user = userEvent.setup()
    renderDialog()

    await user.click(screen.getByRole('button', { name: 'Groq' }))

    expect(
      screen.getByPlaceholderText('https://api.openai.com/v1')
    ).toHaveValue('https://api.groq.com/openai/v1')
  })

  const existingProvider = {
    id: 'p1',
    user_id: 'u1',
    name: 'Existing',
    provider_type: 'openai_compatible',
    model: 'gpt-4o-mini',
    is_default: false,
    base_url: 'https://api.openai.com/v1',
    configuration: '{}',
    has_api_key: true,
    inherited: false,
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
    version: 1,
  }

  it('prefills an edit, and opens empty for a new provider afterwards', () => {
    const props = {
      api,
      onOpenChange: vi.fn(),
      submitting: false,
      onSubmit: vi.fn(),
    }
    const { rerender } = render(
      <ModelProviderDialog
        {...props}
        open
        provider={{ ...existingProvider, is_default: true }}
      />
    )
    const name = () => screen.getByPlaceholderText('e.g., OpenAI GPT-4o')
    const model = () => screen.getByPlaceholderText('e.g., gpt-4o-mini')
    const baseUrl = () =>
      screen.getByPlaceholderText('https://api.openai.com/v1')
    expect(name()).toHaveValue(existingProvider.name)
    expect(model()).toHaveValue(existingProvider.model)
    expect(baseUrl()).toHaveValue(existingProvider.base_url)
    expect(screen.getByLabelText('Use as default')).toBeChecked()

    rerender(<ModelProviderDialog {...props} open={false} />)
    rerender(<ModelProviderDialog {...props} open />)

    expect(name()).toHaveValue('')
    expect(model()).toHaveValue('')
    expect(baseUrl()).toHaveValue('')
    expect(screen.getByLabelText('Use as default')).not.toBeChecked()
  })

  it('skips validation on a name-only edit (identity unchanged)', async () => {
    const user = userEvent.setup()
    const onSubmit = vi.fn().mockResolvedValue(undefined)
    render(
      <ModelProviderDialog
        api={api}
        open
        onOpenChange={vi.fn()}
        submitting={false}
        provider={existingProvider}
        onSubmit={onSubmit}
      />
    )

    const name = screen.getByPlaceholderText('e.g., OpenAI GPT-4o')
    await user.clear(name)
    await user.type(name, 'Renamed')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalled()
    })
    expect(mockedValidate).not.toHaveBeenCalled()
  })

  it('validates when the model changes on edit', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({
      is_valid: false,
      message: 'unauthorized',
    })
    const onSubmit = vi.fn().mockResolvedValue(undefined)
    render(
      <ModelProviderDialog
        api={api}
        open
        onOpenChange={vi.fn()}
        submitting={false}
        provider={existingProvider}
        onSubmit={onSubmit}
      />
    )

    const model = screen.getByPlaceholderText('e.g., gpt-4o-mini')
    await user.clear(model)
    await user.type(model, 'gpt-4o')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    // The probe runs without the stored key; only its failure asks for it.
    expect(
      await screen.findByText(/The test runs without the stored key/)
    ).toBeInTheDocument()
    expect(onSubmit).not.toHaveBeenCalled()

    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    await user.type(
      screen.getByPlaceholderText('Leave blank to keep current key'),
      'sk-again'
    )
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    await waitFor(() => {
      expect(mockedValidate).toHaveBeenCalledWith(
        'team-1',
        expect.objectContaining({ model: 'gpt-4o' })
      )
    })
    expect(onSubmit).toHaveBeenCalled()
  })

  it('asks for the key before testing a new endpoint, and lists its models without the removed one', async () => {
    const user = userEvent.setup()
    mockedListModels.mockResolvedValue({ supported: true, models: [] })
    render(
      <ModelProviderDialog
        api={api}
        open
        onOpenChange={vi.fn()}
        submitting={false}
        provider={existingProvider}
        onSubmit={vi.fn()}
      />
    )
    const baseUrl = screen.getByPlaceholderText('https://api.openai.com/v1')
    await user.clear(baseUrl)
    await user.type(baseUrl, 'http://localhost:11434/v1')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    expect(
      await screen.findByText('Enter the API key for the new endpoint')
    ).toBeInTheDocument()
    expect(mockedValidate).not.toHaveBeenCalled()

    await user.click(screen.getByLabelText('Remove the stored key'))
    await user.click(screen.getByRole('button', { name: 'Load models' }))
    expect(mockedListModels).toHaveBeenCalledWith('team-1', {
      provider_type: 'openai_compatible',
      base_url: 'http://localhost:11434/v1',
    })
  })

  it('saves nothing when it is closed during the test, and stays open during a save', async () => {
    const user = userEvent.setup()
    let answer: (result: { is_valid: boolean; message: string }) => void = () =>
      undefined
    mockedValidate.mockReturnValue(
      new Promise(resolve => {
        answer = resolve
      })
    )
    const onSubmit = vi.fn()
    const onOpenChange = vi.fn()
    const props = { api, open: true, onOpenChange, onSubmit }
    const { rerender } = render(
      <ModelProviderDialog {...props} submitting={false} />
    )
    await fillValidForm(user)
    await user.click(screen.getByRole('button', { name: 'Add provider' }))
    await user.keyboard('{Escape}')
    expect(onOpenChange).toHaveBeenCalledExactlyOnceWith(false)
    await act(async () => {
      answer({ is_valid: true, message: 'ok' })
      await Promise.resolve()
    })
    expect(onSubmit).not.toHaveBeenCalled()

    rerender(<ModelProviderDialog {...props} submitting />)
    await user.keyboard('{Escape}')
    expect(onOpenChange).toHaveBeenCalledOnce()
  })

  it('moves to an endpoint without a key by removing the stored one', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    const onSubmit = vi.fn().mockResolvedValue(undefined)
    render(
      <ModelProviderDialog
        api={api}
        open
        onOpenChange={vi.fn()}
        submitting={false}
        provider={existingProvider}
        onSubmit={onSubmit}
      />
    )

    const baseUrl = screen.getByPlaceholderText('https://api.openai.com/v1')
    await user.clear(baseUrl)
    await user.type(baseUrl, 'http://localhost:11434/v1')
    await user.click(screen.getByLabelText('Remove the stored key'))
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledWith(
        expect.objectContaining({
          base_url: 'http://localhost:11434/v1',
          api_key: '',
        })
      )
    })
  })

  it('leaves is_default to the server unless it is ticked for a new provider', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    const onSubmit = renderDialog()

    await fillValidForm(user)
    await user.click(screen.getByRole('button', { name: 'Add provider' }))
    await waitFor(() => {
      expect(onSubmit).toHaveBeenLastCalledWith(
        expect.objectContaining({ is_default: undefined })
      )
    })

    await user.click(screen.getByLabelText('Use as default'))
    await user.click(screen.getByRole('button', { name: 'Add provider' }))
    await waitFor(() => {
      expect(onSubmit).toHaveBeenLastCalledWith(
        expect.objectContaining({ is_default: true })
      )
    })
  })

  // -------------------------------------------------------------------------
  // #1076 — on-demand model listing
  // -------------------------------------------------------------------------

  const loadModelsButton = () => screen.getByRole('button', { name: /models$/ })

  const typeCreateConfig = async (user: ReturnType<typeof userEvent.setup>) => {
    await user.type(
      screen.getByPlaceholderText('https://api.openai.com/v1'),
      'https://api.openai.com/v1'
    )
    await user.type(screen.getByPlaceholderText('Enter API key'), 'sk-test')
  }

  it('keeps Load models disabled until the base URL is a valid URL', async () => {
    const user = userEvent.setup()
    renderDialog()

    expect(screen.getByRole('button', { name: 'Load models' })).toBeDisabled()
    await user.type(
      screen.getByPlaceholderText('https://api.openai.com/v1'),
      'https://api.openai.com/v1'
    )
    expect(screen.getByRole('button', { name: 'Load models' })).toBeEnabled()
    expect(mockedListModels).not.toHaveBeenCalled()
  })

  it('loads models before saving and submits the picked one (create)', async () => {
    const user = userEvent.setup()
    mockedListModels.mockResolvedValue({
      supported: true,
      models: [{ id: 'gpt-4o' }, { id: 'gpt-4o-mini', owned_by: 'openai' }],
    })
    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    const onSubmit = renderDialog()

    await user.type(
      screen.getByPlaceholderText('e.g., OpenAI GPT-4o'),
      'My Provider'
    )
    await typeCreateConfig(user)
    await user.click(screen.getByRole('button', { name: 'Load models' }))

    expect(await screen.findByTestId('model-combobox')).toBeInTheDocument()
    expect(mockedListModels).toHaveBeenCalledTimes(1)
    expect(mockedListModels).toHaveBeenCalledWith('team-1', {
      provider_type: 'openai_compatible',
      base_url: 'https://api.openai.com/v1',
      api_key: 'sk-test',
    })
    expect(
      screen.queryByPlaceholderText('e.g., gpt-4o-mini')
    ).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'pick gpt-4o' }))
    await user.click(screen.getByRole('button', { name: 'Add provider' }))

    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledWith(
        expect.objectContaining({ model: 'gpt-4o' })
      )
    })
  })

  it('falls back to the text input with a note when the endpoint does not list models', async () => {
    const user = userEvent.setup()
    mockedListModels.mockResolvedValue({ supported: false, models: [] })
    renderDialog()

    await typeCreateConfig(user)
    await user.click(screen.getByRole('button', { name: 'Load models' }))

    expect(
      await screen.findByText(
        "This endpoint doesn't list models — enter the model id manually."
      )
    ).toBeInTheDocument()
    expect(screen.getByPlaceholderText('e.g., gpt-4o-mini')).toBeInTheDocument()
    expect(screen.queryByTestId('model-list-error')).not.toBeInTheDocument()
  })

  it.each([
    ['connection_failed', "Couldn't reach the provider."],
    ['unauthorized', 'The provider rejected the API key.'],
    [
      'misconfigured_provider',
      "The provider's response wasn't understood — check the base URL.",
    ],
    ['destination_not_allowed', "This base URL isn't allowed by the server."],
  ] as const)(
    'shows a fixed sentence for the %s failure and retries',
    async (category, sentence) => {
      const user = userEvent.setup()
      mockedListModels.mockResolvedValue({
        supported: false,
        models: [],
        message: category,
      })
      renderDialog()

      await typeCreateConfig(user)
      await user.click(screen.getByRole('button', { name: 'Load models' }))

      const error = await screen.findByTestId('model-list-error')
      expect(error).toHaveTextContent(sentence)
      expect(error).not.toHaveTextContent(category)

      await user.click(screen.getByRole('button', { name: 'Retry' }))
      await waitFor(() => {
        expect(mockedListModels).toHaveBeenCalledTimes(2)
      })
    }
  )

  it('shows a generic message on a thrown request and still saves a typed model', async () => {
    const user = userEvent.setup()
    mockedListModels.mockRejectedValue(new Error('403'))
    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    const onSubmit = renderDialog()

    await fillValidForm(user)
    await user.click(screen.getByRole('button', { name: 'Load models' }))

    expect(await screen.findByTestId('model-list-error')).toHaveTextContent(
      "Couldn't load models."
    )
    await user.click(screen.getByRole('button', { name: 'Add provider' }))

    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledWith(
        expect.objectContaining({ model: 'gpt-4o-mini' })
      )
    })
  })

  it('edit mode sends the saved provider and omits a blank key', async () => {
    const user = userEvent.setup()
    mockedListModels.mockResolvedValue({ supported: true, models: [] })
    render(
      <ModelProviderDialog
        api={api}
        open
        onOpenChange={vi.fn()}
        submitting={false}
        provider={existingProvider}
        onSubmit={vi.fn()}
      />
    )

    await user.click(screen.getByRole('button', { name: 'Load models' }))

    await waitFor(() => {
      expect(mockedListModels).toHaveBeenCalledWith('team-1', {
        provider_type: 'openai_compatible',
        base_url: 'https://api.openai.com/v1',
        provider_id: 'p1',
      })
    })
    expect(await screen.findByTestId('model-combobox')).toHaveAttribute(
      'data-value',
      'gpt-4o-mini'
    )
  })

  it('drops a loaded list when the base URL changes, keeping the model', async () => {
    const user = userEvent.setup()
    mockedListModels.mockResolvedValue({
      supported: true,
      models: [{ id: 'gpt-4o' }],
    })
    renderDialog()

    await typeCreateConfig(user)
    await user.click(screen.getByRole('button', { name: 'Load models' }))
    await user.click(await screen.findByRole('button', { name: 'pick gpt-4o' }))

    await user.type(
      screen.getByPlaceholderText('https://api.openai.com/v1'),
      '/x'
    )

    expect(screen.queryByTestId('model-combobox')).not.toBeInTheDocument()
    expect(screen.getByPlaceholderText('e.g., gpt-4o-mini')).toHaveValue(
      'gpt-4o'
    )
    expect(loadModelsButton()).toHaveTextContent('Load models')
  })
})
