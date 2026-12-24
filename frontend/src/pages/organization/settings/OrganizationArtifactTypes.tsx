import { useMemo } from 'react'

import { PageHeader } from '@/components/PageHeader'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { ArtifactTypeSection } from '@/pages/teams/settings/customization/ArtifactTypeSection'
import { useArtifactTypes } from '@/pages/teams/settings/customization/useArtifactTypes'
import { organizationTypeApi } from '@/services/typeApi'

/** The artifact types every team of the organization can use (#1765). */
export function OrganizationArtifactTypes({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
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
