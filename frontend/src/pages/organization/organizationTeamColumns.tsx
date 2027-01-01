import type { ColumnDef } from '@tanstack/react-table'
import {
  ExternalLink,
  MoreHorizontal,
  Pencil,
  Share2,
  SlidersHorizontal,
  Trash2,
} from 'lucide-react'
import { Link } from 'react-router'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { formatDate } from '@/lib/time'

import type { OrganizationTeam } from './organizationMembersService'
import {
  formatTeamSharingLabel,
  type OrganizationTeamSharing,
} from './organizationTeamSharingService'

interface TeamColumnsOptions {
  /** Offered only on the teams whose `permissions` allow it (#1830). */
  onRename: (team: OrganizationTeam) => void
  onDelete: (team: OrganizationTeam) => void
  /** Sharing status per team id on the current page (#1713). */
  sharingByTeamId?: Record<string, OrganizationTeamSharing | undefined>
}

function TeamActions({
  team,
  onRename,
  onDelete,
}: Readonly<TeamColumnsOptions & { team: OrganizationTeam }>) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={`Actions for ${team.name}`}
          data-testid="org-team-actions"
        >
          <MoreHorizontal className="size-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuItem asChild>
          <Link to={`/teams/${team.id}`}>
            <ExternalLink className="size-4" />
            Open
          </Link>
        </DropdownMenuItem>
        <DropdownMenuItem asChild>
          <Link to={`/organization/teams/${team.id}`}>
            <SlidersHorizontal className="size-4" />
            View configuration
          </Link>
        </DropdownMenuItem>
        {team.permissions.includes('team.update') && (
          <DropdownMenuItem
            onSelect={() => {
              onRename(team)
            }}
          >
            <Pencil className="size-4" />
            Rename
          </DropdownMenuItem>
        )}
        {team.permissions.includes('team.delete') && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              className="text-destructive focus:text-destructive"
              onSelect={() => {
                onDelete(team)
              }}
            >
              <Trash2 className="size-4" />
              Delete
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** The columns of the organization's Teams page (#1751). */
export function organizationTeamColumns(
  options: TeamColumnsOptions
): ColumnDef<OrganizationTeam>[] {
  return [
    {
      id: 'name',
      header: 'Team',
      cell: ({ row }) => (
        <div className="min-w-0">
          <Link
            to={`/teams/${row.original.id}`}
            className="text-primary truncate text-sm font-medium hover:underline"
          >
            {row.original.name}
          </Link>
          {row.original.description && (
            <div className="text-muted-foreground line-clamp-1 text-xs">
              {row.original.description}
            </div>
          )}
        </div>
      ),
    },
    {
      id: 'owner',
      header: 'Owner',
      cell: ({ row }) => (
        <div className="min-w-0">
          <div className="truncate text-sm">{row.original.owner.name}</div>
          <div className="text-muted-foreground truncate text-xs">
            {row.original.owner.email}
          </div>
        </div>
      ),
    },
    {
      id: 'members',
      header: 'Members',
      cell: ({ row }) => (
        <span className="text-sm tabular-nums">
          {row.original.member_count}
        </span>
      ),
    },
    {
      id: 'sharing',
      header: 'Sharing',
      cell: ({ row }) => {
        const label = formatTeamSharingLabel(
          options.sharingByTeamId?.[row.original.id]
        )
        if (!label) {
          return <span className="text-muted-foreground text-sm">—</span>
        }
        return (
          <Link
            to={`/organization/teams/${row.original.id}?tab=sharing`}
            className="inline-flex"
          >
            <Badge
              variant="secondary"
              className="gap-1"
              data-testid="org-team-sharing-badge"
            >
              <Share2 className="size-3" aria-hidden />
              {label}
            </Badge>
          </Link>
        )
      },
    },
    {
      id: 'created',
      header: 'Created',
      cell: ({ row }) => (
        <span className="text-muted-foreground text-sm">
          {formatDate(row.original.created_at)}
        </span>
      ),
    },
    {
      id: 'actions',
      header: () => <span className="sr-only">Actions</span>,
      cell: ({ row }) => (
        <div className="flex justify-end">
          <TeamActions team={row.original} {...options} />
        </div>
      ),
    },
  ]
}
