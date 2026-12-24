import { zodResolver } from '@hookform/resolvers/zod'
import { Loader2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import type { UseFormReturn } from 'react-hook-form'
import { useForm } from 'react-hook-form'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { toast } from '@/lib/toast'
import { EMBEDDING_VECTOR_DIMENSIONS } from '@/services/embeddingProviderService'

import { PrefixFields, RequestFields } from './EmbeddingProviderFields'
import type { EmbeddingProviderFormValues } from './embeddingProviderForm'
import {
  apiKeyToSend,
  destinationChanged,
  EMPTY_VALUES,
  modelChanged,
  needsApiKey,
  schema,
  toFormValues,
  toRequest,
} from './embeddingProviderForm'
import type {
  OrganizationEmbeddingProvider,
  UpdateOrganizationEmbeddingProviderRequest,
} from './embeddingProviderService'
import { organizationEmbeddingService } from './embeddingProviderService'

type ProviderForm = UseFormReturn<EmbeddingProviderFormValues>

function ConnectionFields({ form }: Readonly<{ form: ProviderForm }>) {
  return (
    <>
      <FormField
        control={form.control}
        name="name"
        render={({ field }) => (
          <FormItem>
            <FormLabel>Name</FormLabel>
            <FormControl>
              <Input {...field} placeholder="e.g., OpenAI Embeddings" />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <FormField
        control={form.control}
        name="provider_type"
        render={({ field }) => (
          <FormItem>
            <FormLabel>Provider type</FormLabel>
            <Select value={field.value} onValueChange={field.onChange}>
              <FormControl>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
              </FormControl>
              <SelectContent>
                <SelectItem value="openai_compatible">
                  OpenAI-compatible
                </SelectItem>
              </SelectContent>
            </Select>
            <FormMessage />
          </FormItem>
        )}
      />
      <FormField
        control={form.control}
        name="model"
        render={({ field }) => (
          <FormItem>
            <FormLabel>Model</FormLabel>
            <FormControl>
              <Input {...field} placeholder="e.g., text-embedding-3-small" />
            </FormControl>
            <FormDescription>
              Must return {EMBEDDING_VECTOR_DIMENSIONS}-dimensional vectors.
            </FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />
      <FormField
        control={form.control}
        name="base_url"
        render={({ field }) => (
          <FormItem>
            <FormLabel>Base URL</FormLabel>
            <FormControl>
              <Input {...field} placeholder="https://api.openai.com/v1" />
            </FormControl>
            <FormDescription>
              The OpenAI-compatible endpoint base URL.
            </FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />
    </>
  )
}

function ApiKeyFields({
  form,
  hasStoredKey,
}: Readonly<{ form: ProviderForm; hasStoredKey: boolean }>) {
  const removing = form.watch('remove_api_key')
  return (
    <div className="space-y-3 sm:col-span-2">
      <FormField
        control={form.control}
        name="api_key"
        render={({ field }) => (
          <FormItem>
            <FormLabel>API key</FormLabel>
            <FormControl>
              <Input
                {...field}
                type="password"
                disabled={removing}
                placeholder={
                  hasStoredKey
                    ? 'Leave blank to keep current key'
                    : 'Enter API key'
                }
              />
            </FormControl>
            {!hasStoredKey && (
              <FormDescription>
                Leave blank for a provider that needs none.
              </FormDescription>
            )}
            <FormMessage />
          </FormItem>
        )}
      />
      {hasStoredKey && (
        <FormField
          control={form.control}
          name="remove_api_key"
          render={({ field }) => (
            <FormItem className="flex flex-row items-center gap-2 space-y-0">
              <FormControl>
                <Checkbox
                  checked={field.value}
                  onCheckedChange={value => {
                    field.onChange(value === true)
                    form.clearErrors('api_key')
                  }}
                />
              </FormControl>
              <FormLabel>Remove the stored key</FormLabel>
            </FormItem>
          )}
        />
      )}
    </div>
  )
}

/** Runs the connection test and says how it went. */
function useConnectionTest(
  organizationId: string,
  provider?: OrganizationEmbeddingProvider
) {
  const [testing, setTesting] = useState(false)

  const test = async (
    values: EmbeddingProviderFormValues
  ): Promise<boolean> => {
    setTesting(true)
    try {
      const result = await organizationEmbeddingService.validate(
        organizationId,
        {
          provider_type: values.provider_type,
          model: values.model.trim(),
          base_url: values.base_url.trim(),
          // The test runs with the values being saved, so a slow provider gets
          // the longer timeout it needs.
          batch_size: values.batch_size,
          request_timeout_seconds: values.request_timeout_seconds,
          api_key: apiKeyToSend(values, provider),
        }
      )
      if (!result.is_valid) {
        toast.error(result.message, {
          description: result.details?.error_details,
        })
      }
      return result.is_valid
    } catch {
      toast.error('Could not test the embedding provider')
      return false
    } finally {
      setTesting(false)
    }
  }

  return { testing, test }
}

interface Props {
  organizationId: string
  open: boolean
  onOpenChange: (open: boolean) => void
  provider?: OrganizationEmbeddingProvider
  submitting: boolean
  onSubmit: (
    request: UpdateOrganizationEmbeddingProviderRequest
  ) => Promise<void>
}

/** The form of the organization's one embedding provider (#1763). */
export function OrganizationEmbeddingDialog({
  organizationId,
  open,
  onOpenChange,
  provider,
  submitting,
  onSubmit,
}: Readonly<Props>) {
  const [pendingValues, setPendingValues] =
    useState<EmbeddingProviderFormValues | null>(null)
  const { testing, test } = useConnectionTest(organizationId, provider)

  const form = useForm<EmbeddingProviderFormValues>({
    resolver: zodResolver(schema),
    defaultValues: EMPTY_VALUES,
  })

  useEffect(() => {
    form.reset(open && provider ? toFormValues(provider) : EMPTY_VALUES)
  }, [open, provider, form])

  const keyIsMissing = (values: EmbeddingProviderFormValues) => {
    if (!needsApiKey(values, provider)) return false
    form.setError(
      'api_key',
      { message: 'Enter the API key for the new base URL' },
      { shouldFocus: true }
    )
    return true
  }

  const proceed = async (values: EmbeddingProviderFormValues) => {
    // What decides whether requests succeed is tested before it is stored; a
    // new name or batch size alone is not worth a request to the provider.
    const testFirst =
      !provider ||
      modelChanged(values, provider) ||
      destinationChanged(values, provider) ||
      values.remove_api_key ||
      (values.api_key ?? '').trim() !== ''
    if (testFirst && !(await test(values))) return
    await onSubmit(toRequest(values, provider))
  }

  const handleSubmit = form.handleSubmit(async values => {
    if (keyIsMissing(values)) return
    if (modelChanged(values, provider)) {
      setPendingValues(values)
      return
    }
    await proceed(values)
  })

  const handleTest = form.handleSubmit(async values => {
    if (keyIsMissing(values)) return
    if (await test(values)) toast.success('The provider works')
  })

  const busy = submitting || testing
  const submitLabel = provider ? 'Save changes' : 'Add provider'

  return (
    <>
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>
              {provider ? 'Edit embedding provider' : 'Add embedding provider'}
            </DialogTitle>
            <DialogDescription>
              It turns text into vectors for semantic search in every team of
              the organization.
            </DialogDescription>
          </DialogHeader>
          <Form {...form}>
            <form
              onSubmit={event => {
                void handleSubmit(event)
              }}
              className="grid grid-cols-1 gap-4 sm:grid-cols-2"
            >
              <ConnectionFields form={form} />
              <ApiKeyFields
                form={form}
                hasStoredKey={!!provider?.has_api_key}
              />
              <RequestFields control={form.control} />
              <PrefixFields form={form} />
              <DialogFooter className="sm:col-span-2">
                <Button
                  type="button"
                  variant="outline"
                  className="sm:mr-auto"
                  disabled={busy}
                  onClick={() => {
                    void handleTest()
                  }}
                >
                  Test connection
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  disabled={busy}
                  onClick={() => {
                    onOpenChange(false)
                  }}
                >
                  Cancel
                </Button>
                <Button type="submit" disabled={busy}>
                  {busy && <Loader2 className="mr-2 size-4 animate-spin" />}
                  {testing ? 'Testing…' : submitLabel}
                </Button>
              </DialogFooter>
            </form>
          </Form>
        </DialogContent>
      </Dialog>
      <ConfirmDialog
        open={pendingValues !== null}
        onOpenChange={openState => {
          if (!openState) setPendingValues(null)
        }}
        title="Change the embedding model?"
        description="The stored embeddings belong to the old model. Teams that use this provider fall back to keyword search until you switch them again, and a switch that is running stops."
        confirmLabel="Change model"
        variant="destructive"
        loading={busy}
        onConfirm={async () => {
          const values = pendingValues
          setPendingValues(null)
          if (values) await proceed(values)
        }}
      />
    </>
  )
}
