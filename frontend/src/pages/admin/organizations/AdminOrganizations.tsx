import {
  ArrowRightLeft,
  Ban,
  MoreHorizontal,
  Pencil,
  Plus,
  RotateCcw,
  Trash2,
  UserPlus,
  XCircle,
} from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/ConfirmDialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatDate } from '@/lib/time'
import {
  type AdminOrganization,
  type AdminOrganizationListResponse,
  adminOrganizationService,
} from '@/services/adminOrganizationService'
import { getErrorMessage } from '@/utils/errorHandling'
import { formatFileSize } from '@/utils/formatFileSize'

import { AppointOwnerDialog } from './AppointOwnerDialog'
import { CreateOrganizationDialog } from './CreateOrganizationDialog'
import { MoveTeamDialog } from './MoveTeamDialog'
import { RenameOrganizationDialog } from './RenameOrganizationDialog'

type LifecycleAction =
  | { kind: 'suspend'; organization: AdminOrganization }
  | { kind: 'reactivate'; organization: AdminOrganization }
  | { kind: 'schedule_deletion'; organization: AdminOrganization }
  | { kind: 'cancel_deletion'; organization: AdminOrganization }

function lifecycleCopy(action: LifecycleAction): {
  title: string
  description: string
  confirmLabel: string
  variant: 'default' | 'destructive'
} {
  const { organization } = action
  switch (action.kind) {
    case 'suspend':
      return {
        title: `Suspend "${organization.name}"?`,
        description:
          'Every request about this organization will be refused — sessions, API keys, MCP connections, invitations and public share links stop working immediately. Nothing is deleted, and everything works again if you reactivate it.',
        confirmLabel: 'Suspend organization',
        variant: 'destructive',
      }
    case 'reactivate':
      return {
        title: `Reactivate "${organization.name}"?`,
        description:
          'Members, API keys, MCP connections, invitations and public share links for this organization will start working again immediately.',
        confirmLabel: 'Reactivate organization',
        variant: 'default',
      }
    case 'schedule_deletion':
      return {
        title: `Schedule deletion of "${organization.name}"?`,
        description:
          'This organization will be permanently deleted in 30 days along with all of its teams, private workspaces, files, search index, settings, API keys and audit log. User accounts are not deleted. You can cancel the deletion any time before the purge date.',
        confirmLabel: 'Schedule deletion',
        variant: 'destructive',
      }
    case 'cancel_deletion':
      return {
        title: `Cancel scheduled deletion of "${organization.name}"?`,
        description: organization.purge_after
          ? `The scheduled purge on ${formatDate(organization.purge_after)} will be cancelled. The organization remains suspended until you reactivate it.`
          : 'The scheduled deletion will be cancelled. The organization remains suspended until you reactivate it.',
        confirmLabel: 'Cancel deletion',
        variant: 'default',
      }
  }
}

function OrganizationStatusCell({
  organization,
}: Readonly<{ organization: AdminOrganization }>) {
  if (organization.status === 'active') {
    return (
      <Badge variant="secondary" className="font-normal">
        Active
      </Badge>
    )
  }
  return (
    <div className="space-y-1">
      <Badge variant="destructive" className="font-normal">
        Suspended
      </Badge>
      {organization.purge_after && (
        <p
          className="text-destructive text-xs"
          data-testid={`org-purge-after-${organization.id}`}
        >
          Deletes {formatDate(organization.purge_after)}
        </p>
      )}
    </div>
  )
}

