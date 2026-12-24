import { useMemo } from 'react'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { ModelProviderManager } from '@/pages/teams/settings/model-providers/ModelProviderManager'
import { organizationModelProviderApi } from '@/services/modelProviderApi'

/** The model providers the organization's teams inherit (#1763). */
export function OrganizationModelProviders({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const api = useMemo(
    () => organizationModelProviderApi(organization.id),
    [organization.id]
  )

  return (
    <ModelProviderManager
      api={api}
      description="LLM providers every team of the organization can use."
      emptyDescription="Add a provider and every team of the organization can use it."
      deleteConsequence="Teams that use it lose it as a model backend."
    />
  )
}
