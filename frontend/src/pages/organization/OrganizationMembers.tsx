import { Search, UserPlus, Users, UserX } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { EmptyState } from '@/components/EmptyState'
import {
  ListPage,
  listPageStatus,
  ListTable,
} from '@/components/patterns/list-page'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useAuth } from '@/contexts/useAuth'
import { useErrorHandler } from '@/hooks/useErrorHandler'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { useOrganizationPermissions } from '@/hooks/useOrganizationPermissions'
import { toast } from '@/lib/toast'

import { InviteOrganizationMembersModal } from './InviteOrganizationMembersModal'
import { OrganizationInvitationsList } from './OrganizationInvitationsList'
import {
  activeMemberColumns,
  removedMemberColumns,
} from './organizationMemberColumns'
import type {
  OrganizationMember,
  OrganizationMemberStatus,
  OrganizationRole,
} from './organizationMembersService'
import { organizationMembersService } from './organizationMembersService'
import { RemoveOrganizationMemberDialog } from './RemoveOrganizationMemberDialog'
import { TransferWorkspaceDialog } from './TransferWorkspaceDialog'
import { useOrganizationMemberList } from './useOrganizationMemberList'
import { useOrganizationTeams } from './useOrganizationTeams'

const SEARCH_DEBOUNCE_MS = 400

function parsePage(value: string | null): number {
  const page = Number(value)
  return Number.isInteger(page) && page > 0 ? page : 1
}

/**
 * The tab, page and search live in the URL, as on the other list pages, so a
 * reload or a shared link lands on the same view. Defaults are left out.
 */
function useMembersQuery(canSeeRemoved: boolean) {
  const [params, setParams] = useSearchParams()
  const tab: OrganizationMemberStatus =
    canSeeRemoved && params.get('tab') === 'removed' ? 'removed' : 'active'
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
    tab,
    page,
    search,
    setTab: (value: OrganizationMemberStatus) => {
      update({ tab: value === 'removed' ? value : null, page: null })
    },
    setPage: (value: number) => {
      update({ page: value > 1 ? String(value) : null })
    },
    setSearch: (value: string) => {
      update({ search: value, page: null })
    },
  }
}

function SearchBox({
  value,
  onChange,
}: Readonly<{ value: string; onChange: (value: string) => void }>) {
  const [input, setInput] = useState(value)
  // The latest callback, so a re-render (the list loading) does not restart
  // the debounce.
  const onChangeRef = useRef(onChange)
  useEffect(() => {
    onChangeRef.current = onChange
  })

  useEffect(() => {
    setInput(value)
  }, [value])

  useEffect(() => {
    if (input === value) return
    const timer = setTimeout(() => {
      onChangeRef.current(input)
    }, SEARCH_DEBOUNCE_MS)
    return () => {
      clearTimeout(timer)
    }
  }, [input, value])

  return (
    <div className="relative max-w-[420px]">
      <Search className="text-muted-foreground absolute left-2.5 top-1/2 size-4 -translate-y-1/2" />
      <Input
        value={input}
        onChange={event => {
          setInput(event.target.value)
        }}
        placeholder="Search name or email…"
        aria-label="Search members"
        className="pl-8"
      />
    </div>
  )
}

interface OrganizationMembersProps {
  organization: CurrentUserOrganization
}

/**
 * The organization's member directory (#1749). Everyone in the organization
 * sees it; changing a role, removing someone and the Removed tab follow the
 * caller's organization `permissions`, never their role.
 */
