import { useMemo } from 'react'

import { PageHeader } from '@/components/PageHeader'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { StatusManager } from '@/pages/teams/settings/customization/StatusManager'
import { organizationStatusApi } from '@/services/statusApi'

/** The statuses every team of the organization can use (#1765). */
export function OrganizationStatuses({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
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
      <StatusManager api={api} canManage />
    </div>
  )
}
