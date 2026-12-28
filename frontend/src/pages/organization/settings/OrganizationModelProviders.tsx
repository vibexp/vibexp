import { useMemo, useState } from 'react'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { ModelProviderManager } from '@/pages/teams/settings/model-providers/ModelProviderManager'
import { organizationModelProviderApi } from '@/services/modelProviderApi'

import { OrganizationSettingMigrationBanner } from './migration/OrganizationSettingMigrationBanner'

/** The model providers the organization's teams inherit (#1763, #2001). */
export function OrganizationModelProviders({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const [reloadKey, setReloadKey] = useState(0)
  const api = useMemo(
    () => organizationModelProviderApi(organization.id),
    [organization.id]
  )

  return (
    <ModelProviderManager
      key={`${organization.id}-${String(reloadKey)}`}
      api={api}
      notice={
        <OrganizationSettingMigrationBanner
          organization={organization}
          group="model_providers"
          onMigrated={() => {
            setReloadKey(k => k + 1)
          }}
        />
      }
      description="LLM providers every team of the organization can use."
      emptyDescription="Add a provider and every team of the organization can use it."
      deleteConsequence="Teams that use it lose it as a model backend."
    />
  )
}
