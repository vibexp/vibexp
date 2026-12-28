import { useMemo, useState } from 'react'

import { PageHeader } from '@/components/PageHeader'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { StatusManager } from '@/pages/teams/settings/customization/StatusManager'
import { organizationStatusApi } from '@/services/statusApi'

import { OrganizationLegacyDefinitionsCard } from './definitions/OrganizationLegacyDefinitionsCard'

/** The statuses every team of the organization can use (#1765, #2002). */
export function OrganizationStatuses({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const [reloadKey, setReloadKey] = useState(0)
  const api = useMemo(
    () => organizationStatusApi(organization.id),
    [organization.id]
  )

  return (
    <div className="space-y-6">
      <PageHeader
        title="Statuses"
        description="Add statuses every team can use beside the built-in ones and its own. The counts cover all teams."
      />
      <OrganizationLegacyDefinitionsCard
        organization={organization}
        kind="status"
        refreshKey={reloadKey}
        onPromoted={() => {
          setReloadKey(k => k + 1)
        }}
      />
      <StatusManager
        key={`${organization.id}-${String(reloadKey)}`}
        api={api}
        canManage
      />
    </div>
  )
}
