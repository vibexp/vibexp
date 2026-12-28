import { StatusBadge } from '@/components/StatusBadge'
import { Badge } from '@/components/ui/badge'
import type { DefinitionOwner } from '@/services/typeApi'

import { type Definition, isOwnDefinition } from './definitionOwner'

/** Where a status or an artifact type comes from. */
export function DefinitionOrigin({
  definition,
  owner,
  systemLabel,
}: Readonly<{
  definition: Definition
  owner: DefinitionOwner
  systemLabel: string
}>) {
  if (definition.is_system) {
    return <Badge variant="secondary">{systemLabel}</Badge>
  }
  if (isOwnDefinition(definition, owner)) {
    return owner === 'team' ? (
      <StatusBadge tone="warning">Legacy (team)</StatusBadge>
    ) : (
      <Badge variant="outline">Custom</Badge>
    )
  }
  return <StatusBadge tone="neutral">From organization</StatusBadge>
}
