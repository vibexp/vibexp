import { act, renderHook, waitFor } from '@testing-library/react'

import { useRecord } from '../useRecord'

it('drops a late refresh or edit of the record the page has left', async () => {
  let finishRefresh: (value: string) => void = () => undefined
  const loadA = vi
    .fn<() => Promise<string>>()
    .mockResolvedValueOnce('A')
    .mockReturnValueOnce(
      new Promise(resolve => {
        finishRefresh = resolve
      })
    )
  const loadB = vi.fn(() => Promise.resolve('B'))
  const { result, rerender } = renderHook(
    ({ load }) => useRecord(load, 'failed'),
    { initialProps: { load: loadA } }
  )
  await waitFor(() => {
    expect(result.current.data).toBe('A')
  })
  const { refresh, setData } = result.current
  const refreshing = refresh()

  rerender({ load: loadB })
  await waitFor(() => {
    expect(result.current.data).toBe('B')
  })
  await act(async () => {
    finishRefresh('late A')
    await refreshing
    setData('edited A')
  })
  expect(result.current.data).toBe('B')
})

it('keeps what is shown when a refresh fails', async () => {
  const load = vi
    .fn<() => Promise<string>>()
    .mockResolvedValueOnce('A')
    .mockRejectedValueOnce(new Error('down'))
  const { result } = renderHook(() => useRecord(load, 'failed'))
  await waitFor(() => {
    expect(result.current.data).toBe('A')
  })
  await act(() => result.current.refresh())
  expect(result.current).toMatchObject({ data: 'A', error: null })
})
