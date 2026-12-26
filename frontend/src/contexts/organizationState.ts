import { STORAGE_KEYS } from '@/constants/storageKeys'
import { resetStatusCatalog } from '@/hooks/statusCatalogStore'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { resetSearchSummaries } from '@/pages/search/searchSummaryStore'
import { sessionStore, storage } from '@/utils/storage'

/**
 * The organization to work in when the app loads: the one this browser was left
 * in, else the one the user used last anywhere, else the first. An organization
 * the user is not in is skipped, and so is a suspended one unless the user has
 * nothing else: then it is returned, for its page to say so.
 */
export function initialOrganization(
  organizations: readonly CurrentUserOrganization[],
  storedId: string | null,
  lastId: string | null | undefined
): CurrentUserOrganization | null {
  const preferred = [storedId, lastId]
    .map(id => organizations.find(o => o.id === id))
    .filter(o => o !== undefined)
  const candidates = [...preferred, ...organizations]
  return candidates.find(o => o.status === 'active') ?? candidates.at(0) ?? null
}

/**
 * Forgets everything the browser holds of the organization being left, except
 * what lives in components: those are remounted by `OrganizationScope`. A new
 * module-level store of team data has to be reset here
 * (`organizationIsolation.test.ts` fails until it is accounted for).
 */
export function forgetOrganizationData(): void {
  for (const key of [
    STORAGE_KEYS.CURRENT_TEAM_ID,
    STORAGE_KEYS.CURRENT_PROJECT_ID,
  ]) {
    storage.remove(key)
    sessionStore.remove(key)
  }
  resetSearchSummaries()
  resetStatusCatalog()
}
