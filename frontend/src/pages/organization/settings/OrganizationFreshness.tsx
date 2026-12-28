import { useMemo, useState } from 'react'

import { PageHeader } from '@/components/PageHeader'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { FreshnessManager } from '@/pages/teams/settings/freshness/FreshnessManager'
import { organizationFreshnessSettingsApi } from '@/services/freshnessSettingsApi'

import { OrganizationSettingMigrationBanner } from './migration/OrganizationSettingMigrationBanner'

/** The freshness settings and rules the organization's teams inherit (#1764, #2001). */
export function OrganizationFreshness({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const [reloadKey, setReloadKey] = useState(0)
  const api = useMemo(
    () => organizationFreshnessSettingsApi(organization.id),
    [organization.id]
  )

  return (
    <div className="space-y-6">
      <PageHeader
        title="Resource Freshness"
        description="Flag resources that teams have stopped using. Applies to teams that do not use their own settings or rules."
      />
      <OrganizationSettingMigrationBanner
        organization={organization}
        group="freshness"
        onMigrated={() => {
          setReloadKey(k => k + 1)
        }}
      />
      <FreshnessManager
        key={`${organization.id}-${String(reloadKey)}`}
        api={api}
        ownSource="organization"
        canEdit
        projects={null}
        rulesDescription="For every project of teams that do not use their own rules. A new rule can soon mark their resources as stale."
      />
    </div>
  )
}