function OrganizationOwnersCell({
  organization,
  now,
}: Readonly<{ organization: AdminOrganization; now: number }>) {
  const hasOwners = organization.owners.length > 0
  const hasInvitations = organization.pending_owner_invitations.length > 0

  if (!hasOwners && !hasInvitations) {
    return <span className="text-muted-foreground text-xs">No owner</span>
  }

  return (
    <div className="space-y-1.5 text-xs">
      {organization.owners.map(owner => (
        <div key={owner.user_id}>
          <span className="font-medium text-foreground">{owner.name}</span>{' '}
          <span className="text-muted-foreground">({owner.email})</span>
        </div>
      ))}
      {organization.pending_owner_invitations.map(invitation => {
        const expired = new Date(invitation.expires_at).getTime() <= now
        return (
          <div
            key={`${invitation.email}-${invitation.expires_at}`}
            className="flex flex-wrap items-center gap-1.5 text-muted-foreground"
            data-testid={`org-pending-owner-invitation-${organization.id}`}
          >
            <span>{invitation.email}</span>
            <Badge variant={expired ? 'destructive' : 'outline'}>
              {expired ? 'Invitation expired' : 'Pending invitation'}
            </Badge>
          </div>
        )
      })}
    </div>
  )
}

function OrganizationUsageCell({
  organization,
}: Readonly<{ organization: AdminOrganization }>) {
  const { usage } = organization
  return (
    <div className="space-y-0.5 text-xs text-muted-foreground">
      <div>
        <span className="font-medium text-foreground">{usage.members}</span>{' '}
        members ·{' '}
        <span className="font-medium text-foreground">{usage.teams}</span> teams
        · <span className="font-medium text-foreground">{usage.projects}</span>{' '}
        projects
      </div>
      <div>
        <span className="font-medium text-foreground">{usage.resources}</span>{' '}
        resources · {formatFileSize(usage.attachment_bytes)}
      </div>
    </div>
  )
}

interface OrganizationRowProps {
  org: AdminOrganization
  now: number
  canMoveTeam: boolean
  onRename: (org: AdminOrganization) => void
  onAppointOwner: (org: AdminOrganization) => void
  onMoveTeam: (orgId: string) => void
  onLifecycleAction: (action: LifecycleAction) => void
}

