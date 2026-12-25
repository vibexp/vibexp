import type { ColumnDef } from '@tanstack/react-table'
import { ArchiveRestore, FolderInput, Trash2 } from 'lucide-react'
import { Link } from 'react-router'

import { Avatar, AvatarFallback, AvatarImage } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { formatDate } from '@/lib/time'

import type {
  OrganizationMember,
  OrganizationMemberRow,
  OrganizationRole,
} from './organizationMembersService'

export const ROLE_LABELS: Record<OrganizationRole, string> = {
  owner: 'Owner',
  admin: 'Admin',
  member: 'Member',
}

const ROLE_ORDER: OrganizationRole[] = ['owner', 'admin', 'member']

function roleVariant(role: OrganizationRole) {
  if (role === 'owner') return 'default'
  if (role === 'admin') return 'secondary'
  return 'outline'
}

function MemberIdentity({
  member,
  linked,
}: Readonly<{ member: OrganizationMember; linked: boolean }>) {
  const name = member.name || member.email
  return (
    <div className="flex items-center gap-3">
      <Avatar className="size-8">
        {member.avatar_url && (
          <AvatarImage src={member.avatar_url} alt={member.name} />
        )}
        <AvatarFallback>
          {(member.name || member.email).charAt(0).toUpperCase()}
        </AvatarFallback>
      </Avatar>
      <div className="min-w-0">
        {linked ? (
          <Link
            to={`/organization/members/${member.user_id}`}
            className="text-primary block truncate text-sm font-medium hover:underline"
          >
            {name}
          </Link>
        ) : (
          <div className="truncate text-sm font-medium">{name}</div>
        )}
        <div className="text-muted-foreground truncate text-xs">
          {member.email}
        </div>
      </div>
    </div>
  )
}

function RoleBadge({ role }: Readonly<{ role: OrganizationRole }>) {
  return <Badge variant={roleVariant(role)}>{ROLE_LABELS[role]}</Badge>
}

/**
 * The role cell for a caller holding `org.member.role.update`. Every role is
 * offered: what an admin may do to an owner is the server's call, and its
 * refusal is shown as a toast with the row reverted.
 */
function RoleSelect({
  member,
  onChangeRole,
}: Readonly<{
  member: OrganizationMember
  onChangeRole: (member: OrganizationMember, role: OrganizationRole) => void
}>) {
  return (
    <Select
      value={member.role}
      onValueChange={value => {
        if (value !== member.role) {
          onChangeRole(member, value as OrganizationRole)
        }
      }}
    >
      <SelectTrigger
        className="h-8 w-28"
        aria-label={`Change role for ${member.name}`}
        data-testid="org-member-role-select"
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {ROLE_ORDER.map(role => (
          <SelectItem key={role} value={role}>
            {ROLE_LABELS[role]}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function DateCell({ value }: Readonly<{ value: string | null | undefined }>) {
  return (
    <span className="text-muted-foreground whitespace-nowrap text-xs">
      {value ? formatDate(value) : '—'}
    </span>
  )
}

function RemoveButton({
  member,
  onRemove,
}: Readonly<{
  member: OrganizationMember
  onRemove: (member: OrganizationMember) => void
}>) {
  return (
    <div className="flex justify-end">
      <Button
        variant="ghost"
        size="icon"
        aria-label={`Remove ${member.name}`}
        data-testid="org-member-remove"
        onClick={() => {
          onRemove(member)
        }}
      >
        <Trash2 className="size-4" />
      </Button>
    </div>
  )
}

function RemovedMemberActions({
  member,
  onRestore,
  onTransfer,
}: Readonly<{
  member: OrganizationMember
  onRestore: (member: OrganizationMember) => void
  onTransfer: (member: OrganizationMember) => void
}>) {
  return (
    <div className="flex justify-end gap-2">
      <Button
        variant="outline"
        size="sm"
        aria-label={`Restore ${member.name}`}
        data-testid="org-member-restore"
        onClick={() => {
          onRestore(member)
        }}
      >
        <ArchiveRestore className="size-4" />
        Restore
      </Button>
      <Button
        variant="outline"
        size="sm"
        aria-label={`Transfer the workspace of ${member.name}`}
        data-testid="org-member-transfer"
        onClick={() => {
          onTransfer(member)
        }}
      >
        <FolderInput className="size-4" />
        Transfer workspace
      </Button>
    </div>
  )
}

/** `linked`: the name opens the member's page, for callers who may see it. */
function memberColumn(linked: boolean): ColumnDef<OrganizationMemberRow> {
  return {
    id: 'member',
    header: 'Member',
    cell: ({ row }) => <MemberIdentity member={row.original} linked={linked} />,
  }
}

export interface ActiveColumnsOptions {
  currentUserId: string | undefined
  /** Whether the caller may open a member's page. */
  linkMembers: boolean
  /** Set when the caller holds `org.member.role.update`. */
  onChangeRole?: (member: OrganizationMember, role: OrganizationRole) => void
  /** Set when the caller holds `org.member.remove`. */
  onRemove?: (member: OrganizationMember) => void
}

/** Columns of the active-member directory. */
export function activeMemberColumns({
  currentUserId,
  linkMembers,
  onChangeRole,
  onRemove,
}: ActiveColumnsOptions): ColumnDef<OrganizationMemberRow>[] {
  const columns: ColumnDef<OrganizationMemberRow>[] = [
    memberColumn(linkMembers),
    {
      id: 'role',
      header: 'Role',
      cell: ({ row }) =>
        onChangeRole ? (
          <RoleSelect member={row.original} onChangeRole={onChangeRole} />
        ) : (
          <RoleBadge role={row.original.role} />
        ),
    },
    {
      id: 'team_count',
      header: 'Teams',
      cell: ({ row }) => (
        <span className="text-sm tabular-nums">{row.original.team_count}</span>
      ),
    },
    {
      id: 'joined_at',
      header: 'Joined',
      cell: ({ row }) => <DateCell value={row.original.joined_at} />,
    },
  ]
  if (onRemove) {
    columns.push({
      id: 'actions',
      enableHiding: false,
      // Nobody can remove themselves (the server answers 400), so the
      // caller's own row offers nothing.
      cell: ({ row }) =>
        row.original.user_id === currentUserId ? null : (
          <RemoveButton member={row.original} onRemove={onRemove} />
        ),
    })
  }
  return columns
}

export interface RemovedColumnsOptions {
  /** Only an instance admin has something to open: the account. */
  linkMembers: boolean
  onRestore: (member: OrganizationMember) => void
  onTransfer: (member: OrganizationMember) => void
}

/** Columns of the removed-member list (members still inside the 30 days). */
export function removedMemberColumns({
  linkMembers,
  onRestore,
  onTransfer,
}: RemovedColumnsOptions): ColumnDef<OrganizationMemberRow>[] {
  return [
    memberColumn(linkMembers),
    {
      id: 'role',
      header: 'Role',
      cell: ({ row }) => <RoleBadge role={row.original.role} />,
    },
    {
      id: 'removed_at',
      header: 'Removed',
      cell: ({ row }) => <DateCell value={row.original.removed_at} />,
    },
    {
      id: 'purge_after',
      header: 'Purged on',
      cell: ({ row }) => (
        <span data-testid="org-member-purge-date">
          <DateCell value={row.original.purge_after} />
        </span>
      ),
    },
    {
      id: 'actions',
      enableHiding: false,
      cell: ({ row }) => (
        <RemovedMemberActions
          member={row.original}
          onRestore={onRestore}
          onTransfer={onTransfer}
        />
      ),
    },
  ]
}
