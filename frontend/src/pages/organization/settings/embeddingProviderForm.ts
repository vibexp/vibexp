import { z } from 'zod'

import type {
  OrganizationEmbeddingProvider,
  UpdateOrganizationEmbeddingProviderRequest,
} from './embeddingProviderService'

// Per-request batch size and timeout (#1665): the server's defaults and the
// bounds it enforces, mirrored so the form rejects what the API would.
export const DEFAULT_CHUNK_SIZE = 1000
export const DEFAULT_CHUNK_OVERLAP = 200
export const MAX_CHUNK_SIZE = 100000
export const MAX_CONCURRENCY = 100
export const DEFAULT_BATCH_SIZE = 32
export const MAX_BATCH_SIZE = 32
export const DEFAULT_REQUEST_TIMEOUT_SECONDS = 30
export const MIN_REQUEST_TIMEOUT_SECONDS = 5
export const MAX_REQUEST_TIMEOUT_SECONDS = 300

const WHOLE_NUMBER = 'Must be a whole number'

const wholeNumber = (min: number, max: number) =>
  z
    .number('Must be a number')
    .int(WHOLE_NUMBER)
    .min(min, `Must be at least ${String(min)}`)
    .max(max, `Must be at most ${String(max)}`)

function hasNoCredentials(url: string): boolean {
  if (!URL.canParse(url)) return true
  const { username, password } = new URL(url)
  return username === '' && password === ''
}

export const schema = z
  .object({
    name: z.string().trim().min(1, 'Name is required').max(255),
    provider_type: z.string().min(1, 'Provider type is required'),
    model: z.string().trim().min(1, 'Model is required').max(255),
    base_url: z
      .url({
        protocol: /^https?$/,
        error: 'Must be a valid http or https URL',
      })
      .trim()
      .max(500, 'Must be at most 500 characters')
      .refine(hasNoCredentials, 'Must not contain a user name or password'),
    api_key: z.string().optional(),
    // Sends an empty key, which makes the server drop the stored one.
    remove_api_key: z.boolean(),
    chunk_size: wholeNumber(1, MAX_CHUNK_SIZE),
    chunk_overlap: wholeNumber(0, MAX_CHUNK_SIZE),
    concurrency: wholeNumber(1, MAX_CONCURRENCY),
    batch_size: wholeNumber(1, MAX_BATCH_SIZE),
    request_timeout_seconds: wholeNumber(
      MIN_REQUEST_TIMEOUT_SECONDS,
      MAX_REQUEST_TIMEOUT_SECONDS
    ),
    // Prefixes are NOT trimmed — asymmetric models expect a trailing space (e.g.
    // "query: "), which trimming would strip. Capped at 256 to match the backend.
    query_prefix: z.string().max(256, 'Must be at most 256 characters'),
    document_prefix: z.string().max(256, 'Must be at most 256 characters'),
  })
  .refine(values => values.chunk_overlap < values.chunk_size, {
    path: ['chunk_overlap'],
    message: 'Must be smaller than the chunk size',
  })

export type EmbeddingProviderFormValues = z.infer<typeof schema>

export const EMPTY_VALUES: EmbeddingProviderFormValues = {
  name: '',
  provider_type: 'openai_compatible',
  model: '',
  base_url: '',
  api_key: '',
  remove_api_key: false,
  chunk_size: DEFAULT_CHUNK_SIZE,
  chunk_overlap: DEFAULT_CHUNK_OVERLAP,
  concurrency: 1,
  batch_size: DEFAULT_BATCH_SIZE,
  request_timeout_seconds: DEFAULT_REQUEST_TIMEOUT_SECONDS,
  query_prefix: '',
  document_prefix: '',
}

export function toFormValues(
  provider: OrganizationEmbeddingProvider
): EmbeddingProviderFormValues {
  return {
    name: provider.name,
    provider_type: provider.provider_type,
    model: provider.model,
    base_url: provider.base_url,
    api_key: '',
    remove_api_key: false,
    chunk_size: provider.chunk_size,
    chunk_overlap: provider.chunk_overlap,
    concurrency: provider.concurrency,
    batch_size: provider.batch_size,
    request_timeout_seconds: provider.request_timeout_seconds,
    query_prefix: provider.query_prefix ?? '',
    document_prefix: provider.document_prefix ?? '',
  }
}

/** Whether the requests would go somewhere else than the stored key is for. */
export function destinationChanged(
  values: Pick<EmbeddingProviderFormValues, 'provider_type' | 'base_url'>,
  provider: OrganizationEmbeddingProvider
): boolean {
  return (
    values.provider_type !== provider.provider_type ||
    values.base_url.trim() !== provider.base_url
  )
}

export function modelChanged(
  values: EmbeddingProviderFormValues,
  provider?: OrganizationEmbeddingProvider
): boolean {
  return !!provider && values.model.trim() !== provider.model
}

/**
 * The key to send: the typed one, '' to store none, or undefined to keep the
 * stored one. With no stored key there is nothing to keep, and leaving the key
 * out would be rejected as soon as the destination changes.
 */
export function apiKeyToSend(
  values: EmbeddingProviderFormValues,
  provider?: OrganizationEmbeddingProvider
): string | undefined {
  if (values.remove_api_key) return ''
  const typed = values.api_key?.trim() ?? ''
  if (typed !== '') return typed
  return provider?.has_api_key ? undefined : ''
}

/** A stored key is only valid for the destination it was entered for. */
export function needsApiKey(
  values: EmbeddingProviderFormValues,
  provider?: OrganizationEmbeddingProvider
): boolean {
  return (
    !!provider &&
    destinationChanged(values, provider) &&
    apiKeyToSend(values, provider) === undefined
  )
}

export function toRequest(
  values: EmbeddingProviderFormValues,
  provider?: OrganizationEmbeddingProvider
): UpdateOrganizationEmbeddingProviderRequest {
  const apiKey = apiKeyToSend(values, provider)
  return {
    name: values.name.trim(),
    provider_type: values.provider_type,
    model: values.model.trim(),
    base_url: values.base_url.trim(),
    chunk_size: values.chunk_size,
    chunk_overlap: values.chunk_overlap,
    concurrency: values.concurrency,
    batch_size: values.batch_size,
    request_timeout_seconds: values.request_timeout_seconds,
    // Verbatim: a trailing space is part of the prefix.
    query_prefix: values.query_prefix,
    document_prefix: values.document_prefix,
    ...(apiKey === undefined ? {} : { api_key: apiKey }),
  }
}
