import { useCallback } from 'react'

import { useAdminPagedSearch } from '@/pages/admin/filters/useAdminPagedSearch'
import type { AdminTeamListItem } from '@/services/adminService'
import { adminService } from '@/services/adminService'

export interface AdminTeamSearchResult {
  teams: AdminTeamListItem[]
  /** First page for the current query. */
  loading: boolean
  /** A subsequent page being appended. */
  loadingMore: boolean
  error: string | null
  hasMore: boolean
  loadMore: () => void
  setQuery: (query: string) => void
  query: string
}

/**
 * Server-driven team search for the admin team picker.
 *
 * The admin equivalent of `useProjectSearch`, which cannot be reused here: it
 * depends on `useTeam`, and the admin shell mounts no `TeamProvider` (#456).
 * The paging, debouncing and stale-response guard live in
 * `useAdminPagedSearch`, shared with the audit log's user and project pickers
 * (#1517).
 */
export function useAdminTeamSearch(): AdminTeamSearchResult {
  const fetchPage = useCallback(
    (search: string | undefined, page: number, limit: number) =>
      adminService
        .listTeams({
          page,
          limit,
          search,
          sort_by: 'name',
          sort_order: 'asc',
        })
        .then(response => ({
          items: response.teams,
          totalPages: response.total_pages,
        })),
    []
  )
  const { items, ...rest } = useAdminPagedSearch(
    fetchPage,
    'Failed to load teams'
  )
  return { teams: items, ...rest }
}
