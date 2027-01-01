import { ExternalLink } from 'lucide-react'
import { useCallback } from 'react'
import { Link, useParams } from 'react-router'

import { useBreadcrumbLeaf } from '@/components/layout/ShellContext'
import { PageHeader } from '@/components/PageHeader'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import type { CurrentUserOrganization } from '@/hooks/useOrganizationPermissions'
import { NotFound } from '@/pages/errors/NotFound'
import { teamService } from '@/services/teamService'

import { DetailScaffold } from '../DetailScaffold'
import { useRecord } from '../useRecord'
import { useTabParam } from '../useTabParam'
import { TeamAISummaryConfigTab } from './TeamAISummaryConfigTab'
import { TeamArtifactTypesTab } from './TeamArtifactTypesTab'
import { TeamEmailConfigTab } from './TeamEmailConfigTab'
import { TeamEmbeddingProvidersTab } from './TeamEmbeddingProvidersTab'
import { TeamFreshnessConfigTab } from './TeamFreshnessConfigTab'
import { TeamGitHubConfigTab } from './TeamGitHubConfigTab'
import { TeamMembersTab } from './TeamMembersTab'
import { TeamModelProvidersTab } from './TeamModelProvidersTab'
import { TeamSearchConfigTab } from './TeamSearchConfigTab'
import { TeamSettingsAuditTab } from './TeamSettingsAuditTab'
import { TeamSharingTab } from './TeamSharingTab'

const TABS = [
  'members',
  'sharing',
  'search',
  'ai-summary',
  'freshness',
  'model-providers',
  'embedding-providers',
  'email',
  'github',
  'artifact-types',
  'settings-audit',
] as const
type TeamDetailTab = (typeof TABS)[number]

const TAB_LABELS: Record<TeamDetailTab, string> = {
  members: 'Members',
  sharing: 'Sharing',
  search: 'Search',
  'ai-summary': 'AI summary',
  freshness: 'Freshness',
  'model-providers': 'Model providers',
  'embedding-providers': 'Embedding providers',
  email: 'Email',
  github: 'GitHub',
  'artifact-types': 'Artifact types',
  'settings-audit': 'Settings audit',
}

/**
 * One team of the organization (#1777, #1713), for holders of
 * `org.team.manage`: its members, editable intra-organization sharing controls,
 * and nine read-only configuration tabs. Radix unmounts inactive tabs, so each
 * tab fetches only when it is opened. Managing the team's own settings happens
 * on its own page, which is one click away.
 */
export function OrganizationTeamDetail({
  organization,
}: Readonly<{ organization: CurrentUserOrganization }>) {
  const { teamId = '' } = useParams<{ teamId: string }>()
  const [tab, setTab] = useTabParam(TABS)
  const load = useCallback(() => teamService.getTeamDetails(teamId), [teamId])
  const {
    data: team,
    loading,
    error,
    notFound,
  } = useRecord(load, 'Failed to load the team')

  // A private workspace, or a team of another organization the caller is in,
  // is readable by them but is not one of this organization's teams.
  const foreign =
    team !== null &&
    (team.is_personal || team.organization_id !== organization.id)
  useBreadcrumbLeaf(team && !foreign ? ['Teams', team.name] : null)

  if (notFound || foreign) return <NotFound />

  return (
    <DetailScaffold
      backTo="/organization/teams"
      backLabel="Back to teams"
      loading={loading}
      error={error}
      errorTitle="Failed to load the team"
    >
      {team && (
        <>
          <PageHeader
            title={team.name}
            description={team.description || undefined}
            actions={
              <Button variant="outline" size="sm" asChild>
                <Link to={`/teams/${team.id}`}>
                  <ExternalLink className="size-4" aria-hidden />
                  Open team
                </Link>
              </Button>
            }
          />

          <Tabs value={tab} onValueChange={setTab} className="space-y-6">
            <TabsList className="h-auto w-full justify-start overflow-x-auto">
              {TABS.map(value => (
                <TabsTrigger key={value} value={value} className="shrink-0">
                  {TAB_LABELS[value]}
                </TabsTrigger>
              ))}
            </TabsList>
            <TabsContent value="members">
              <TeamMembersTab teamId={team.id} />
            </TabsContent>
            <TabsContent value="sharing">
              <TeamSharingTab
                organizationId={organization.id}
                teamId={team.id}
                teamName={team.name}
              />
            </TabsContent>
            <TabsContent value="search">
              <TeamSearchConfigTab
                organizationId={organization.id}
                teamId={team.id}
              />
            </TabsContent>
            <TabsContent value="ai-summary">
              <TeamAISummaryConfigTab
                organizationId={organization.id}
                teamId={team.id}
              />
            </TabsContent>
            <TabsContent value="freshness">
              <TeamFreshnessConfigTab
                organizationId={organization.id}
                teamId={team.id}
              />
            </TabsContent>
            <TabsContent value="model-providers">
              <TeamModelProvidersTab
                organizationId={organization.id}
                teamId={team.id}
              />
            </TabsContent>
            <TabsContent value="embedding-providers">
              <TeamEmbeddingProvidersTab
                organizationId={organization.id}
                teamId={team.id}
              />
            </TabsContent>
            <TabsContent value="email">
              <TeamEmailConfigTab
                organizationId={organization.id}
                teamId={team.id}
              />
            </TabsContent>
            <TabsContent value="github">
              <TeamGitHubConfigTab
                organizationId={organization.id}
                teamId={team.id}
              />
            </TabsContent>
            <TabsContent value="artifact-types">
              <TeamArtifactTypesTab
                organizationId={organization.id}
                teamId={team.id}
              />
            </TabsContent>
            <TabsContent value="settings-audit">
              <TeamSettingsAuditTab
                organizationId={organization.id}
                teamId={team.id}
              />
            </TabsContent>
          </Tabs>
        </>
      )}
    </DetailScaffold>
  )
}
