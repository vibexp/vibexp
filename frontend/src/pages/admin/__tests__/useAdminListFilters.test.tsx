/** useAdminListFilters: Clear, `hasActiveFilters` and the preset round-trip. */
import { act, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter, useLocation } from 'react-router'

import { useAdminListFilters } from '../useAdminListFilters'

const DEFAULTS = {
  page: '1',
  search: '',
  created_from: '',
  created_to: '',
  sort_by: 'created_at',
  sort_order: 'desc',
  status: 'all',
  team_id: '',
}

let currentSearch = ''

function LocationProbe() {
  currentSearch = useLocation().search
  return null
}

function renderFilters(initialEntry = '/x') {
  const wrapper = ({ children }: { children: ReactNode }) => (
    <MemoryRouter initialEntries={[initialEntry]}>
      {children}
      <LocationProbe />
    </MemoryRouter>
  )
  return renderHook(
    () =>
      useAdminListFilters({
        defaults: DEFAULTS,
        sortableKeys: ['created_at'] as const,
        defaultSort: 'created_at',
        filterKeys: ['status', 'team_id'],
      }),
    { wrapper }
  )
}

const params = () => new URLSearchParams(currentSearch)

describe('useAdminListFilters — active filters', () => {
  beforeEach(() => {
    currentSearch = ''
  })

  it('counts a page filter as active, but not sort or page', () => {
    expect(
      renderFilters('/x?page=3&sort_order=asc').result.current.hasActiveFilters
    ).toBe(false)
    expect(renderFilters('/x?team_id=t1').result.current.hasActiveFilters).toBe(
      true
    )
  })

  it('Clear removes every owned key and keeps unrelated params', () => {
    const { result } = renderFilters('/x?team_id=t1&status=active&other=keep')
    act(() => {
      result.current.handleClear()
    })
    expect(currentSearch).toBe('?other=keep')
    expect(result.current.hasActiveFilters).toBe(false)
  })
})

describe('useAdminListFilters — preset round-trip (#1148)', () => {
  beforeEach(() => {
    currentSearch = ''
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('currentQuery holds the non-default owned keys, without page', () => {
    const { result } = renderFilters(
      '/x?page=3&search=ada&status=all&sort_by=name&sort_order=desc&team_id=t1&foreign=1'
    )
    expect(result.current.currentQuery).toEqual({
      search: 'ada',
      sort_by: 'name',
      team_id: 't1',
    })
  })

  it('currentQuery is empty for an unfiltered view', () => {
    const { result } = renderFilters('/x?page=2')
    expect(result.current.currentQuery).toEqual({})
  })

  it('applyQuery replaces the owned keys in one update and resets page', () => {
    const { result } = renderFilters(
      '/x?page=4&status=active&team_id=t1&created_from=2026-01-01&foreign=keep'
    )

    act(() => {
      result.current.applyQuery({
        status: 'suspended',
        sort_order: 'asc',
        unknown_key: 'x',
      })
    })

    const url = params()
    expect(url.get('status')).toBe('suspended')
    expect(url.get('sort_order')).toBe('asc')
    // Filters the preset lacks are cleared, not left in place.
    expect(url.get('team_id')).toBeNull()
    expect(url.get('created_from')).toBeNull()
    expect(url.get('page')).toBeNull()
    // Keys the page does not own are neither written nor removed.
    expect(url.get('unknown_key')).toBeNull()
    expect(url.get('foreign')).toBe('keep')
    expect(result.current.currentQuery).toEqual({
      status: 'suspended',
      sort_order: 'asc',
    })
  })

  it('applyQuery syncs the search box, so the debounce cannot restore the old text', () => {
    vi.useFakeTimers()
    const { result } = renderFilters('/x?search=old')

    act(() => {
      result.current.setSearchInput('typed but not committed')
    })
    act(() => {
      result.current.applyQuery({ search: 'preset' })
    })
    expect(result.current.searchInput).toBe('preset')

    act(() => {
      vi.advanceTimersByTime(1000)
    })
    expect(params().get('search')).toBe('preset')

    act(() => {
      result.current.applyQuery({ status: 'active' })
    })
    act(() => {
      vi.advanceTimersByTime(1000)
    })
    expect(result.current.searchInput).toBe('')
    expect(params().get('search')).toBeNull()
    expect(params().get('status')).toBe('active')
  })
})
