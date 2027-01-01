import type { ColumnDef } from '@tanstack/react-table'
import { Eye, Pencil, Trash2 } from 'lucide-react'
import type { NavigateFunction } from 'react-router'

import { FreshnessBadge } from '@/components/FreshnessBadge'
import { LockIndicator } from '@/components/LockIndicator'
import {
  actionsColumn,
  columnList,
  nameColumn,
  statusColumn,
  typeColumn,
  updatedColumn,
} from '@/components/patterns/list-page'
import {
  fieldOfRole,
  getResourceDescriptor,
} from '@/components/patterns/resource'
import type { Blueprint } from '@/services/blueprintService'

const descriptor = getResourceDescriptor('blueprint')

export function buildBlueprintsColumns({
  navigate,
  onDelete,
  canEdit = true,
  canDelete,
  statusLabel,
}: {
  navigate: NavigateFunction
  onDelete: (blueprint: Blueprint) => void
  /** Whether the current user holds `resource.update.any` (#1714). */
  canEdit?: boolean
  /**
   * Whether the current user may delete this blueprint — own vs any, decided
   * per row from its creator (#225).
   */
  canDelete: (blueprint: Blueprint) => boolean
  /**
   * Display text for a status value, so a team's custom status reads by its
   * display name (#1263). Defaults to the descriptor's own labels.
   */
  statusLabel?: (status: string) => string
}): ColumnDef<Blueprint>[] {
  const detailPath = (blueprint: Blueprint) =>
    `/blueprints/${encodeURIComponent(blueprint.project_id)}/${encodeURIComponent(blueprint.slug)}`
  return columnList<Blueprint>(
    nameColumn<Blueprint>({
      field: fieldOfRole(descriptor, 'name'),
      value: blueprint => blueprint.title,
      to: detailPath,
      summary: blueprint => blueprint.description,
      lastWrite: blueprint => blueprint,
      // Each renders nothing by itself: the badge when the resource is fresh,
      // the icon when it is unlocked, so a plain row pays no layout for either.
      adornment: blueprint => (
        <>
          <FreshnessBadge freshness={blueprint.freshness} />
          <LockIndicator lock={blueprint.lock} />
        </>
      ),
    }),
    typeColumn<Blueprint>({
      field: fieldOfRole(descriptor, 'type'),
      value: blueprint => blueprint.type,
    }),
    statusColumn<Blueprint>({
      field: fieldOfRole(descriptor, 'status'),
      value: blueprint => blueprint.status,
      label: statusLabel,
    }),
    updatedColumn<Blueprint>({ value: blueprint => blueprint.updated_at }),
    actionsColumn<Blueprint>({
      singular: descriptor.singular,
      actions: [
        {
          key: 'view',
          label: 'View',
          icon: Eye,
          onSelect: blueprint => {
            void navigate(detailPath(blueprint))
          },
        },
        {
          key: 'edit',
          label: 'Edit',
          icon: Pencil,
          onSelect: blueprint => {
            void navigate(`${detailPath(blueprint)}/edit`)
          },
          visible: () => canEdit,
        },
        {
          key: 'delete',
          label: 'Delete',
          icon: Trash2,
          onSelect: onDelete,
          // A locked resource cannot be deleted by anyone, owners and admins
          // included: the server answers 423, so the action is not offered.
          visible: blueprint => canDelete(blueprint) && !blueprint.lock,
        },
      ],
    })
  )
}
