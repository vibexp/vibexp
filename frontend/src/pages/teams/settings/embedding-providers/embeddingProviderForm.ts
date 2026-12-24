import { z } from 'zod'

import type { EmbeddingProviderResponse } from '@/services/embeddingProviderService'

// Per-request batch size and timeout (#1665): the server's defaults and the
// bounds it enforces, mirrored so the form rejects what the API would.
export const DEFAULT_BATCH_SIZE = 32
export const MAX_BATCH_SIZE = 32
export const DEFAULT_REQUEST_TIMEOUT_SECONDS = 30
export const MIN_REQUEST_TIMEOUT_SECONDS = 5
export const MAX_REQUEST_TIMEOUT_SECONDS = 300

const WHOLE_NUMBER = 'Must be a whole number'

export const schema = z.object({
  name: z.string().trim().min(1, 'Name is required').max(255),
  provider_type: z.string().min(1, 'Provider type is required'),
  model: z.string().trim().min(1, 'Model is required').max(255),
  base_url: z.url('Must be a valid URL').trim(),
  api_key: z.string().optional(),
  concurrency: z.number().int(WHOLE_NUMBER).min(1, 'Must be at least 1'),
  batch_size: z
    .number('Must be a number')
    .int(WHOLE_NUMBER)
    .min(1, 'Must be at least 1')
    .max(MAX_BATCH_SIZE, `Must be at most ${String(MAX_BATCH_SIZE)}`),
  request_timeout_seconds: z
    .number('Must be a number')
    .int(WHOLE_NUMBER)
    .min(
      MIN_REQUEST_TIMEOUT_SECONDS,
      `Must be at least ${String(MIN_REQUEST_TIMEOUT_SECONDS)}`
    )
    .max(
      MAX_REQUEST_TIMEOUT_SECONDS,
      `Must be at most ${String(MAX_REQUEST_TIMEOUT_SECONDS)}`
    ),
  // Prefixes are NOT trimmed — asymmetric models expect a trailing space (e.g.
  // "query: "), which trimming would strip. Capped at 256 to match the backend.
  query_prefix: z.string().max(256, 'Must be at most 256 characters'),
  document_prefix: z.string().max(256, 'Must be at most 256 characters'),
  is_default: z.boolean(),
})

export type EmbeddingProviderFormValues = z.infer<typeof schema>

// identityChanged is true when an edit changes the model, base URL, or provider
// type — the fields that make existing embeddings incomparable. It gates the
// validate-on-save probe. Module-level (pure) to keep the dialog under the
// max-lines-per-function cap.
export function identityChanged(
  values: EmbeddingProviderFormValues,
  provider?: EmbeddingProviderResponse
) {
  return (
    !!provider &&
    (values.model.trim() !== provider.model ||
      values.base_url.trim() !== (provider.base_url ?? '') ||
      values.provider_type !== provider.provider_type)
  )
}

// reembedWillTrigger is true when an edit will wipe + re-index this team's
// embeddings: an identity change OR a document_prefix change (it alters the text
// every document is embedded with). A query_prefix change does NOT re-index — it
// affects only the query side — so it is intentionally excluded.
export function reembedWillTrigger(
  values: EmbeddingProviderFormValues,
  provider?: EmbeddingProviderResponse
) {
  return (
    identityChanged(values, provider) ||
    (!!provider && values.document_prefix !== (provider.document_prefix ?? ''))
  )
}
