import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { MockedFunction } from 'vitest'

import { toast } from '@/lib/toast'

import { organizationEmbeddingService } from '../embeddingProviderService'
import { OrganizationEmbeddingDialog } from '../OrganizationEmbeddingDialog'
import { embeddingProvider } from './embeddingFixtures'

vi.mock('../embeddingProviderService', () => ({
  organizationEmbeddingService: { validate: vi.fn() },
}))

vi.mock('@/lib/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const mockedValidate = vi.mocked(organizationEmbeddingService.validate)
const mockedToastError = toast.error as MockedFunction<typeof toast.error>

const fillValidForm = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.type(
    screen.getByPlaceholderText('e.g., OpenAI Embeddings'),
    'My Provider'
  )
  await user.type(
    screen.getByPlaceholderText('e.g., text-embedding-3-small'),
    'text-embedding-3-small'
  )
  await user.type(
    screen.getByPlaceholderText('https://api.openai.com/v1'),
    'https://api.openai.com/v1'
  )
  await user.type(screen.getByPlaceholderText('Enter API key'), 'sk-test')
}

const renderDialog = (onSubmit = vi.fn().mockResolvedValue(undefined)) => {
  render(
    <OrganizationEmbeddingDialog
      organizationId="org-1"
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

describe('OrganizationEmbeddingDialog', () => {
  it('validates on save and submits when the provider returns 1024 dims', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({
      is_valid: true,
      message: 'ok',
      details: { dimension: 1024 },
    })
    const onSubmit = renderDialog()

    await fillValidForm(user)
    await user.click(screen.getByRole('button', { name: 'Add provider' }))

    await waitFor(() => {
      expect(mockedValidate).toHaveBeenCalledWith(
        'org-1',
        expect.objectContaining({ model: 'text-embedding-3-small' })
      )
    })
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({ model: 'text-embedding-3-small' })
    )
  })

  it('defaults concurrency to 1 and threads an edited value into submit', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    const onSubmit = renderDialog()

    const concurrency = screen.getByLabelText('Concurrency')
    expect(concurrency).toHaveValue(1)

    await fillValidForm(user)
    await user.clear(concurrency)
    await user.type(concurrency, '4')
    await user.click(screen.getByRole('button', { name: 'Add provider' }))

    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledWith(
        expect.objectContaining({ concurrency: 4 })
      )
    })
  })

  it('defaults batch size and request timeout and sends edited values to the probe and submit', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    const onSubmit = renderDialog()

    const batchSize = screen.getByLabelText('Batch size')
    const timeout = screen.getByLabelText('Request timeout (seconds)')
    expect(batchSize).toHaveValue(32)
    expect(timeout).toHaveValue(30)

    await fillValidForm(user)
    await user.clear(batchSize)
    await user.type(batchSize, '8')
    await user.clear(timeout)
    await user.type(timeout, '120')
    await user.click(screen.getByRole('button', { name: 'Add provider' }))

    const expected = expect.objectContaining({
      batch_size: 8,
      request_timeout_seconds: 120,
    })
    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledWith(expected)
    })
    expect(mockedValidate).toHaveBeenCalledWith('org-1', expected)
  })

  // The inputs carry the server's bounds as min/max, so the browser refuses to
  // submit an out-of-range value; the zod schema enforces the same bounds for
  // any submit that bypasses native validation.
  it.each([
    ['Batch size', '0'],
    ['Batch size', '33'],
    ['Request timeout (seconds)', '4'],
    ['Request timeout (seconds)', '301'],
  ])('refuses to submit %s = %s', async (label, value) => {
    const user = userEvent.setup()
    const onSubmit = renderDialog()

    await fillValidForm(user)
    const input = screen.getByLabelText(label)
    await user.clear(input)
    await user.type(input, value)
    await user.click(screen.getByRole('button', { name: 'Add provider' }))

    expect(input).toBeInvalid()
    expect(mockedValidate).not.toHaveBeenCalled()
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('blocks submit and shows an error when validation fails', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({
      is_valid: false,
      message: 'Provider must return 1024-dimensional embeddings',
    })
    const onSubmit = renderDialog()

    await fillValidForm(user)
    await user.click(screen.getByRole('button', { name: 'Add provider' }))

    await waitFor(() => {
      expect(mockedToastError).toHaveBeenCalledWith(
        'Provider must return 1024-dimensional embeddings',
        expect.anything()
      )
    })
    expect(onSubmit).not.toHaveBeenCalled()
  })

  const existingProvider = embeddingProvider({
    name: 'Existing',
    concurrency: 5,
    batch_size: 8,
    request_timeout_seconds: 120,
  })

  it('prefills concurrency from the provider on edit', () => {
    render(
      <OrganizationEmbeddingDialog
        organizationId="org-1"
        open
        onOpenChange={vi.fn()}
        submitting={false}
        provider={existingProvider}
        onSubmit={vi.fn()}
      />
    )
    expect(screen.getByLabelText('Concurrency')).toHaveValue(5)
    expect(screen.getByLabelText('Batch size')).toHaveValue(8)
    expect(screen.getByLabelText('Request timeout (seconds)')).toHaveValue(120)
  })

  it('prefills an edit, and opens empty for a new provider afterwards', () => {
    const props = {
      organizationId: 'org-1',
      onOpenChange: vi.fn(),
      submitting: false,
      onSubmit: vi.fn(),
    }
    const { rerender } = render(
      <OrganizationEmbeddingDialog
        {...props}
        open
        provider={existingProvider}
      />
    )
    const name = () => screen.getByPlaceholderText('e.g., OpenAI Embeddings')
    const model = () =>
      screen.getByPlaceholderText('e.g., text-embedding-3-small')
    const baseUrl = () =>
      screen.getByPlaceholderText('https://api.openai.com/v1')
    expect(name()).toHaveValue(existingProvider.name)
    expect(model()).toHaveValue(existingProvider.model)
    expect(baseUrl()).toHaveValue(existingProvider.base_url)

    rerender(<OrganizationEmbeddingDialog {...props} open={false} />)
    rerender(<OrganizationEmbeddingDialog {...props} open />)

    expect(name()).toHaveValue('')
    expect(model()).toHaveValue('')
    expect(baseUrl()).toHaveValue('')
  })

  it('skips validation on a name-only edit (identity unchanged)', async () => {
    const user = userEvent.setup()
    const onSubmit = vi.fn().mockResolvedValue(undefined)
    render(
      <OrganizationEmbeddingDialog
        organizationId="org-1"
        open
        onOpenChange={vi.fn()}
        submitting={false}
        provider={existingProvider}
        onSubmit={onSubmit}
      />
    )

    const name = screen.getByPlaceholderText('e.g., OpenAI Embeddings')
    await user.clear(name)
    await user.type(name, 'Renamed')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalled()
    })
    expect(mockedValidate).not.toHaveBeenCalled()
  })

  it('confirms, then validates, when the model changes on edit', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    const onSubmit = vi.fn().mockResolvedValue(undefined)
    render(
      <OrganizationEmbeddingDialog
        organizationId="org-1"
        open
        onOpenChange={vi.fn()}
        submitting={false}
        provider={existingProvider}
        onSubmit={onSubmit}
      />
    )

    const model = screen.getByPlaceholderText('e.g., text-embedding-3-small')
    await user.clear(model)
    await user.type(model, 'text-embedding-3-large')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    // A model change first prompts a confirmation; nothing runs yet.
    const confirm = await screen.findByRole('button', {
      name: 'Change model',
    })
    expect(mockedValidate).not.toHaveBeenCalled()

    await user.click(confirm)

    await waitFor(() => {
      expect(mockedValidate).toHaveBeenCalledWith(
        'org-1',
        expect.objectContaining({ model: 'text-embedding-3-large' })
      )
    })
    expect(onSubmit).toHaveBeenCalled()
  })

  it('applies a family preset to both prefix fields and submits them verbatim', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    const onSubmit = renderDialog()

    await fillValidForm(user)
    // The E5 preset sets query "query: " and document "passage: " (trailing
    // spaces are significant and must be preserved, not trimmed).
    await user.click(screen.getByRole('button', { name: 'E5' }))

    expect(screen.getByLabelText('Query prefix')).toHaveValue('query: ')
    expect(screen.getByLabelText('Document prefix')).toHaveValue('passage: ')

    await user.click(screen.getByRole('button', { name: 'Add provider' }))

    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledWith(
        expect.objectContaining({
          query_prefix: 'query: ',
          document_prefix: 'passage: ',
        })
      )
    })
  })

  const renderEdit = (onSubmit = vi.fn().mockResolvedValue(undefined)) => {
    render(
      <OrganizationEmbeddingDialog
        organizationId="org-1"
        open
        onOpenChange={vi.fn()}
        submitting={false}
        provider={existingProvider}
        onSubmit={onSubmit}
      />
    )
    return onSubmit
  }

  it('asks for the key again when the base URL changes, before any request', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    const onSubmit = renderEdit()

    const baseUrl = screen.getByPlaceholderText('https://api.openai.com/v1')
    await user.clear(baseUrl)
    await user.type(baseUrl, 'https://other.test/v1')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    expect(
      await screen.findByText('Enter the API key for the new base URL')
    ).toBeInTheDocument()
    expect(mockedValidate).not.toHaveBeenCalled()

    await user.type(
      screen.getByPlaceholderText('Leave blank to keep current key'),
      'sk-new'
    )
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledWith(
        expect.objectContaining({
          base_url: 'https://other.test/v1',
          api_key: 'sk-new',
        })
      )
    })
  })

  it('removes the stored key when asked to', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    const onSubmit = renderEdit()

    await user.click(screen.getByLabelText('Remove the stored key'))
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledWith(
        expect.objectContaining({ api_key: '' })
      )
    })
    expect(mockedValidate).toHaveBeenCalledWith(
      'org-1',
      expect.objectContaining({ api_key: '' })
    )
  })

  it('tests the connection without saving', async () => {
    const user = userEvent.setup()
    mockedValidate.mockResolvedValue({ is_valid: true, message: 'ok' })
    const onSubmit = renderEdit()

    await user.click(screen.getByRole('button', { name: 'Test connection' }))

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith('The provider works')
    })
    expect(mockedValidate).toHaveBeenCalledWith(
      'org-1',
      // The stored key is used by leaving it out.
      expect.objectContaining({
        model: existingProvider.model,
        api_key: undefined,
      })
    )
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('saves nothing when it is closed during the test', async () => {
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
    render(
      <OrganizationEmbeddingDialog
        organizationId="org-1"
        open
        onOpenChange={onOpenChange}
        submitting={false}
        onSubmit={onSubmit}
      />
    )
    await fillValidForm(user)
    await user.click(screen.getByRole('button', { name: 'Add provider' }))
    await user.keyboard('{Escape}')
    expect(onOpenChange).toHaveBeenCalledWith(false)

    await act(async () => {
      answer({ is_valid: true, message: 'ok' })
      await Promise.resolve()
    })
    expect(onSubmit).not.toHaveBeenCalled()
  })
})
