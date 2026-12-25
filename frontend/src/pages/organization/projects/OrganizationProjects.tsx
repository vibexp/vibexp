import type { ColumnDef } from '@tanstack/react-table'
import { FolderKanban } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Link } from 'react-router'

import { EmptyState } from '@/components/EmptyState'
import {
  ListPage,
  listPageStatus,
  ListTable,
} from '@/components/patterns/list-page'
import { Button } from '@/components/ui/button'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { useUrlFilters } from '@/hooks/useUrlFilters'
import { formatDate } from '@/lib/time'
import { getErrorMessage } from '@/utils/errorHandling'

import { OrganizationTeamPicker } from '../OrganizationTeamPicker'
import { SearchBox } from '../SearchBox'
import type {
  OrganizationProjectListItem,
  OrganizationProjectSort,
} from './organizationProjectsService'
import { organizationProjectsService } from './organizationProjectsService'
import { ProjectResourceSummary } from './ProjectResourceSummary'

const PAGE_SIZE = 20

// `satisfies` pins these to the published `sort_by` values. Only the columns
// shown are sortable.
const SORTABLE_KEYS = [
  'name',
  'total_resource_count',
  'last_resource_created_at',
  'created_at',
] as const satisfies readonly OrganizationProjectSort[]
type SortKey = (typeof SORTABLE_KEYS)[number]

const DEFAULTS = {
  page: '1',
  search: '',
  team_id: '',
  sort_by: 'created_at',
  sort_order: 'desc',
}

/** Search, team, sort and page live in the URL; bad values fall back. */
function useProjectsQuery() {
  const { filters, setFilters, resetFilters } = useUrlFilters(DEFAULTS)
  const page = Number(filters.page)
  const sortBy: SortKey =
    SORTABLE_KEYS.find(key => key === filters.sort_by) ?? 'created_at'
  const sortOrder: 'asc' | 'desc' =
    filters.sort_order === 'asc' ? 'asc' : 'desc'
  return {
    search: filters.search,
    teamId: filters.team_id,
    page: Number.isInteger(page) && page > 0 ? page : 1,
    sortBy,
    sortOrder,
    setFilters,
    resetFilters,
    /** The active column flips direction; a new one starts descending. */
    sort: (key: SortKey) => {
      setFilters(
        key === sortBy
          ? { sort_order: sortOrder === 'asc' ? 'desc' : 'asc' }
          : { sort_by: key, sort_order: 'desc' }
      )
    },
  }
}

const muted = 'text-muted-foreground whitespace-nowrap text-xs'

const COLUMNS: ColumnDef<OrganizationProjectListItem>[] = [
  {
    accessorKey: 'name',
    header: 'Name',
    cell: ({ row }) => (
      <div className="flex flex-col gap-0.5">
        <Link
          to={`/organization/projects/${row.original.id}`}
          className="text-primary text-sm font-medium hover:underline"
        >
          {row.original.name}
        </Link>
        <span className="text-muted-foreground text-xs">
          {row.original.slug}
        </span>
      </div>
    ),
  },
  {
    id: 'team',
    header: 'Team',
    cell: ({ row }) => (
      <Link
        to={`/organization/teams/${row.original.team.id}`}
        className="text-sm hover:underline"
      >
        {row.original.team.name}
      </Link>
    ),
  },
  {
    // The project's creator, not the owner of its team.
    id: 'owner',
    header: 'Owner',
    cell: ({ row }) => (
      <span className="text-muted-foreground text-sm">
        {row.original.owner.email}
      </span>
    ),
  },
  {
    // `id` doubles as the `sort_by` value sent.
    id: 'total_resource_count',
    header: 'Resources',
    meta: { align: 'right' },
    cell: ({ row }) => (
      <ProjectResourceSummary counts={row.original.resource_counts} />
    ),
  },
  {
    id: 'last_resource_created_at',
    header: 'Last resource',
    cell: ({ row }) => {
      const at = row.original.last_resource_created_at
      return <span className={muted}>{at ? formatDate(at) : '—'}</span>
    },
  },
  {
    accessorKey: 'created_at',
    header: 'Created',
    cell: ({ row }) => (
      <span className={muted}>{formatDate(row.original.created_at)}</span>
    ),
  },
]

interface State {
  projects: OrganizationProjectListItem[]
  total: number
  totalPages: number
  loading: boolean
  error: string | null
}

const INITIAL: State = {
  projects: [],
  total: 0,
  totalPages: 1,
  loading: true,
  error: null,
}

/**
 * The projects of the organization's shared teams (#1777), for holders of
 * `org.team.manage`: names and counts, never content.
 */
export function OrganizationProjects({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const query = useProjectsQuery()
  const { search, teamId, page, sortBy, sortOrder } = query
  const [state, setState] = useState<State>(INITIAL)

  useEffect(() => {
    let cancelled = false
    setState(prev => ({ ...prev, loading: true, error: null }))
    organizationProjectsService
      .list(organization.id, {
        page,
        limit: PAGE_SIZE,
        search: search === '' ? undefined : search,
        team_id: teamId === '' ? undefined : teamId,
        sort_by: sortBy,
        sort_order: sortOrder,
      })
      .then(response => {
        if (cancelled) return
        setState({
          projects: response.projects,
          total: response.total_count,
          totalPages: Math.max(response.total_pages, 1),
          loading: false,
          error: null,
        })
      })
      .catch((error: unknown) => {
        if (cancelled) return
        setState({
          ...INITIAL,
          loading: false,
          error: getErrorMessage(error, 'Failed to load the projects'),
        })
      })
    return () => {
      cancelled = true
    }
  }, [organization.id, search, teamId, page, sortBy, sortOrder])

  const filtered = search !== '' || teamId !== ''

  return (
    <ListPage>
      <ListPage.Header
        title="Projects"
        description="Every project of your organization's teams."
      />
      <ListPage.Container>
        <ListPage.Filters>
          <div className="flex flex-wrap items-center gap-3">
            <SearchBox
              value={search}
              onChange={value => {
                query.setFilters({ search: value })
              }}
              placeholder="Search name or slug…"
              label="Search projects"
            />
            <OrganizationTeamPicker
              organizationId={organization.id}
              value={teamId}
              onChange={value => {
                query.setFilters({ team_id: value })
              }}
            />
          </div>
        </ListPage.Filters>
        <ListPage.Body
          status={listPageStatus(
            state.loading,
            state.error,
            state.projects.length === 0
          )}
          errorTitle="Failed to load the projects"
          errorMessage={state.error}
          empty={
            <EmptyState
              icon={FolderKanban}
              title={filtered ? 'No projects found' : 'No projects yet'}
              actions={
                filtered ? (
                  <Button variant="outline" onClick={query.resetFilters}>
                    Clear filters
                  </Button>
                ) : undefined
              }
            />
          }
        >
          <ListTable
            rows={state.projects}
            columns={COLUMNS}
            sortableKeys={SORTABLE_KEYS}
            sortKey={sortBy}
            sortDir={sortOrder}
            onSortChange={query.sort}
          />
        </ListPage.Body>
        <ListPage.Footer
          count={{
            visible: state.projects.length,
            total: state.total,
            noun: 'project',
          }}
          pagination={{
            page,
            totalPages: state.totalPages,
            onPageChange: next => {
              query.setFilters({ page: String(next) })
            },
          }}
          hideCount={state.loading}
        />
      </ListPage.Container>
    </ListPage>
  )
}
