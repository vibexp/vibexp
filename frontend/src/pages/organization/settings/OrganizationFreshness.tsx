import { Copy } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'

import { PageHeader } from '@/components/PageHeader'
import { Button } from '@/components/ui/button'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { organizationTeamsService } from '@/pages/organization/organizationTeamsService'
import { organizationProjectsService } from '@/pages/organization/projects/organizationProjectsService'
import { FreshnessManager } from '@/pages/teams/settings/freshness/FreshnessManager'
import type { OrganizationFreshnessTargets } from '@/pages/teams/settings/freshness/FreshnessRuleDialog'
import { organizationFreshnessSettingsApi } from '@/services/freshnessSettingsApi'
import { organizationDefinitionsAndFreshnessService } from '@/services/organizationDefinitionsAndFreshnessService'

import {
  type CopyableFreshnessTeam,
  CopyFreshnessRulesDialog,
} from './freshness/CopyFreshnessRulesDialog'
import { OrganizationSettingMigrationBanner } from './migration/OrganizationSettingMigrationBanner'

/** The freshness settings and rules the organization's teams inherit (#1764, #2001, #2002). */
export function OrganizationFreshness({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const [reloadKey, setReloadKey] = useState(0)
  const [targets, setTargets] = useState<OrganizationFreshnessTargets>({
    teams: [],
    projects: [],
  })
  const [copyableTeams, setCopyableTeams] = useState<CopyableFreshnessTeam[]>(
    []
  )
  const [copyOpen, setCopyOpen] = useState(false)
  const api = useMemo(
    () => organizationFreshnessSettingsApi(organization.id),
    [organization.id]
  )

  const loadMetadata = useCallback(async () => {
    try {
      const [teamsRes, projectsRes, usageRes] = await Promise.all([
        organizationTeamsService.list(organization.id, { page: 1 }),
        organizationProjectsService.list(organization.id, {
          page: 1,
          limit: 100,
        }),
        organizationDefinitionsAndFreshnessService.getTeamUsage(
          organization.id
        ),
      ])
      setTargets({
        teams: teamsRes.teams.map(t => ({ id: t.id, name: t.name })),
        projects: projectsRes.projects.map(p => ({
          id: p.id,
          teamId: p.team.id,
          name: p.name,
        })),
      })
      setCopyableTeams(
        usageRes.freshness.teams
          .filter(t => t.item_count > 0)
          .map(t => ({
            team_id: t.team_id,
            team_name: t.team_name,
            item_count: t.item_count,
          }))
      )
    } catch {
      // Non-blocking: organization freshness rules stay usable.
    }
  }, [organization.id])

  useEffect(() => {
    void loadMetadata()
  }, [loadMetadata, reloadKey])

  const projectNames = useMemo(
    () => new Map(targets.projects.map(p => [p.id, p.name])),
    [targets.projects]
  )

  return (
    <div className="space-y-6">
      <PageHeader
        title="Resource Freshness"
        description="Flag resources that teams have stopped using. Rules can target all teams, one team, or one project."
      />
      <OrganizationSettingMigrationBanner
        organization={organization}
        group="freshness"
        onMigrated={() => {
          setReloadKey(k => k + 1)
        }}
      />
      <FreshnessManager
        key={`${organization.id}-${String(reloadKey)}`}
        api={api}
        ownSource="organization"
        canEdit
        projects={null}
        organizationTargets={targets}
        rulesHeaderAction={
          copyableTeams.length > 0 ? (
            <Button
              type="button"
              variant="outline"
              data-testid="copy-freshness-rules-button"
              onClick={() => {
                setCopyOpen(true)
              }}
            >
              <Copy className="mr-2 size-4" />
              Copy rules from a team
            </Button>
          ) : undefined
        }
        rulesDescription="Apply across all teams, one shared team, or one project."
      />
      <CopyFreshnessRulesDialog
        open={copyOpen}
        onOpenChange={setCopyOpen}
        organizationId={organization.id}
        teams={copyableTeams}
        projectNames={projectNames}
        onCopied={() => {
          setReloadKey(k => k + 1)
        }}
      />
    </div>
  )
}
