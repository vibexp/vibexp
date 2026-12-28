import { useMemo } from 'react'

import { usePermissions } from '@/hooks/usePermissions'
import { teamSearchSettingsApi } from '@/services/searchSettingsApi'
import type { Team } from '@/services/teamService'

import { SearchSettingsForm } from './SearchSettingsForm'

/**
 * `team` is the team `TeamScopeLayout` resolved from the URL (#540).
 *
 * Both the permission gating and every read/write MUST key on it rather than
 * on the ambient `currentTeam`: React fires child effects before parent
 * effects, so on a cold deep-link this page's load effect runs BEFORE the
 * layout's `setCurrentTeam` sync and the ambient value is still the previously
 * persisted team (#584). `usePermissions` fails closed on `null`, so a missing
 * team permits nothing.
 */
export function SearchSettings({ team }: Readonly<{ team: Team }>) {
  const { can } = usePermissions(team)
  const api = useMemo(() => teamSearchSettingsApi(team.id), [team.id])

  return (
    <SearchSettingsForm
      api={api}
      ownSource="team"
      canEdit={can('team.settings.update')}
      readOnlyLegacy
      description="Choose how search results are ordered for everyone in this team."
      audience="everyone in this team"
    />
  )
}
