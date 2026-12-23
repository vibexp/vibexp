import { Plus, UsersRound } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router'

import { EmptyState } from '@/components/EmptyState'
import {
  ListPage,
  listPageStatus,
  ListTable,
} from '@/components/patterns/list-page'
import { Button } from '@/components/ui/button'
import { useTeam } from '@/contexts/TeamContext'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { useOrganizationPermissions } from '@/hooks/useOrganizationPermissions'
import { DeleteTeamModal } from '@/pages/teams/DeleteTeamModal'
import { EditTeamModal } from '@/pages/teams/EditTeamModal'
import { getErrorMessage } from '@/utils/errorHandling'

import { CreateOrganizationTeamDialog } from './CreateOrganizationTeamDialog'
import type { OrganizationTeam } from './organizationMembersService'
import { organizationTeamColumns } from './organizationTeamColumns'
import { organizationTeamsService } from './organizationTeamsService'
import { SearchBox } from './SearchBox'

function parsePage(value: string | null): number {
  const page = Number(value)
  return Number.isInteger(page) && page > 0 ? page : 1
}

/** Page and search live in the URL, as on the Members page. */
function useTeamsQuery() {
  const [params, setParams] = useSearchParams()
  const page = parsePage(params.get('page'))
  const search = params.get('search') ?? ''

  const update = (changes: Record<string, string | null>) => {
    setParams(
      prev => {
        const next = new URLSearchParams(prev)
        for (const [key, value] of Object.entries(changes)) {
          if (value === null || value === '') next.delete(key)
          else next.set(key, value)
        }
        return next
      },
      { replace: true }
    )
  }

  return {
    page,
    search,
    setPage: (value: number) => {
      update({ page: value > 1 ? String(value) : null })
    },
    setSearch: (value: string) => {
      update({ search: value, page: null })
    },
  }
}

interface TeamsState {
  teams: OrganizationTeam[]
  total: number
  totalPages: number
  loading: boolean
  error: string | null
}

const INITIAL: TeamsState = {
  teams: [],
  total: 0,
  totalPages: 1,
  loading: true,
  error: null,
}

interface OrganizationTeamsProps {
  organization: CurrentUserOrganization
}

/**
 * Every shared team of the organization (#1751), for holders of
 * `org.team.manage`: whoever owns it and whether or not the caller is in it.
 * Creating follows `org.team.create`; everything is gated on the caller's
 * organization `permissions`, never on their role.
 */
export function OrganizationTeams({
  organization,
}: Readonly<OrganizationTeamsProps>) {
  const { can } = useOrganizationPermissions(organization)
  const canManage = can('org.team.manage')
  const canCreate = can('org.team.create')
  const { refreshTeams } = useTeam()
  const query = useTeamsQuery()
  const [state, setState] = useState<TeamsState>(INITIAL)
  const [reloadKey, setReloadKey] = useState(0)
  const [creating, setCreating] = useState(false)
  const [renaming, setRenaming] = useState<OrganizationTeam | null>(null)
  const [deleting, setDeleting] = useState<OrganizationTeam | null>(null)

  const reload = useCallback(() => {
    setReloadKey(key => key + 1)
  }, [])

  useEffect(() => {
    let cancelled = false
    setState(prev => ({ ...prev, loading: true, error: null }))
    organizationTeamsService
      .list(organization.id, { page: query.page, search: query.search })
      .then(response => {
        if (cancelled) return
        setState({
          teams: response.teams,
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
          error: getErrorMessage(error, 'Failed to load the teams'),
        })
      })
    return () => {
      cancelled = true
    }
  }, [organization.id, query.page, query.search, reloadKey])

  // A renamed or deleted team may be one the caller is in: their team
  // switcher follows.
  const afterChange = useCallback(() => {
    reload()
    void refreshTeams()
  }, [reload, refreshTeams])

  const columns = useMemo(
    () =>
      organizationTeamColumns({
        onRename: canManage ? setRenaming : undefined,
        onDelete: canManage ? setDeleting : undefined,
      }),
    [canManage]
  )

  const status = listPageStatus(
    state.loading,
    state.error,
    state.teams.length === 0
  )

  return (
    <ListPage>
      <ListPage.Header
        title="Teams"
        description="Every team in your organization."
        actions={
          canCreate ? (
            <Button
              onClick={() => {
                setCreating(true)
              }}
              data-testid="org-create-team-button"
            >
              <Plus className="size-4" />
              Create team
            </Button>
          ) : undefined
        }
      />
      <ListPage.Container>
        <ListPage.Filters>
          <SearchBox
            value={query.search}
            onChange={query.setSearch}
            placeholder="Search teams…"
            label="Search teams"
          />
        </ListPage.Filters>
        <ListPage.Body
          status={status}
          errorTitle="Failed to load the teams"
          errorMessage={state.error}
          empty={
            <EmptyState
              icon={UsersRound}
              title={query.search ? 'No teams found' : 'No teams yet'}
            />
          }
        >
          <ListTable rows={state.teams} columns={columns} />
        </ListPage.Body>
        <ListPage.Footer
          count={{
            visible: state.teams.length,
            total: state.total,
            noun: 'team',
          }}
          pagination={{
            page: query.page,
            totalPages: state.totalPages,
            onPageChange: query.setPage,
          }}
          hideCount={state.loading}
        />
      </ListPage.Container>

      {canCreate && (
        <CreateOrganizationTeamDialog
          open={creating}
          organizationId={organization.id}
          onClose={() => {
            setCreating(false)
          }}
          onCreated={reload}
        />
      )}
      {renaming && (
        <EditTeamModal
          key={renaming.id}
          isOpen
          team={renaming}
          onClose={() => {
            setRenaming(null)
          }}
          onSuccess={afterChange}
        />
      )}
      {deleting && (
        <DeleteTeamModal
          key={deleting.id}
          isOpen
          team={deleting}
          onClose={() => {
            setDeleting(null)
          }}
          onSuccess={afterChange}
        />
      )}
    </ListPage>
  )
}
