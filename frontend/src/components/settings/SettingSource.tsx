import { StatusBadge } from '@/components/StatusBadge'
import { Badge } from '@/components/ui/badge'
import type { SettingSource } from '@/lib/settingInheritance'

/** Names the level a setting is inherited from; nothing for the owner's own. */
export function SettingSourceBadge({
  source,
  ownSource,
}: Readonly<{ source: SettingSource; ownSource: SettingSource }>) {
  if (source === ownSource) return null
  return source === 'organization' ? (
    <StatusBadge tone="neutral">From organization</StatusBadge>
  ) : (
    <Badge variant="secondary">Using instance defaults</Badge>
  )
}

/** Says why settings cannot be changed here; nothing when they can. */
export function ReadOnlyReason({
  canEdit,
  overrideAllowed,
}: Readonly<{ canEdit: boolean; overrideAllowed: boolean }>) {
  if (canEdit && overrideAllowed) return null
  return (
    <p className="text-muted-foreground text-sm">
      {overrideAllowed
        ? 'Only team owners and admins can change these settings.'
        : 'Your organization sets this for its teams. Only its owners and admins can change it.'}
    </p>
  )
}