export function OrganizationMembers({
  organization,
}: Readonly<OrganizationMembersProps>) {
  const { user, refreshUser } = useAuth()
  const { handleError } = useErrorHandler()
  const { can } = useOrganizationPermissions(organization)
  const canUpdateRoles = can('org.member.role.update')
  const canRemove = can('org.member.remove')
  const canListTeams = can('org.team.manage')
  const canInvite = can('org.member.invite')
  const teams = useOrganizationTeams(organization.id, canInvite && canListTeams)
  const [inviting, setInviting] = useState(false)
  const [invitationsReloadKey, setInvitationsReloadKey] = useState(0)
  const query = useMembersQuery(canRemove)
  const [reloadKey, setReloadKey] = useState(0)
  const reload = () => {
    setReloadKey(key => key + 1)
  }

  const list = useOrganizationMemberList({
    organizationId: organization.id,
    status: query.tab,
    page: query.page,
    search: query.search,
    reloadKey,
  })
  const { replaceMember } = list

  const [removing, setRemoving] = useState<OrganizationMember | null>(null)
  const [restoring, setRestoring] = useState<OrganizationMember | null>(null)
  const [restoreBusy, setRestoreBusy] = useState(false)
  const [transferring, setTransferring] = useState<OrganizationMember | null>(
    null
  )

  const columns = useMemo(() => {
    if (query.tab === 'removed') {
      return removedMemberColumns({
        onRestore: setRestoring,
        onTransfer: setTransferring,
      })
    }
    const changeRole = (member: OrganizationMember, role: OrganizationRole) => {
      // Show the new role at once and put the old one back if the server
      // refuses (a 403 on an owner, a 409 on the last owner).
      replaceMember({ ...member, role })
      organizationMembersService
        .updateRole(organization.id, member.user_id, role)
        .then(updated => {
          replaceMember(updated)
          // A change to your own role changes your permissions: re-read them
          // so the controls on this page and in the nav follow at once.
          if (updated.user_id === user?.id) void refreshUser()
        })
        .catch((error: unknown) => {
          replaceMember(member)
          handleError(error, 'Failed to change the role')
        })
    }
    return activeMemberColumns({
      currentUserId: user?.id,
      onChangeRole: canUpdateRoles ? changeRole : undefined,
      onRemove: canRemove ? setRemoving : undefined,
    })
  }, [
    query.tab,
    organization.id,
    user?.id,
    canUpdateRoles,
    canRemove,
    replaceMember,
    handleError,
    refreshUser,
  ])

  const handleRestore = async () => {
    if (!restoring) return
    setRestoreBusy(true)
    try {
      await organizationMembersService.restoreMember(
        organization.id,
        restoring.user_id
      )
      toast.success(`${restoring.name} is a member again`)
      setRestoring(null)
      reload()
    } catch (error) {
      handleError(error, 'Failed to restore the member')
    } finally {
      setRestoreBusy(false)
    }
  }

  const status = listPageStatus(
    list.loading,
    list.error,
    list.members.length === 0
  )
  const removedTab = query.tab === 'removed'

  return (
    <ListPage>
      <ListPage.Header
        title={organization.name}
        description="Everyone in your organization."
        actions={
          canInvite ? (
            <Button
              onClick={() => {
                setInviting(true)
              }}
              data-testid="org-invite-button"
            >
              <UserPlus className="size-4" />
              Invite people
            </Button>
          ) : undefined
        }
      />
      <ListPage.Container>
        <ListPage.Filters>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <SearchBox value={query.search} onChange={query.setSearch} />
            {canRemove && (
              <Tabs
                value={query.tab}
                onValueChange={value => {
                  query.setTab(value as OrganizationMemberStatus)
                }}
              >
                <TabsList>
                  <TabsTrigger value="active">Members</TabsTrigger>
                  <TabsTrigger value="removed">Removed</TabsTrigger>
                </TabsList>
              </Tabs>
            )}
          </div>
        </ListPage.Filters>
        <ListPage.Body
          status={status}
          errorTitle="Failed to load the members"
          errorMessage={list.error}
          empty={
            <EmptyState
              icon={removedTab ? UserX : Users}
              title={removedTab ? 'No removed members' : 'No members found'}
              description={
                removedTab
                  ? 'Members removed in the last 30 days are listed here.'
                  : undefined
              }
            />
          }
        >
          <ListTable rows={list.members} columns={columns} />
        </ListPage.Body>
        <ListPage.Footer
          count={{
            visible: list.members.length,
            total: list.total,
            noun: removedTab ? 'removed member' : 'member',
          }}
          pagination={{
            page: query.page,
            totalPages: list.totalPages,
            onPageChange: query.setPage,
          }}
          hideCount={list.loading}
        />
      </ListPage.Container>

      {canInvite && (
        <OrganizationInvitationsList
          organizationId={organization.id}
          teams={teams}
          reloadKey={invitationsReloadKey}
        />
      )}

      {canInvite && (
        <InviteOrganizationMembersModal
          open={inviting}
          organizationId={organization.id}
          organizationName={organization.name}
          teams={teams}
          onClose={() => {
            setInviting(false)
          }}
          onInvited={() => {
            setInvitationsReloadKey(key => key + 1)
          }}
        />
      )}
      <RemoveOrganizationMemberDialog
        organizationId={organization.id}
        member={removing}
        currentUserId={user?.id}
        canListTeams={canListTeams}
        onClose={() => {
          setRemoving(null)
        }}
        onRemoved={() => {
          toast.success('Member removed')
          reload()
        }}
      />
      <TransferWorkspaceDialog
        organizationId={organization.id}
        member={transferring}
        currentUserId={user?.id}
        onClose={() => {
          setTransferring(null)
        }}
        onTransferred={reload}
      />
      <ConfirmDialog
        open={restoring !== null}
        onOpenChange={open => {
          if (!open && !restoreBusy) setRestoring(null)
        }}
        title={`Restore ${restoring?.name ?? 'this member'}?`}
        description="They become a member again with the role they had, and get their private workspace back. Their former team memberships are not restored."
        confirmLabel="Restore"
        loading={restoreBusy}
        onConfirm={handleRestore}
      />
    </ListPage>
  )
}
