import { formatDate } from '@/lib/time'
import type { AdminOrganization } from '@/services/adminOrganizationService'

export type LifecycleAction =
  | { kind: 'suspend'; organization: AdminOrganization }
  | { kind: 'reactivate'; organization: AdminOrganization }
  | { kind: 'schedule_deletion'; organization: AdminOrganization }
  | { kind: 'cancel_deletion'; organization: AdminOrganization }

export function lifecycleCopy(action: LifecycleAction): {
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
