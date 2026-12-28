import { useEffect, useMemo, useState } from 'react'

import { hasTeamContentAccess, usePermissions } from '@/hooks/usePermissions'
import { teamFreshnessSettingsApi } from '@/services/freshnessSettingsApi'
import type { Project } from '@/services/projectService'
import { projectService } from '@/services/projectService'
import type { Team } from '@/services/teamService'

import { FreshnessManager } from './FreshnessManager'

/**
 * The Settings tab of the Resource Freshness page: evaluation settings plus the
 * rules themselves (#736, epic #726). `FreshnessSettings` is the tab shell that
 * renders this alongside analytics and audit (#737).
 *
 * `team` is the team `TeamScopeLayout` resolved from the URL. Both the
 * permission gating and every read/write MUST key on it rather than on the
 * ambient `currentTeam`: React fires child effects before parent effects, so on
 * a cold deep-link this page's load effect runs BEFORE the layout's
 * `setCurrentTeam` sync and the ambient value is still the previously persisted
 * team (#584).
 *
 * Reads are open to every member — the rules are team-wide policy, so everyone
 * can see what flags their work. Only `team.settings.update` holders may write.
 */
export function FreshnessRulesTab({ team }: Readonly<{ team: Team }>) {
  const { can } = usePermissions(team)
  // Projects are content (`surface_registry.go`). An organization admin
  // managing a team they are not in (#1817) still edits the rules, whose
  // scope then reads "a project" rather than the project's name.
  const canReadProjects = hasTeamContentAccess(team)
  const teamId = team.id
  const api = useMemo(() => teamFreshnessSettingsApi(teamId), [teamId])
  const [projects, setProjects] = useState<Project[]>([])

  // Projects only name the rules' scope, so a failure here degrades the rule
  // sentences to "a project" rather than failing the page.
  useEffect(() => {
    if (!canReadProjects) return
    let cancelled = false
    projectService
      .getProjects(teamId)
      .then(response => {
        if (!cancelled) setProjects(response.projects)
      })
      .catch((err: unknown) => {
        console.error('Failed to load projects for freshness rules', err)
      })
    return () => {
      cancelled = true
    }
  }, [teamId, canReadProjects])

  return (
    <FreshnessManager
      api={api}
      ownSource="team"
      canEdit={can('team.settings.update')}
      readOnlyLegacy
      projects={projects}
      rulesDescription="Every rule is evaluated independently; a resource is stale if any rule matches it."
    />
  )
}
