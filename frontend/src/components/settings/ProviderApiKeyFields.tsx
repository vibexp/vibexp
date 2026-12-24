import { useFormContext, useWatch } from 'react-hook-form'

import { Checkbox } from '@/components/ui/checkbox'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

interface ApiKeyValues {
  api_key?: string
  remove_api_key: boolean
}

/**
 * The API key of a model or embedding provider: a new one, or the removal of
 * the stored one. Render it inside the provider's `<Form>`, whose values must
 * have the two fields.
 */
export function ProviderApiKeyFields({
  hasStoredKey,
}: Readonly<{ hasStoredKey: boolean }>) {
  const { control, clearErrors } = useFormContext<ApiKeyValues>()
  const removing = useWatch({ control, name: 'remove_api_key' })

  return (
    <div className="space-y-3 sm:col-span-2">
      <FormField
        control={control}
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
          control={control}
          name="remove_api_key"
          render={({ field }) => (
            <FormItem className="flex flex-row items-center gap-2 space-y-0">
              <FormControl>
                <Checkbox
                  checked={field.value}
                  onCheckedChange={value => {
                    field.onChange(value === true)
                    clearErrors('api_key')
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
