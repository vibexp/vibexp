import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import type { OrganizationMember } from './organizationMembersService'

/** The picker's value for "nobody chosen": the server then uses the caller. */
export const CALLER = 'caller'

interface OwnerSelectProps {
  id: string
  label: string
  value: string
  onChange: (value: string) => void
  candidates: OrganizationMember[]
  currentUserId: string | undefined
  disabled?: boolean
}

/**
 * Picks who takes something over. The first option is the caller, which is
 * also what the server does when no owner is sent, so leaving it alone is
 * always valid.
 */
export function OwnerSelect({
  id,
  label,
  value,
  onChange,
  candidates,
  currentUserId,
  disabled,
}: Readonly<OwnerSelectProps>) {
  const others = candidates.filter(c => c.user_id !== currentUserId)
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Select value={value} onValueChange={onChange} disabled={disabled}>
        <SelectTrigger id={id} aria-label={label}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={CALLER}>You</SelectItem>
          {others.map(candidate => (
            <SelectItem key={candidate.user_id} value={candidate.user_id}>
              {candidate.name} ({candidate.email})
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}
