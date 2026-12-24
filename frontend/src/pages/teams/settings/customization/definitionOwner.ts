import type { DefinitionOwner, DefinitionSource } from '@/services/typeApi'

export interface Definition {
  is_system: boolean
  source: DefinitionSource
}

/**
 * Whether the entry belongs to whoever's page this is, and so can be changed
 * there. A team also lists its organization's entries, which are read-only to
 * it; on the organization's own page the same entries are editable (#1766).
 */
export function isOwnDefinition(
  definition: Definition,
  owner: DefinitionOwner
): boolean {
  return !definition.is_system && definition.source === owner
}
