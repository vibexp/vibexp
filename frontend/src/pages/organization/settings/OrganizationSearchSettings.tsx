import { useMemo } from 'react'

import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { SearchSettingsForm } from '@/pages/teams/settings/search/SearchSettingsForm'
import { organizationSearchSettingsApi } from '@/services/searchSettingsApi'

/** The search ranking the organization's teams inherit (#1764). */
export function OrganizationSearchSettings({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const api = useMemo(
    () => organizationSearchSettingsApi(organization.id),
    [organization.id]
  )

  return (
    <SearchSettingsForm
      api={api}
      ownSource="organization"
      canEdit
      description="Choose how search results are ordered in teams that do not use their own search settings."
      audience="every team that does not use its own search settings"
    />
  )
}
