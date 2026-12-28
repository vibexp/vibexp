import { useMemo, useState } from 'react'

import { PageHeader } from '@/components/PageHeader'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { ArtifactTypeSection } from '@/pages/teams/settings/customization/ArtifactTypeSection'
import { useArtifactTypes } from '@/pages/teams/settings/customization/useArtifactTypes'
import { organizationTypeApi } from '@/services/typeApi'

import { OrganizationLegacyDefinitionsCard } from './definitions/OrganizationLegacyDefinitionsCard'

/** The artifact types every team of the organization can use (#1765, #2002). */
export function OrganizationArtifactTypes({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const [refreshKey, setRefreshKey] = useState(0)
  const api = useMemo(
    () => organizationTypeApi(organization.id),
    [organization.id]
  )
  const { types, isLoading, reload } = useArtifactTypes(api)

  return (
    <div className="space-y-8">
      <PageHeader
        title="Artifact types"
        description="Add types every team can use beside its own."
      />
      <OrganizationLegacyDefinitionsCard
        organization={organization}
        kind="artifact_type"
        refreshKey={refreshKey}
        onPromoted={() => {
          setRefreshKey(k => k + 1)
          void reload()
        }}
      />
      <ArtifactTypeSection
        api={api}
        types={types}
        isLoading={isLoading}
        reload={reload}
        title="Types for every team"
        description="The built-in defaults can't be removed."
        deleteScope="Artifacts using it in any team"
      />
    </div>
  )
}
