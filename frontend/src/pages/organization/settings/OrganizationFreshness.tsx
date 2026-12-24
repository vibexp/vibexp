import { useMemo } from 'react'

import { PageHeader } from '@/components/PageHeader'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { FreshnessManager } from '@/pages/teams/settings/freshness/FreshnessManager'
import { organizationFreshnessSettingsApi } from '@/services/freshnessSettingsApi'

/** The freshness settings and rules the organization's teams inherit (#1764). */
export function OrganizationFreshness({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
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
      <FreshnessManager
        api={api}
        ownSource="organization"
        canEdit
        projects={null}
        rulesDescription="For every project of teams that do not use their own rules. A new rule can soon mark their resources as stale."
      />
    </div>
  )
}
