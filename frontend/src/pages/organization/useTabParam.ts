import { useSearchParams } from 'react-router'

/**
 * The open tab of a detail page, kept in `?tab=` so it survives a reload and
 * can be linked to. Anything else in the address opens the first tab.
 */
export function useTabParam<T extends string>(
  tabs: readonly [T, ...T[]]
): [T, (value: string) => void] {
  const [params, setParams] = useSearchParams()
  const requested = params.get('tab')
  const tab = tabs.find(value => value === requested) ?? tabs[0]
  const setTab = (value: string) => {
    setParams(
      prev => {
        const next = new URLSearchParams(prev)
        next.set('tab', value)
        return next
      },
      { replace: true }
    )
  }
  return [tab, setTab]
}
