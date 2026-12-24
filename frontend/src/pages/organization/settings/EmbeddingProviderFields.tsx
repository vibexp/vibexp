import type { Control, UseFormReturn } from 'react-hook-form'

import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Textarea } from '@/components/ui/textarea'

import type { EmbeddingProviderFormValues } from './embeddingProviderForm'
import {
  MAX_BATCH_SIZE,
  MAX_CHUNK_SIZE,
  MAX_CONCURRENCY,
  MAX_REQUEST_TIMEOUT_SECONDS,
  MIN_REQUEST_TIMEOUT_SECONDS,
} from './embeddingProviderForm'
import { NumberField } from './NumberField'

// RequestFields renders the per-request settings: how many requests run at once,
// how many chunks each carries and how long each may take (#1665). Extracted to
// keep the dialog component under the max-lines-per-function cap.
export function RequestFields({
  control,
}: Readonly<{
  control: Control<EmbeddingProviderFormValues>
}>) {
  return (
    <>
      <NumberField
        control={control}
        name="chunk_size"
        label="Chunk size"
        description="Characters in each piece a document is split into."
        min={1}
        max={MAX_CHUNK_SIZE}
      />
      <NumberField
        control={control}
        name="chunk_overlap"
        label="Chunk overlap"
        description="Characters neighbouring pieces share. Smaller than the chunk size."
        min={0}
      />
      <NumberField
        control={control}
        name="concurrency"
        label="Concurrency"
        description="Max simultaneous embedding requests to this provider; keep at 1 for single-threaded providers."
        min={1}
        max={MAX_CONCURRENCY}
      />
      <NumberField
        control={control}
        name="batch_size"
        label="Batch size"
        description={`Chunks per embedding request (1–${String(MAX_BATCH_SIZE)}). Lower for slow or CPU-only providers.`}
        min={1}
        max={MAX_BATCH_SIZE}
      />
      <NumberField
        control={control}
        name="request_timeout_seconds"
        label="Request timeout (seconds)"
        description={`Time allowed per embedding request (${String(MIN_REQUEST_TIMEOUT_SECONDS)}–${String(MAX_REQUEST_TIMEOUT_SECONDS)}). Raise for slow or CPU-only providers.`}
        min={MIN_REQUEST_TIMEOUT_SECONDS}
        max={MAX_REQUEST_TIMEOUT_SECONDS}
      />
    </>
  )
}

// PREFIX_PRESETS are one-click instruction prefixes for known asymmetric model
// families. Each sets BOTH sides at once (query and document), since a family
// prescribes both. "None" clears them (symmetric models / current default).
const PREFIX_PRESETS: {
  label: string
  query: string
  document: string
}[] = [
  {
    label: 'mxbai / BGE (English)',
    query: 'Represent this sentence for searching relevant passages: ',
    document: '',
  },
  { label: 'E5', query: 'query: ', document: 'passage: ' },
  { label: 'None', query: '', document: '' },
]

// PrefixFields renders the query/document instruction-prefix inputs plus the
// per-family preset chips. Extracted to keep the dialog component under the
// max-lines-per-function cap. Preset chips are used
// instead of a Select because a Radix Select inside a Dialog crashes jsdom.
export function PrefixFields({
  form,
}: Readonly<{
  form: UseFormReturn<EmbeddingProviderFormValues>
}>) {
  return (
    <div className="space-y-3 sm:col-span-2">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-sm text-muted-foreground">Presets:</span>
        {PREFIX_PRESETS.map(preset => (
          <Button
            key={preset.label}
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              form.setValue('query_prefix', preset.query, {
                shouldDirty: true,
              })
              form.setValue('document_prefix', preset.document, {
                shouldDirty: true,
              })
            }}
          >
            {preset.label}
          </Button>
        ))}
      </div>
      <FormField
        control={form.control}
        name="query_prefix"
        render={({ field }) => (
          <FormItem>
            <FormLabel>Query prefix</FormLabel>
            <FormControl>
              <Textarea
                {...field}
                rows={2}
                placeholder="e.g., Represent this sentence for searching relevant passages: "
              />
            </FormControl>
            <FormDescription>
              Prepended to search queries before embedding. Leave empty for
              symmetric models.
            </FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />
      <FormField
        control={form.control}
        name="document_prefix"
        render={({ field }) => (
          <FormItem>
            <FormLabel>Document prefix</FormLabel>
            <FormControl>
              <Textarea {...field} rows={2} placeholder="e.g., passage: " />
            </FormControl>
            <FormDescription>
              Prepended to document chunks before embedding. Changing it applies
              to documents embedded from then on.
            </FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />
    </div>
  )
}
