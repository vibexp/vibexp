import { useMemo } from 'react'

import { PageHeader } from '@/components/PageHeader'
import { TeamLegacySettingsNotice } from '@/components/settings/SettingSource'
import type { Team } from '@/services/teamService'
import { teamTypeApi } from '@/services/typeApi'

import { ArtifactTypeSection } from './ArtifactTypeSection'
import { useArtifactTypes } from './useArtifactTypes'

/**
 * `team` is the team `TeamScopeLayout` resolved from the URL (#584). Do not
 * reach for `useTeam()` here: on a cold deep-link the ambient team is still the
 * previously persisted one when this page's first effect runs, so it would
 * fetch another team's artifact types under this team's URL.
 *
 * Team-level artifact types are legacy and read-only (#2003): creating and
 * copying from another team are removed, while removing legacy team types stays
 * possible.
 */
export function Customization({ team }: Readonly<{ team: Team }>) {
  const api = useMemo(() => teamTypeApi(team.id), [team.id])
  const { types, isLoading, reload } = useArtifactTypes(api)
  const hasOwnTypes = types.some(t => t.source === 'team')

  return (
    <div className="space-y-8">
      <PageHeader
        title="Customization"
        description="View the artifact types available to this team. Custom types are managed at the organization level."
      />

      {!isLoading && (
        <TeamLegacySettingsNotice
          hasOwnValue={hasOwnTypes}
          inUse={hasOwnTypes}
          organizationPath="/organization/settings/artifact-types"
          organizationLabel="organization artifact types"
        />
      )}

      <ArtifactTypeSection
        api={api}
        types={types}
        isLoading={isLoading}
        reload={reload}
        title="Artifact types"
        description="Categories your team can assign to artifacts. Built-in and organization types can't be removed here; legacy team types can only be removed."
        deleteScope="Any artifacts using it"
        readOnlyLegacy
      />
    </div>
  )
}
