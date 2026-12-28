import { useMemo } from 'react'

import { PageHeader } from '@/components/PageHeader'
import { usePermissions } from '@/hooks/usePermissions'
import { teamStatusApi } from '@/services/statusApi'
import type { Team } from '@/services/teamService'

import { StatusManager } from './StatusManager'

/**
 * Settings › Statuses — the lifecycle a team's resources can move through.
 *
 * Every member can read the list (the endpoint is open to members); creating,
 * renaming and deleting need `team.settings.update`, read from the server's
 * `permissions` array and never from `role`.
 *
 * `team` is the team `TeamScopeLayout` resolved from the URL (#584). Do not
 * reach for `useTeam()` here: on a cold deep-link the ambient team is still the
 * previously persisted one when this page's first effect runs.
 */
export function Statuses({ team }: Readonly<{ team: Team }>) {
  const { can } = usePermissions(team)
  const canManage = can('team.settings.update')
  const api = useMemo(() => teamStatusApi(team.id), [team.id])

  return (
    <div className="space-y-6">
      <PageHeader
        title="Statuses"
        description="View the statuses available to this team's resources. Custom statuses are managed at the organization level."
      />

      <StatusManager api={api} canManage={canManage} readOnlyLegacy />
    </div>
  )
}