function OrganizationRow({
  org,
  now,
  canMoveTeam,
  onRename,
  onAppointOwner,
  onMoveTeam,
  onLifecycleAction,
}: Readonly<OrganizationRowProps>) {
  return (
    <TableRow data-testid={`admin-org-row-${org.id}`}>
      <TableCell>
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium">{org.name}</span>
          {org.is_default && <Badge variant="outline">Default</Badge>}
        </div>
        <div className="font-mono text-xs text-muted-foreground">
          {org.slug}
        </div>
      </TableCell>
      <TableCell>
        <OrganizationStatusCell organization={org} />
      </TableCell>
      <TableCell>
        <OrganizationOwnersCell organization={org} now={now} />
      </TableCell>
      <TableCell>
        <OrganizationUsageCell organization={org} />
      </TableCell>
      <TableCell className="text-right">
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="icon"
              aria-label={`Actions for ${org.name}`}
            >
              <MoreHorizontal className="size-4" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem
              onClick={() => {
                onRename(org)
              }}
            >
              <Pencil className="mr-2 size-4" aria-hidden />
              Rename
            </DropdownMenuItem>
            <DropdownMenuItem
              onClick={() => {
                onAppointOwner(org)
              }}
            >
              <UserPlus className="mr-2 size-4" aria-hidden />
              Appoint owner
            </DropdownMenuItem>
            {org.status === 'active' && canMoveTeam && (
              <DropdownMenuItem
                onClick={() => {
                  onMoveTeam(org.id)
                }}
              >
                <ArrowRightLeft className="mr-2 size-4" aria-hidden />
                Move team from here
              </DropdownMenuItem>
            )}
            {!org.is_default && (
              <>
                <DropdownMenuSeparator />
                {org.status === 'active' && (
                  <DropdownMenuItem
                    className="text-destructive focus:text-destructive"
                    onClick={() => {
                      onLifecycleAction({ kind: 'suspend', organization: org })
                    }}
                  >
                    <Ban className="mr-2 size-4" aria-hidden />
                    Suspend
                  </DropdownMenuItem>
                )}
                {org.status === 'suspended' && !org.purge_after && (
                  <>
                    <DropdownMenuItem
                      onClick={() => {
                        onLifecycleAction({
                          kind: 'reactivate',
                          organization: org,
                        })
                      }}
                    >
                      <RotateCcw className="mr-2 size-4" aria-hidden />
                      Reactivate
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      className="text-destructive focus:text-destructive"
                      onClick={() => {
                        onLifecycleAction({
                          kind: 'schedule_deletion',
                          organization: org,
                        })
                      }}
                    >
                      <Trash2 className="mr-2 size-4" aria-hidden />
                      Schedule deletion
                    </DropdownMenuItem>
                  </>
                )}
                {org.status === 'suspended' && org.purge_after && (
                  <DropdownMenuItem
                    onClick={() => {
                      onLifecycleAction({
                        kind: 'cancel_deletion',
                        organization: org,
                      })
                    }}
                  >
                    <XCircle className="mr-2 size-4" aria-hidden />
                    Cancel deletion
                  </DropdownMenuItem>
                )}
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </TableCell>
    </TableRow>
  )
}

export function AdminOrganizations() {
  const [now] = useState(() => Date.now())
  const [page, setPage] = useState(1)
  const [data, setData] = useState<AdminOrganizationListResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const [createOpen, setCreateOpen] = useState(false)
  const [renameTarget, setRenameTarget] = useState<AdminOrganization | null>(
    null
  )
  const [appointTarget, setAppointTarget] = useState<AdminOrganization | null>(
    null
  )
  const [moveOpen, setMoveOpen] = useState(false)
  const [moveSourceId, setMoveSourceId] = useState<string | undefined>(
    undefined
  )
  const [lifecycleAction, setLifecycleAction] =
    useState<LifecycleAction | null>(null)
  const [lifecycleWorking, setLifecycleWorking] = useState(false)
  const loadRequestId = useRef(0)

  const loadOrganizations = useCallback(async (targetPage: number) => {
    const requestId = ++loadRequestId.current
    setLoading(true)
    setError(null)
    try {
      const response = await adminOrganizationService.listOrganizations({
        page: targetPage,
        limit: 20,
      })
      if (requestId !== loadRequestId.current) return
      setData(response)
    } catch (err: unknown) {
      if (requestId !== loadRequestId.current) return
      setError(getErrorMessage(err, 'Failed to load organizations'))
    } finally {
      if (requestId === loadRequestId.current) {
        setLoading(false)
      }
    }
  }, [])

  useEffect(() => {
    void loadOrganizations(page)
  }, [loadOrganizations, page])

  const replaceOrganization = useCallback((updated: AdminOrganization) => {
    setData(prev => {
      if (!prev) return prev
      return {
        ...prev,
        organizations: prev.organizations.map(org =>
          org.id === updated.id ? updated : org
        ),
      }
    })
  }, [])

  const handleLifecycleConfirm = async () => {
    if (!lifecycleAction) return
    setLifecycleWorking(true)
    try {
      let updated: AdminOrganization
      let successMessage: string
      switch (lifecycleAction.kind) {
        case 'suspend':
          updated = await adminOrganizationService.suspendOrganization(
            lifecycleAction.organization.id
          )
          successMessage = `Organization "${updated.name}" suspended`
          break
        case 'reactivate':
          updated = await adminOrganizationService.reactivateOrganization(
            lifecycleAction.organization.id
          )
          successMessage = `Organization "${updated.name}" reactivated`
          break
        case 'schedule_deletion':
          updated = await adminOrganizationService.scheduleDeletion(
            lifecycleAction.organization.id
          )
          successMessage = `Deletion scheduled for "${updated.name}"`
          break
        case 'cancel_deletion':
          updated = await adminOrganizationService.cancelDeletion(
            lifecycleAction.organization.id
          )
          successMessage = `Scheduled deletion cancelled for "${updated.name}"`
          break
      }
      replaceOrganization(updated)
      setLifecycleAction(null)
      toast.success(successMessage)
    } catch (err: unknown) {
      toast.error(getErrorMessage(err, 'Action failed'))
    } finally {
      setLifecycleWorking(false)
    }
  }

  const organizations = data?.organizations ?? []
  const activeCount = organizations.filter(o => o.status === 'active').length
  const totalPages = data?.total_pages ?? 1
  const canMoveTeam = totalPages > 1 || activeCount >= 2
  const copy = lifecycleAction ? lifecycleCopy(lifecycleAction) : null
  const organizationNoun =
    data?.total_count === 1 ? 'organization' : 'organizations'

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-muted-foreground text-sm">
          {data
            ? `${String(data.total_count)} ${organizationNoun} on this instance.`
            : 'Manage organizations on this instance.'}
        </p>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant="outline"
            size="sm"
            disabled={!canMoveTeam}
            onClick={() => {
              setMoveSourceId(undefined)
              setMoveOpen(true)
            }}
          >
            <ArrowRightLeft className="mr-2 size-4" aria-hidden />
            Move team
          </Button>
          <Button
            size="sm"
            onClick={() => {
              setCreateOpen(true)
            }}
          >
            <Plus className="mr-2 size-4" aria-hidden />
            Create organization
          </Button>
        </div>
      </div>

      {error && (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {loading && !data ? (
        <div className="space-y-2" data-testid="admin-orgs-loading">
          <Skeleton className="h-12 w-full" />
          <Skeleton className="h-12 w-full" />
        </div>
      ) : (
        <div className="rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Organization</TableHead>
                <TableHead>Status</TableHead>
                <TableHead>Owners</TableHead>
                <TableHead>Usage</TableHead>
                <TableHead className="text-right">Actions</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {organizations.length === 0 ? (
                <TableRow>
                  <TableCell
                    colSpan={5}
                    className="h-24 text-center text-muted-foreground"
                  >
                    No organizations found.
                  </TableCell>
                </TableRow>
              ) : (
                organizations.map(org => (
                  <OrganizationRow
                    key={org.id}
                    org={org}
                    now={now}
                    canMoveTeam={canMoveTeam}
                    onRename={setRenameTarget}
                    onAppointOwner={setAppointTarget}
                    onMoveTeam={orgId => {
                      setMoveSourceId(orgId)
                      setMoveOpen(true)
                    }}
                    onLifecycleAction={setLifecycleAction}
                  />
                ))
              )}
            </TableBody>
          </Table>
        </div>
      )}

      {data && data.total_pages > 1 && (
        <div className="flex items-center justify-between text-sm">
          <span className="text-muted-foreground">
            Page {data.page} of {data.total_pages}
          </span>
          <div className="flex gap-2">
            <Button
              variant="outline"
              size="sm"
              disabled={page <= 1 || loading}
              onClick={() => {
                setPage(p => Math.max(1, p - 1))
              }}
            >
              Previous
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={page >= data.total_pages || loading}
              onClick={() => {
                setPage(p => p + 1)
              }}
            >
              Next
            </Button>
          </div>
        </div>
      )}

      <CreateOrganizationDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={() => {
          void loadOrganizations(page)
        }}
      />

      <RenameOrganizationDialog
        organization={renameTarget}
        onOpenChange={open => {
          if (!open) setRenameTarget(null)
        }}
        onRenamed={replaceOrganization}
      />

      <AppointOwnerDialog
        organization={appointTarget}
        onOpenChange={open => {
          if (!open) setAppointTarget(null)
        }}
        onAppointed={replaceOrganization}
      />

      <MoveTeamDialog
        open={moveOpen}
        onOpenChange={setMoveOpen}
        organizations={organizations}
        totalPages={totalPages}
        initialSourceOrganizationId={moveSourceId}
        onMoved={() => {
          void loadOrganizations(page)
        }}
      />

      {copy && (
        <ConfirmDialog
          open={lifecycleAction !== null}
          onOpenChange={open => {
            if (!open) setLifecycleAction(null)
          }}
          title={copy.title}
          description={copy.description}
          confirmLabel={copy.confirmLabel}
          variant={copy.variant}
          loading={lifecycleWorking}
          onConfirm={handleLifecycleConfirm}
        />
      )}
    </div>
  )
}
