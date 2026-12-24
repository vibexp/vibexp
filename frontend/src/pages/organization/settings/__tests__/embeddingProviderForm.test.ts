import {
  apiKeyToSend,
  EMPTY_VALUES,
  needsApiKey,
  schema,
  toFormValues,
  toRequest,
} from '../embeddingProviderForm'
import { embeddingProvider } from './embeddingFixtures'

const valid = {
  ...EMPTY_VALUES,
  name: 'P',
  model: 'm',
  base_url: 'https://api.example.com/v1',
}

// The bounds mirror the server's (#1665): batch_size 1–32, timeout 5–300 s.
describe('embedding provider form schema', () => {
  it.each([
    ['batch_size', 1],
    ['batch_size', 32],
    ['request_timeout_seconds', 5],
    ['request_timeout_seconds', 300],
    ['concurrency', 100],
    ['chunk_overlap', 0],
    ['chunk_overlap', 999],
  ])('accepts %s = %d', (field, value) => {
    expect(schema.safeParse({ ...valid, [field]: value }).success).toBe(true)
  })

  it.each([
    ['batch_size', 0, 'Must be at least 1'],
    ['batch_size', 33, 'Must be at most 32'],
    ['batch_size', 2.5, 'Must be a whole number'],
    ['request_timeout_seconds', 4, 'Must be at least 5'],
    ['request_timeout_seconds', 301, 'Must be at most 300'],
    ['concurrency', 101, 'Must be at most 100'],
    ['chunk_overlap', 1000, 'Must be smaller than the chunk size'],
  ])('rejects %s = %d with "%s"', (field, value, message) => {
    const result = schema.safeParse({ ...valid, [field]: value })
    expect(result.success).toBe(false)
    expect(result.error?.issues).toEqual([
      expect.objectContaining({ path: [field], message }),
    ])
  })
})

describe('the API key of a request', () => {
  const stored = embeddingProvider()
  const values = toFormValues(stored)

  it('is left out to keep the stored one', () => {
    expect(apiKeyToSend(values, stored)).toBeUndefined()
    expect(toRequest(values, stored)).not.toHaveProperty('api_key')
  })

  it('is the typed one, trimmed', () => {
    expect(apiKeyToSend({ ...values, api_key: ' sk ' }, stored)).toBe('sk')
  })

  it('is empty to remove the stored one, whatever is typed', () => {
    expect(
      apiKeyToSend({ ...values, api_key: 'sk', remove_api_key: true }, stored)
    ).toBe('')
  })

  it('is empty when there is none stored to keep', () => {
    expect(
      apiKeyToSend(values, embeddingProvider({ has_api_key: false }))
    ).toBe('')
    expect(apiKeyToSend(values)).toBe('')
  })

  it('has to be entered again for a new destination', () => {
    const moved = { ...values, base_url: 'https://other.test/v1' }
    expect(needsApiKey(values, stored)).toBe(false)
    expect(needsApiKey(moved, stored)).toBe(true)
    expect(needsApiKey({ ...moved, api_key: 'sk' }, stored)).toBe(false)
    expect(needsApiKey({ ...moved, remove_api_key: true }, stored)).toBe(false)
    expect(needsApiKey(moved, embeddingProvider({ has_api_key: false }))).toBe(
      false
    )
  })
})
