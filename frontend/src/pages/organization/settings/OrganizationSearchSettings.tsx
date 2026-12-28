import { useMemo, useState } from 'react'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { SearchSettingsForm } from '@/pages/teams/settings/search/SearchSettingsForm'
import { organizationSearchSettingsApi } from '@/services/searchSettingsApi'

import { OrganizationSettingMigrationBanner } from './migration/OrganizationSettingMigrationBanner'

/** The search ranking the organization's teams inherit (#1764, #2001). */
export function OrganizationSearchSettings({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const [reloadKey, setReloadKey] = useState(0)
  const api = useMemo(
    () => organizationSearchSettingsApi(organization.id),
    [organization.id]
  )

  return (
    <div className="space-y-6">
      <OrganizationSettingMigrationBanner
        organization={organization}
        group="search"
        onMigrated={() => {
          setReloadKey(k => k + 1)
        }}
      />
      <SearchSettingsForm
        key={`${organization.id}-${String(reloadKey)}`}
        api={api}
        ownSource="organization"
        canEdit
        description="Choose how search results are ordered in teams that do not use their own search settings."
        audience="every team that does not use its own search settings"
      />
    </div>
  )
}
