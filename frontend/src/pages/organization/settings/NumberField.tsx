import type { Control } from 'react-hook-form'

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import type { EmbeddingProviderFormValues } from './embeddingProviderForm'

// Numeric form field with the string↔number coercion an <input type="number">
// needs (it yields strings, but the schema wants a number).
export function NumberField({
  control,
  name,
  label,
  description,
  min,
  max,
}: Readonly<{
  control: Control<EmbeddingProviderFormValues>
  name:
    | 'chunk_size'
    | 'chunk_overlap'
    | 'concurrency'
    | 'batch_size'
    | 'request_timeout_seconds'
  label: string
  description: string
  min: number
  max?: number
}>) {
  return (
    <FormField
      control={control}
      name={name}
      render={({ field }) => (
        <FormItem>
          <FormLabel>{label}</FormLabel>
          <FormControl>
            <Input
              type="number"
              min={min}
              max={max}
              step={1}
              name={field.name}
              ref={field.ref}
              onBlur={field.onBlur}
              value={Number.isNaN(field.value) ? '' : field.value}
              onChange={event => {
                field.onChange(event.target.valueAsNumber)
              }}
            />
          </FormControl>
          <FormDescription>{description}</FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
