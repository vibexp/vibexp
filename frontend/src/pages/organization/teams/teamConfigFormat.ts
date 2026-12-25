import type {
  AdminTeamConfigSource,
  AdminTeamEmailProviderConfig,
} from '@/services/adminService'

/**
 * Pure formatting for the admin team detail's configuration tabs (#1142).
 * Kept out of the `.tsx` files so they export components only and so the
 * logic is testable without rendering.
 */

const SOURCE_LABELS: Record<AdminTeamConfigSource, string> = {
  instance: 'Inherited from instance',
  organization: 'Inherited from organization',
  team: 'Team',
}

/** The badge text for where a section's values came from. */
export function sourceLabel(source: AdminTeamConfigSource): string {
  return SOURCE_LABELS[source]
}

type EmailStatus = AdminTeamEmailProviderConfig['status']

/**
 * Badge label and variant for the email provider's derived health.
 * `unknown` (inherited, or never used) is neutral rather than alarming.
 */
export function emailStatusMeta(status: EmailStatus): {
  label: string
  variant: 'secondary' | 'destructive' | 'outline'
} {
  switch (status) {
    case 'healthy':
      return { label: 'Healthy', variant: 'secondary' }
    case 'failing':
      return { label: 'Failing', variant: 'destructive' }
    default:
      return { label: 'Unknown', variant: 'outline' }
  }
}

/** The first 8 characters of an id — enough to tell rows apart. */
export function shortId(id: string): string {
  return id.slice(0, 8)
}

/** A nullable value for a read-only field: `—` when there is nothing to show. */
export function displayValue(
  value: string | number | null | undefined
): string {
  if (value === null || value === undefined) return '—'
  const text = String(value)
  return text.trim() === '' ? '—' : text
}

/** A sender as `Name <address>`, either part alone, or `—` when both are unset. */
export function formatSender(
  name: string | null,
  address: string | null
): string {
  if (name && address) return `${name} <${address}>`
  return displayValue(name ?? address)
}
